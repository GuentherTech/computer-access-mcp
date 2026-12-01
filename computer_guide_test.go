package main

import (
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestRequiredComputerGuide(t *testing.T) {
	host, f, _ := fixtureForwarder(t)
	f.config.requireGuide = true
	server := httptest.NewServer(host)
	defer server.Close()
	endpoint := server.URL + "/mcp"
	denied := rpc(t, endpoint, "tools/call", map[string]any{"name": "cua_observe", "arguments": map[string]any{}})
	if string(denied["isError"]) != "true" || !strings.Contains(string(denied["content"]), "no desktop action was sent") {
		t.Fatal("unread guide did not block forwarding")
	}
	resource := rpc(t, endpoint, "resources/read", map[string]any{"uri": computerGuideURI})
	receipt := regexp.MustCompile(`guide_receipt: ([A-Za-z0-9_-]+)`).FindSubmatch(resource["contents"])
	if len(receipt) != 2 {
		t.Fatal("resource did not return a guide receipt")
	}
	result := rpc(t, endpoint, "tools/call", map[string]any{"name": "cua_observe", "arguments": map[string]any{"guide_receipt": string(receipt[1]), "label": "guided"}})
	if string(result["isError"]) == "true" || !strings.Contains(string(result["content"]), "guided") || strings.Contains(string(result["content"]), "guide_receipt") {
		t.Fatal("valid receipt was not stripped and forwarded")
	}
	guide := rpc(t, endpoint, "tools/call", map[string]any{"name": "computer_read_guide", "arguments": map[string]any{}})
	if strings.Contains(strings.ToLower(string(guide["content"])), "hermes") {
		t.Fatal("runtime guide references an external agent")
	}
	if !strings.Contains(string(guide["content"]), "Verify, then escalate") {
		t.Fatal("tool fallback omitted guide")
	}
}

func TestGuideReceiptIsolation(t *testing.T) {
	g := newComputerGuide()
	first := context.WithValue(context.Background(), guideScopeKey{}, "first")
	second := context.WithValue(context.Background(), guideScopeKey{}, "second")
	raw, _ := json.Marshal(map[string]any{"guide_receipt": g.receipt(first)})
	params := &mcp.CallToolParamsRaw{Arguments: raw}
	if _, err := g.authorize(second, params); err == nil {
		t.Fatal("receipt crossed services")
	}
	if _, err := newComputerGuide().authorize(first, params); err == nil {
		t.Fatal("receipt survived driver restart")
	}
}

func TestAdditionalCuaTools(t *testing.T) {
	host, f, _ := fixtureForwarder(t)
	f.config.requireGuide = true
	f.config.acceptTool = acceptCuaTool
	f.config.describeTool = describeCuaTool
	f.config.prepareArguments = prepareCuaArguments
	f.config.prepareResult = prepareCuaImageResult
	server := httptest.NewServer(host)
	defer server.Close()
	endpoint := server.URL + "/mcp"
	guide := rpc(t, endpoint, "tools/call", map[string]any{"name": "computer_read_guide", "arguments": map[string]any{}})
	receipt := regexp.MustCompile(`guide_receipt: ([A-Za-z0-9_-]+)`).FindSubmatch(guide["content"])
	if len(receipt) != 2 {
		t.Fatal("receipt missing")
	}
	inputs := map[string]map[string]any{
		"verify_state":     {"pid": 1, "window_id": 2, "expect": []any{map[string]any{"window": map[string]any{"exists": true}}}, "image_format": "jpeg"},
		"set_window_frame": {"pid": 1, "window_id": 2, "x": 10, "y": 20, "width": 800, "height": 600},
		"clipboard_read":   {"include_text": true},
		"clipboard_write":  {"text": "task text"},
	}
	for name, args := range inputs {
		t.Run(name, func(t *testing.T) {
			args["guide_receipt"] = string(receipt[1])
			result := rpc(t, endpoint, "tools/call", map[string]any{"name": "cua_" + name, "arguments": args})
			if string(result["isError"]) == "true" {
				t.Fatalf("tool not forwarded: %s", result["content"])
			}
			if strings.Contains(string(result["content"]), "guide_receipt") || strings.Contains(string(result["content"]), "image_format") {
				t.Fatal("adapter fields reached driver")
			}
		})
	}
}
