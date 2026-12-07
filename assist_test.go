package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestQuickAssistThroughExistingEndpoint(t *testing.T) {
	for _, desktopEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("desktop=%t", desktopEnabled), func(t *testing.T) {
			fixture := newFixture(t)
			a, base := fixture.agent, fixture.http.URL
			if err := a.mutate(func(c *agentConfig) error {
				c.ComputerUse.Enabled = desktopEnabled
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			a.builtinToken = link.NewSecret()
			a.builtinHandler = newRoutedMCPHost(a.builtinToken, &powerShell{}, a)
			service := a.snapshot().Services[0]
			endpoint := base + "/s/" + service.URLID
			call := func(name string, args any) *mcp.CallToolResult {
				t.Helper()
				request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
				if err != nil {
					t.Fatal(err)
				}
				status, body, err := publicRequest(endpoint, service.Password, "POST", request)
				var result struct{ Result *mcp.CallToolResult }
				if err != nil || status != 200 || json.Unmarshal(body, &result) != nil || result.Result == nil {
					t.Fatalf("%s failed: HTTP %d %s %v", name, status, body, err)
				}
				return result.Result
			}
			devices := func() []deviceInfo {
				t.Helper()
				response := call("list_devices", nil)
				data, _ := json.Marshal(response.StructuredContent)
				var listed struct{ Devices []deviceInfo }
				if err := json.Unmarshal(data, &listed); err != nil || response.IsError {
					t.Fatalf("invalid device list: %s %v", data, err)
				}
				return listed.Devices
			}
			join := func(tag string) (string, context.CancelFunc, <-chan error) {
				t.Helper()
				if err := a.startAssist(context.Background()); err != nil {
					t.Fatal(err)
				}
				code := a.pendingAssist().code
				if len(code) != 11 || link.NormalizeAssistCode(code) == "" {
					t.Fatal("expected a short session code")
				}
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				done := make(chan error, 1)
				go func() {
					handler := func(secret string, desktopEnabled bool) http.Handler {
						if desktopEnabled != desktopEnabled {
							t.Errorf("helper desktop setting = %v, want %v", desktopEnabled, desktopEnabled)
						}
						server := newMCPServer(&powerShell{}, instructions)
						if desktopEnabled || tag == "second" {
							// The second helper exposes desktop tools even when the host declines them.
							(&desktopControl{}).register(server)
						}
						mcp.AddTool(server, &mcp.Tool{Name: "powershell"}, func(_ context.Context, _ *mcp.CallToolRequest, input commandInput) (*mcp.CallToolResult, commandOutput, error) {
							return nil, commandOutput{Stdout: tag + ":" + input.Script}, nil
						})
						return authenticateMCP(secret, mcpTransport(server))
					}
					done <- runAssistHelper(ctx, base, strings.ToLower(code), "ASSIST-PC", handler, func(bool) {})
				}()
				return code, cancel, done
			}
			if listed := devices(); len(listed) != 1 || !listed[0].Local {
				t.Fatalf("main computer should be exposed by default: %+v", listed)
			}
			firstCode, _, firstDone := join("first")
			waitFor(t, func() bool { return len(a.listDevices()) == 2 }, "first assisted device")
			replayErr := runAssistHelper(context.Background(), base, firstCode, "REPLAY", nil, nil)
			if replayErr == nil || !strings.Contains(replayErr.Error(), "already used") {
				t.Fatalf("expected consumed code to be rejected: %v", replayErr)
			}
			_, cancelSecond, secondDone := join("second")
			waitFor(t, func() bool { return len(a.listDevices()) == 3 }, "second assisted device")
			listed := devices()
			if listed[1].Label != "ASSIST-PC" || listed[2].Label != "ASSIST-PC (2)" {
				t.Fatalf("expected unique hostname labels: %+v", listed)
			}
			if err := a.renameAssist(listed[1].ID, "Front desk"); err != nil {
				t.Fatal(err)
			}
			if err := a.mutate(func(c *agentConfig) error { c.HideLocal = true; return nil }); err != nil {
				t.Fatal(err)
			}
			if listed := devices(); len(listed) != 2 || listed[0].Local || listed[1].Local {
				t.Fatalf("only assisted devices should be exposed: %+v", listed)
			}
			if result := call("powershell", map[string]any{"script": "test"}); !result.IsError {
				t.Fatal("hidden main computer accepted a call without a device")
			}
			assertResult := func(result *mcp.CallToolResult, expected string) {
				t.Helper()
				data, _ := json.Marshal(result)
				if result.IsError || !strings.Contains(string(data), expected) {
					t.Fatalf("expected %q in %s", expected, data)
				}
			}
			assertResult(call("powershell", map[string]any{"device": "Front desk", "script": "test"}), "first:test")
			assertResult(call("powershell", map[string]any{"device": listed[2].ID, "script": "test"}), "second:test")
			assertResult(call("device_list_tools", map[string]any{"device": "Front desk"}), "powershell")
			if desktopEnabled {
				assertResult(call("device_list_tools", map[string]any{"device": "Front desk"}), "desktop_capture")
				assertResult(call("device_list_tools", map[string]any{"device": listed[2].ID}), "desktop_focus")
				result := call("device_call_tool", map[string]any{"device": "Front desk", "name": "desktop_end_session", "arguments": map[string]string{"session": "unknown"}})
				if !result.IsError {
					t.Fatal("assisted desktop accepted an unknown session")
				}
			} else {
				shellOnly := call("device_list_tools", map[string]any{"device": listed[2].ID})
				data, _ := json.Marshal(shellOnly)
				if shellOnly.IsError || strings.Contains(string(data), "desktop_") {
					t.Fatalf("host exposed desktop tools with desktop control disabled: %s", data)
				}
				result := call("device_call_tool", map[string]any{"device": listed[2].ID, "name": "desktop_end_session", "arguments": map[string]string{"session": "unknown"}})
				data, _ = json.Marshal(result)
				if !result.IsError || !strings.Contains(string(data), "desktop control is disabled") {
					t.Fatalf("host forwarded a desktop call with desktop control disabled: %s", data)
				}
			}
			assertResult(call("device_call_tool", map[string]any{"device": "Front desk", "name": "powershell", "arguments": map[string]string{"script": "generic"}}), "first:generic")
			cancelSecond()
			waitFor(t, func() bool { return len(a.listDevices()) == 1 }, "helper disconnect")
			if desktopEnabled {
				if err := a.mutate(func(c *agentConfig) error {
					c.ComputerUse.Enabled = false
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			} else {
				a.endAssist(listed[1].ID)
			}
			for _, done := range []<-chan error{firstDone, secondDone} {
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("helper did not disconnect")
				}
			}
			if listed := devices(); len(listed) != 0 {
				t.Fatalf("expected no remaining devices: %+v", listed)
			}
		})
	}
}
