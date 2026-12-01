package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCuaBoundedObservation(t *testing.T) {
	host, forwarder, _ := fixtureForwarder(t)
	forwarder.config.prepareArguments = prepareCuaArguments
	forwarder.config.describeTool = describeCuaTool
	forwarder.config.acceptTool = acceptCuaTool
	server := httptest.NewServer(host)
	defer server.Close()
	catalog := rpc(t, server.URL+"/mcp", "tools/list", map[string]any{})
	var tools []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(catalog["tools"], &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) != 7 {
		t.Fatalf("non-desktop fixture tools leaked into Cua catalog: %s", catalog["tools"])
	}
	for _, tool := range tools {
		if tool.Name != "powershell" && tool.Name != "cua_get_window_state" && tool.Name != "cua_get_desktop_state" && tool.Name != "cua_verify_state" && tool.Name != "cua_set_window_frame" && tool.Name != "cua_clipboard_read" && tool.Name != "cua_clipboard_write" {
			t.Fatalf("unexpected Cua tool: %s", tool.Name)
		}
	}
	for _, input := range []map[string]any{{}, {"max_elements": 800, "max_depth": 20}} {
		result := rpc(t, server.URL+"/mcp", "tools/call", map[string]any{"name": "cua_get_window_state", "arguments": input})
		var content []struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(result["content"], &content); err != nil {
			t.Fatal(err)
		}
		var sent map[string]int
		if err := json.Unmarshal([]byte(content[0].Text), &sent); err != nil {
			t.Fatal(err)
		}
		if len(input) == 0 {
			if sent["max_elements"] != 1 || sent["max_depth"] != 1 {
				t.Fatalf("unsafe observation defaults: %v", sent)
			}
		} else if sent["max_elements"] != 800 || sent["max_depth"] != 20 {
			t.Fatal("explicit bounds changed")
		}
	}
}

func TestCuaDeadlineAndQueue(t *testing.T) {
	host, forwarder, dir := fixtureForwarder(t)
	forwarder.config.callTimeout = time.Second
	forwarder.config.queueTimeout = 50 * time.Millisecond
	server := httptest.NewServer(host)
	defer server.Close()
	first := make(chan map[string]json.RawMessage, 1)
	failures := make(chan error, 1)
	go func() {
		result, err := rpcRequest(server.URL+"/mcp", "tools/call", map[string]any{"name": "cua_block", "arguments": map[string]any{}})
		if err != nil {
			failures <- err
		}
		first <- result
	}()
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "started")); return err == nil }, "blocked driver call")
	busy := rpc(t, server.URL+"/mcp", "tools/call", map[string]any{"name": "cua_observe", "arguments": map[string]any{}})
	if string(busy["isError"]) != "true" || !strings.Contains(string(busy["_meta"]), "busy") {
		t.Fatalf("queued action did not fail promptly: %v", busy)
	}
	result := <-first
	select {
	case err := <-failures:
		t.Fatal(err)
	default:
	}
	if string(result["isError"]) != "true" || !strings.Contains(string(result["_meta"]), "timeout") || !strings.Contains(string(result["content"]), "may have reached") {
		t.Fatalf("deadline failure lacks recovery guidance: %v", result)
	}
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "canceled")); return err == nil }, "upstream deadline cancellation")
	rpc(t, server.URL+"/mcp", "tools/call", map[string]any{"name": "cua_observe", "arguments": map[string]any{}})
}
