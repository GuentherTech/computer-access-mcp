package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
	"github.com/hashicorp/yamux"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errUACDeclined = errors.New("Windows administrator approval was declined")

type adminWorker struct {
	owner      context.Context
	connection context.Context
	ctx        context.Context
	cancel     context.CancelFunc
	launching  bool
	client     *mcp.ClientSession
	status     adminStatus
}

type adminStatus struct {
	Mode    string `json:"mode"`
	Message string `json:"message"`
}

func adminOwner(ctx context.Context) (context.Context, context.Context) {
	if request, ok := ctx.Value(requestContextKey{}).(context.Context); ok {
		ctx = request
	}
	owner, _ := ctx.Value(desktopLifetimeKey{}).(context.Context)
	connection, _ := ctx.Value(desktopConnectionKey{}).(context.Context)
	return owner, connection
}

func (a *agent) registerAdminTool(server *mcp.Server) {
	type input struct {
		Action string `json:"action,omitempty" jsonschema:"start opens Windows UAC (default), status checks the current mode, stop returns to normal mode"`
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "activate_uac",
		Description: "Start, check, or stop administrator mode for this MCP service on the main Windows computer. The user must approve UAC on the host. Wait until status is administrator before running local tools. Start a new desktop session after changing modes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args input) (*mcp.CallToolResult, adminStatus, error) {
		status, err := a.manageAdmin(ctx, args.Action)
		return nil, status, err
	})
}

func (a *agent) manageAdmin(ctx context.Context, action string) (adminStatus, error) {
	owner, connection := adminOwner(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	if owner == nil || owner.Err() != nil || connection == nil || connection.Err() != nil || a.localAccess == nil {
		return adminStatus{}, errors.New("administrator mode requires an authenticated service with local computer access")
	}
	normal := adminStatus{"normal", "Local commands use the main Computer Access process."}
	worker := a.admin
	switch action {
	case "status":
		if worker != nil && worker.owner == owner && worker.connection == connection {
			if worker.ctx.Err() != nil && (worker.status.Mode == "pending" || worker.status.Mode == "administrator") {
				return normal, nil
			}
			return worker.status, nil
		}
		return normal, nil
	case "stop":
		if worker != nil && worker.owner == owner && worker.connection == connection {
			worker.cancel()
			worker.status = normal
		}
		return normal, nil
	case "", "start":
		if worker != nil && (worker.ctx.Err() == nil || worker.launching) {
			if worker.owner == owner && worker.connection == connection && worker.ctx.Err() == nil {
				return worker.status, nil
			}
			return adminStatus{}, errors.New("another administrator session or UAC prompt is still open on this computer")
		}
	default:
		return adminStatus{}, errors.New("action must be start, status, or stop")
	}
	session, cancel := context.WithCancel(owner)
	worker = &adminWorker{owner: owner, connection: connection, ctx: session, cancel: cancel, launching: true,
		status: adminStatus{"pending", "Approve the Windows UAC prompt on the host, then call activate_uac with action=status."}}
	a.admin = worker
	go a.runAdmin(worker, a.config.ComputerUse.Enabled)
	return worker.status, nil
}

func (a *agent) runAdmin(worker *adminWorker, desktop bool) {
	stop := context.AfterFunc(worker.connection, worker.cancel)
	defer stop()
	err := a.connectAdmin(worker, desktop)
	a.mu.Lock()
	defer a.mu.Unlock()
	defer worker.cancel()
	worker.launching = false
	if worker.ctx.Err() != nil {
		return
	}
	switch {
	case errors.Is(err, errUACDeclined):
		worker.status = adminStatus{"declined", errUACDeclined.Error()}
	case err != nil:
		worker.status = adminStatus{"failed", err.Error()}
	default:
		worker.status = adminStatus{"normal", "The administrator worker disconnected."}
	}
}

func (a *agent) activeAdmin(ctx context.Context) (*adminWorker, error) {
	owner, connection := adminOwner(ctx)
	a.mu.RLock()
	defer a.mu.RUnlock()
	worker := a.admin
	if worker == nil || worker.owner != owner || worker.connection != connection || worker.ctx.Err() != nil {
		return nil, nil
	}
	if worker.client == nil {
		return nil, errors.New("administrator mode is pending. Check activate_uac status before running local commands")
	}
	return worker, nil
}

func (a *agent) routeAdminDesktop(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if method != "tools/call" || !ok || !strings.HasPrefix(call.Params.Name, "desktop_") {
			return next(ctx, method, req)
		}
		worker, err := a.activeAdmin(ctx)
		if err == nil && worker == nil {
			return next(ctx, method, req)
		}
		if err == nil {
			var result *mcp.CallToolResult
			result, err = callAdminTool(ctx, worker, call.Params.Name, call.Params.Arguments)
			if err == nil {
				return result, nil
			}
		}
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
	}
}

func callAdminTool(ctx context.Context, worker *adminWorker, name string, arguments any) (*mcp.CallToolResult, error) {
	ctx, cancel := deviceCallContext(ctx, worker.ctx)
	defer cancel()
	return worker.client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
}

func (a *agent) connectAdmin(worker *adminWorker, desktop bool) error {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer listener.Close()
	stopListener := context.AfterFunc(worker.ctx, func() { listener.Close() })
	defer stopListener()
	secret := link.NewSecret()
	if err := worker.ctx.Err(); err != nil {
		return err
	}
	if err := launchAdminWorker(listener.Addr().String(), secret, desktop); err != nil {
		return err
	}
	deadline := time.Now().Add(15 * time.Second)
	listener.SetDeadline(deadline)
	var conn net.Conn
	for {
		candidate, err := listener.AcceptTCP()
		if err != nil {
			return fmt.Errorf("administrator worker did not connect: %w", err)
		}
		candidate.SetDeadline(time.Now().Add(2 * time.Second))
		stopCandidate := context.AfterFunc(worker.ctx, func() { candidate.Close() })
		authErr := adminHandshake(candidate, secret, true)
		stopCandidate()
		if authErr == nil {
			conn = candidate
			break
		}
		candidate.Close()
	}
	defer conn.Close()
	listener.Close()
	session, err := yamux.Client(conn, link.MuxConfig())
	if err != nil {
		return err
	}
	defer session.Close()
	stopSession := context.AfterFunc(worker.ctx, func() { session.Close() })
	defer stopSession()
	client := mcp.NewClient(&mcp.Implementation{Name: "computer-access-admin-worker", Version: "1"}, nil)
	setup, stopSetup := context.WithDeadline(worker.ctx, deadline)
	mcpSession, err := client.Connect(setup, &mcp.StreamableClientTransport{
		Endpoint: "http://127.0.0.1/mcp", DisableStandaloneSSE: true, MaxRetries: -1,
		HTTPClient: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     assistTransport{session: session, secret: secret}, Timeout: 125 * time.Second,
		},
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	stopSetup()
	if err != nil {
		return err
	}
	defer mcpSession.Close()
	a.mu.Lock()
	worker.client = mcpSession
	worker.launching = false
	worker.status = adminStatus{"administrator", "Local commands for this service are running as administrator. Start a new desktop session for desktop work."}
	a.mu.Unlock()
	select {
	case <-worker.ctx.Done():
	case <-session.CloseChan():
	}
	return nil
}

// Each side proves it received the launch secret before MCP traffic can flow.
func adminHandshake(conn net.Conn, secret string, parent bool) error {
	proof := func(role string, challenge []byte) []byte {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(role))
		mac.Write(challenge)
		return mac.Sum(nil)
	}
	nonce := make([]byte, sha256.Size)
	rand.Read(nonce)
	if parent {
		workerNonce := make([]byte, sha256.Size)
		if _, err := io.ReadFull(conn, workerNonce); err != nil {
			return err
		}
		if _, err := conn.Write(append(nonce, proof("parent", workerNonce)...)); err != nil {
			return err
		}
		answer := make([]byte, sha256.Size)
		if _, err := io.ReadFull(conn, answer); err != nil {
			return err
		}
		if !hmac.Equal(answer, proof("worker", nonce)) {
			return errors.New("administrator worker failed authentication")
		}
	} else {
		if _, err := conn.Write(nonce); err != nil {
			return err
		}
		answer := make([]byte, 2*sha256.Size)
		if _, err := io.ReadFull(conn, answer); err != nil {
			return err
		}
		if !hmac.Equal(answer[sha256.Size:], proof("parent", nonce)) {
			return errors.New("administrator worker did not reach its launching agent")
		}
		if _, err := conn.Write(proof("worker", answer[:sha256.Size])); err != nil {
			return err
		}
	}
	return conn.SetDeadline(time.Time{})
}
