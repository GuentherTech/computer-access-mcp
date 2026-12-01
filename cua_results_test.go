package main

import (
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"strings"
	"testing"
)

func TestCuaDeliveryFailureIsExplicit(t *testing.T) {
	for _, code := range []string{"desktop_locked", "input_delivery_failed", "no_interactive_desktop"} {
		original := &mcp.CallToolResult{StructuredContent: map[string]any{"error": map[string]any{"code": code}}}
		result, err := prepareCuaResult("click", nil, original)
		if err != nil || !result.IsError || original.IsError {
			t.Fatalf("delivery failure not promoted: %s", code)
		}
		text := result.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(text, "STOP") || !strings.Contains(text, "Do not claim") || !strings.Contains(text, "PowerShell") {
			t.Fatal("delivery failure omitted stop/report guidance")
		}
	}
	unknown := &mcp.CallToolResult{StructuredContent: map[string]any{"effect": "unverifiable", "code": "background_unavailable"}}
	result, err := prepareCuaResult("click", nil, unknown)
	if err != nil || result.IsError {
		t.Fatal("recoverable or uncertain delivery mislabeled terminal failure")
	}
}

func TestScreenshotFirstArguments(t *testing.T) {
	for _, test := range []struct {
		raw      string
		elements int
		depth    int
	}{
		{`{}`, 1, 1}, {`{"include_accessibility":true}`, 250, 12}, {`{"max_elements":40}`, 40, 12}, {`{"include_accessibility":false,"max_elements":800}`, 1, 1},
	} {
		raw, err := prepareCuaArguments("get_window_state", json.RawMessage(test.raw))
		if err != nil {
			t.Fatal(err)
		}
		var args map[string]any
		_ = json.Unmarshal(raw, &args)
		if args["max_elements"] != float64(test.elements) || args["max_depth"] != float64(test.depth) {
			t.Fatalf("incorrect observation defaults: %s", raw)
		}
		if _, found := args["include_accessibility"]; found {
			t.Fatal("adapter option leaked to driver")
		}
	}
}
