package main

import (
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"strings"
)

// Promote explicit driver failures even when an upstream result omitted isError.
// Do not infer delivery success or interpret screenshot pixels here.
func prepareCuaResult(name string, raw json.RawMessage, result *mcp.CallToolResult) (*mcp.CallToolResult, error) {
	if result != nil {
		var state map[string]any
		if data, err := json.Marshal(result.StructuredContent); err == nil {
			_ = json.Unmarshal(data, &state)
		}
		code := cuaDeliveryFailure(state)
		if code != "" {
			copy := *result
			copy.IsError = true
			copy.Content = append(append([]mcp.Content{}, result.Content...), &mcp.TextContent{Text: "STOP: Cua reported " + code + ". Do not claim the action succeeded. Report the delivery problem to the user. For a visible desktop task, do not substitute PowerShell, clipboard automation, or an API without an explicit user-approved change of approach. If delivery is uncertain, do not repeat a potentially completed action."})
			return &copy, nil
		}
	}
	return prepareCuaImageResult(name, raw, result)
}

func cuaDeliveryFailure(state map[string]any) string {
	for _, key := range []string{"code", "error_code"} {
		if code, ok := state[key].(string); ok {
			switch strings.ToLower(code) {
			case "desktop_locked", "locked_desktop", "input_delivery_failed", "delivery_failed", "no_interactive_desktop", "desktop_not_interactive", "session_locked":
				return code
			}
		}
	}
	for _, key := range []string{"error", "delivery", "result"} {
		if nested, ok := state[key].(map[string]any); ok {
			if code := cuaDeliveryFailure(nested); code != "" {
				return code
			}
		}
	}
	return ""
}
