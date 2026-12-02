package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// stdioConfig is internal. The desktop app currently exposes only Cua.
type stdioConfig struct {
	Prefix           string
	Command          string
	Args             []string
	Dir              string
	lookup           func(string) (string, error)
	prepareArguments func(string, json.RawMessage) (json.RawMessage, error)
	prepareResult    func(string, json.RawMessage, *mcp.CallToolResult) (*mcp.CallToolResult, error)
	describeTool     func(*mcp.Tool)
	acceptTool       func(*mcp.Tool) bool
	callTimeout      time.Duration
	queueTimeout     time.Duration
	requireGuide     bool
}

// stdioForwarder owns one subprocess and serializes calls across all services.
// A disconnected process is restarted on the next request. Actions are never replayed.
type stdioForwarder struct {
	config stdioConfig
	ctx    context.Context
	cancel context.CancelFunc
	gate   chan struct{}
	calls  chan struct{}
	build  func(string) *mcp.Server

	// Protected by gate.
	handler http.Handler
	done    <-chan struct{}
	err     error
	retryAt time.Time
}

func newStdioForwarder(config stdioConfig, build func(string) *mcp.Server) *stdioForwarder {
	ctx, cancel := context.WithCancel(context.Background())
	return &stdioForwarder{config: config, ctx: ctx, cancel: cancel, gate: make(chan struct{}, 1), calls: make(chan struct{}, 1), build: build}
}

func (f *stdioForwarder) serveHTTP(w http.ResponseWriter, r *http.Request) {
	handler, err := f.prepare(r.Context())
	if err != nil {
		// The child may include sensitive data in protocol errors. Keep those local.
		w.Header().Set("Retry-After", "2")
		http.Error(w, "Computer use is unavailable. Check the Cua Driver installation and executable in Settings, or disable computer use.", http.StatusServiceUnavailable)
		return
	}
	handler.ServeHTTP(w, r)
}

func (f *stdioForwarder) prepare(ctx context.Context) (http.Handler, error) {
	select {
	case f.gate <- struct{}{}:
		defer func() { <-f.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.ctx.Done():
		return nil, f.ctx.Err()
	}
	if f.ctx.Err() != nil {
		return nil, f.ctx.Err()
	}
	if f.handler != nil {
		select {
		case <-f.done:
			f.handler = nil
		default:
			return f.handler, nil
		}
	}
	if time.Now().Before(f.retryAt) {
		return nil, f.err
	}
	handler, done, err := f.connect(ctx)
	if err != nil {
		f.err, f.retryAt = err, time.Now().Add(2*time.Second)
		return nil, err
	}
	f.handler, f.done = handler, done
	f.err, f.retryAt = nil, time.Time{}
	return handler, nil
}

func (f *stdioForwarder) connect(requestCtx context.Context) (_ http.Handler, _ <-chan struct{}, err error) {
	// Initialization has a deadline, but the child outlives the initiating request.
	ctx, cancel := context.WithTimeout(requestCtx, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(f.ctx, cancel)
	defer stop()
	processCtx, stopProcess := context.WithCancel(f.ctx)
	lookup := f.config.lookup
	if lookup == nil {
		lookup = exec.LookPath
	}
	executable, err := lookup(f.config.Command)
	if err != nil {
		stopProcess()
		return nil, nil, fmt.Errorf("find MCP executable: %w", err)
	}
	command := exec.CommandContext(processCtx, executable, f.config.Args...)
	command.Dir = f.config.Dir
	command.WaitDelay = time.Second
	configureProcess(command)
	client := mcp.NewClient(&mcp.Implementation{Name: "computer-access-mcp", Version: "0.1.0"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: command, TerminateDuration: time.Second}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	if err != nil {
		stopProcess()
		return nil, nil, fmt.Errorf("start MCP subprocess: %w", err)
	}
	closeOnStop := context.AfterFunc(processCtx, func() { _ = session.Close() })
	defer func() {
		if err != nil {
			stopProcess()
			_ = session.Close()
			closeOnStop()
		}
	}()
	server := f.build(fmt.Sprintf("\nForwarded MCP tools have the prefix %q. When upstream instructions or resources name a tool, call it with that prefix. Resource URIs are unchanged.\n%s", f.config.Prefix, session.InitializeResult().Instructions))
	if err = f.register(ctx, server, session); err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = session.Wait()
		stopProcess()
		closeOnStop()
		close(done)
	}()
	return mcpTransport(server), done, nil
}

func (f *stdioForwarder) register(ctx context.Context, server *mcp.Server, session *mcp.ClientSession) (err error) {
	var guide *computerGuide
	if f.config.requireGuide {
		guide = newComputerGuide()
	}
	// The SDK panics on malformed upstream schemas and URI templates. Treat a bad
	// catalog as an unavailable integration rather than terminating the host.
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("invalid upstream MCP catalog: %v", recovered)
		}
	}()
	caps := session.InitializeResult().Capabilities
	if caps == nil {
		return errors.New("upstream did not advertise capabilities")
	}
	if caps.Tools != nil {
		for tool, listErr := range session.Tools(ctx, nil) {
			if listErr != nil {
				return listErr
			}
			if f.config.acceptTool != nil && !f.config.acceptTool(tool) {
				continue
			}
			forwarded := *tool
			if f.config.describeTool != nil {
				f.config.describeTool(&forwarded)
			}
			forwarded.Name = f.config.Prefix + tool.Name
			if guide != nil {
				guide.describe(&forwarded)
			}
			name := tool.Name
			server.AddTool(&forwarded, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				params := req.Params
				if guide != nil {
					var err error
					params, err = guide.authorize(ctx, params)
					if err != nil {
						return toolFailure("guide_required", err.Error()), nil
					}
				}
				return f.callTool(ctx, session, name, params)
			})
		}
	}
	read := func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		ctx, cancel := f.callContext(ctx)
		defer cancel()
		params := *req.Params
		params.Meta = forwardMeta(params.Meta)
		return session.ReadResource(ctx, &params)
	}
	if caps.Resources != nil {
		for resource, listErr := range session.Resources(ctx, nil) {
			if listErr != nil {
				return listErr
			}
			server.AddResource(resource, read)
		}
		for template, listErr := range session.ResourceTemplates(ctx, nil) {
			if listErr != nil {
				return listErr
			}
			server.AddResourceTemplate(template, read)
		}
	}
	if guide != nil {
		guide.register(server)
	}
	return nil
}

func (f *stdioForwarder) callTool(ctx context.Context, session *mcp.ClientSession, name string, params *mcp.CallToolParamsRaw) (result *mcp.CallToolResult, err error) {
	ctx, cancel := f.callContext(ctx)
	defer cancel()
	arguments := params.Arguments
	if f.config.prepareArguments != nil {
		arguments, err = f.config.prepareArguments(name, arguments)
		if err != nil {
			return nil, err
		}
	}
	queueCtx := ctx
	if f.config.queueTimeout > 0 {
		var stopWaiting context.CancelFunc
		queueCtx, stopWaiting = context.WithTimeout(ctx, f.config.queueTimeout)
		defer stopWaiting()
	}
	if err := f.acquire(queueCtx); err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return toolFailure("busy", "Computer use is busy with another call. This action was not sent. Wait for that call to finish, then inspect the current state."), nil
		}
		return nil, err
	}
	defer func() { <-f.calls }()
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments, Meta: forwardMeta(params.Meta), InputResponses: params.InputResponses, RequestState: params.RequestState})
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return toolFailure("timeout", "Computer use timed out. The action may have reached the app; inspect the current state before retrying. For slow UI trees, use cua_get_desktop_state or a bounded cua_get_window_state with a query."), nil
	}
	if err == nil && f.config.prepareResult != nil {
		result, err = f.config.prepareResult(name, params.Arguments, result)
	}
	return result, err
}

func (f *stdioForwarder) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := toolRequestContext(ctx)
	limit := f.config.callTimeout
	if limit <= 0 {
		limit = 120 * time.Second
	}
	ctx, timeout := context.WithTimeout(ctx, limit)
	stop := context.AfterFunc(f.ctx, timeout)
	return ctx, func() { stop(); timeout(); cancel() }
}

func (f *stdioForwarder) close() {
	f.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	select {
	case f.gate <- struct{}{}:
		done := f.done
		<-f.gate
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
			}
		}
	case <-ctx.Done():
	}
}

func (f *stdioForwarder) acquire(ctx context.Context) error {
	select {
	case f.calls <- struct{}{}:
		if ctx.Err() != nil {
			<-f.calls
			return ctx.Err()
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Protocol metadata belongs to each hop. Progress notifications are not proxied.
func forwardMeta(meta mcp.Meta) mcp.Meta {
	copy := mcp.Meta{}
	for key, value := range meta {
		if key != "progressToken" && !strings.HasPrefix(key, "io.modelcontextprotocol/") {
			copy[key] = value
		}
	}
	return copy
}

type computerUseConfig struct {
	Enabled    bool   `json:"enabled"`
	Executable string `json:"executable,omitempty"`
}

// computerMCPHost combines the built-in server with the optional Cua subprocess.
// Configuration changes replace the forwarder and cancel its outstanding calls.
type computerMCPHost struct {
	mu       sync.RWMutex
	config   computerUseConfig
	shell    *powerShell
	base     http.Handler
	handler  http.Handler
	upstream *stdioForwarder
	build    func(string) *mcp.Server
}

func newComputerMCPHost(token string, shell *powerShell) *computerMCPHost {
	return newRoutedMCPHost(token, shell, nil)
}

func newRoutedMCPHost(token string, shell *powerShell, a *agent) *computerMCPHost {
	host := &computerMCPHost{shell: shell, build: func(extra string) *mcp.Server {
		return newRoutedMCPServer(shell, instructions+extra, a)
	}}
	host.base = mcpTransport(host.build(""))
	host.handler = authenticateMCP(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host.mu.RLock()
		upstream := host.upstream
		host.mu.RUnlock()
		if upstream == nil {
			host.base.ServeHTTP(w, r)
			return
		}
		upstream.serveHTTP(w, r)
	}))
	return host
}

func (h *computerMCPHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.handler.ServeHTTP(w, r)
}

func (h *computerMCPHost) configure(config computerUseConfig) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.config == config {
		return
	}
	if h.upstream != nil {
		h.upstream.cancel()
		h.upstream = nil
	}
	h.config = config
	if !config.Enabled {
		return
	}
	executable := strings.TrimSpace(config.Executable)
	if executable == "" {
		executable = "cua-driver"
	}
	h.upstream = newStdioForwarder(stdioConfig{Prefix: "cua_", Command: executable, Args: []string{"mcp"}, Dir: h.shell.workdir, lookup: findCuaDriver}, func(extra string) *mcp.Server {
		return h.build("\n" + cuaInstructions + extra)
	})
	h.upstream.config.prepareArguments = prepareCuaArguments
	h.upstream.config.prepareResult = prepareCuaResult
	h.upstream.config.describeTool = describeCuaTool
	h.upstream.config.acceptTool = acceptCuaTool
	h.upstream.config.requireGuide = true
	h.upstream.config.callTimeout = 25 * time.Second
	h.upstream.config.queueTimeout = 2 * time.Second
}

func (h *computerMCPHost) close() {
	h.mu.Lock()
	upstream := h.upstream
	h.upstream = nil
	h.config = computerUseConfig{}
	h.mu.Unlock()
	if upstream != nil {
		upstream.close()
	}
}
