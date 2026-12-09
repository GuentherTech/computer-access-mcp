package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAdminWorkerRoutesOnlyItsService(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	parent, worker := mcp.NewInMemoryTransports()
	implementation := &mcp.Implementation{Name: "test-worker", Version: "1"}
	workerServer := mcp.NewServer(implementation, nil)
	mcp.AddTool(workerServer, &mcp.Tool{Name: "powershell"}, func(_ context.Context, _ *mcp.CallToolRequest, input commandInput) (*mcp.CallToolResult, commandOutput, error) {
		return nil, commandOutput{Stdout: "worker: " + input.Script}, nil
	})
	mcp.AddTool(workerServer, &mcp.Tool{Name: "desktop_test"}, func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "worker desktop"}}}, nil, nil
	})
	if _, err := workerServer.Connect(ctx, worker, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(implementation, nil).Connect(ctx, parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	owner, endService := context.WithCancel(ctx)
	defer endService()
	adminCtx, endAdmin := context.WithCancel(owner)
	defer endAdmin()
	other, endOther := context.WithCancel(ctx)
	defer endOther()
	a := &agent{adminEnabled: true, localAccess: ctx, admin: &adminWorker{
		owner: owner, connection: ctx, ctx: adminCtx, cancel: endAdmin, client: session,
		status: adminStatus{Mode: "administrator"},
	}}
	server := newRoutedMCPServer(testShell(t), instructions, a)
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_test"}, func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "normal desktop"}}}, nil, nil
	})
	handler := authenticateMCP(testToken, mcpTransport(server))
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lifetime := owner
		if r.URL.Path == "/other" {
			lifetime = other
		}
		r.URL.Path = "/mcp"
		request := context.WithValue(r.Context(), desktopLifetimeKey{}, lifetime)
		request = context.WithValue(request, desktopConnectionKey{}, ctx)
		handler.ServeHTTP(w, r.WithContext(request))
	}))
	defer endpoint.Close()

	call := func(path, name string, args any) string {
		t.Helper()
		result := rpc(t, endpoint.URL+path, "tools/call", map[string]any{"name": name, "arguments": args})
		return string(result["content"])
	}
	if got := call("/", "powershell", map[string]string{"script": "example", "device": "local"}); !strings.Contains(got, "worker: example") {
		t.Fatalf("PowerShell did not reach the admin worker: %s", got)
	}
	if got := call("/", "desktop_test", map[string]any{}); !strings.Contains(got, "worker desktop") {
		t.Fatalf("desktop call did not reach the admin worker: %s", got)
	}
	if got := call("/other", "desktop_test", map[string]any{}); !strings.Contains(got, "normal desktop") {
		t.Fatalf("another service did not use the normal desktop: %s", got)
	}
	if got := call("/", "activate_uac", map[string]string{"action": "stop"}); !strings.Contains(got, "normal") || adminCtx.Err() == nil {
		t.Fatalf("stop did not cancel the admin worker: %s", got)
	}
	if got := call("/", "desktop_test", map[string]any{}); !strings.Contains(got, "normal desktop") {
		t.Fatalf("desktop did not switch back to normal mode: %s", got)
	}
	if got := call("/", "powershell", map[string]string{"script": "Write-Output 'normal shell'"}); !strings.Contains(got, "normal shell") || strings.Contains(got, "worker:") {
		t.Fatalf("PowerShell did not switch back to normal mode: %s", got)
	}
}

func TestAdminHandshake(t *testing.T) {
	for _, tc := range []struct {
		name, parentSecret, workerSecret string
		valid                            bool
	}{
		{"matching keys", "shared secret", "shared secret", true},
		{"different keys", "parent secret", "worker secret", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, worker := net.Pipe()
			defer parent.Close()
			defer worker.Close()
			parent.SetDeadline(time.Now().Add(time.Second))
			worker.SetDeadline(time.Now().Add(time.Second))
			done := make(chan error, 1)
			go func() {
				err := adminHandshake(worker, tc.workerSecret, false)
				if err != nil {
					worker.Close()
				}
				done <- err
			}()
			parentErr := adminHandshake(parent, tc.parentSecret, true)
			workerErr := <-done
			if (parentErr == nil) != tc.valid || (workerErr == nil) != tc.valid {
				t.Fatalf("parent = %v, worker = %v", parentErr, workerErr)
			}
		})
	}
}
