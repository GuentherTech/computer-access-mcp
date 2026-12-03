package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestDesktopToolsCatalog(t *testing.T) {
	host := newComputerMCPHost(testToken, &powerShell{})
	defer host.close()
	server := httptest.NewServer(host)
	defer server.Close()
	endpoint := server.URL + "/mcp"
	tools := func() map[string]json.RawMessage {
		var entries []struct {
			Name        string
			InputSchema json.RawMessage
		}
		if err := json.Unmarshal(rpc(t, endpoint, "tools/list", map[string]any{})["tools"], &entries); err != nil {
			t.Fatal(err)
		}
		result := make(map[string]json.RawMessage)
		for _, entry := range entries {
			result[entry.Name] = entry.InputSchema
		}
		return result
	}
	before := tools()
	if len(before) != 1 || before["powershell"] == nil {
		t.Fatalf("initial catalog: %v", before)
	}
	host.configure(computerUseConfig{Enabled: true})
	after := tools()
	if !desktopSupported {
		if len(after) != 1 {
			t.Fatalf("unsupported platform catalog: %v", after)
		}
		return
	}
	expected := map[string][]string{
		"desktop_start_session": {"pointer_mode"},
		"desktop_list_windows":  {},
		"desktop_focus":         {"session", "window_id"},
		"desktop_capture":       {"session", "window_id"},
		"desktop_click":         {"session", "capture_id", "x", "y"},
		"desktop_keys":          {"session", "capture_id", "text", "keys"},
		"desktop_end_session":   {"session"},
	}
	if len(after) != len(expected)+1 || after["powershell"] == nil {
		t.Fatalf("enabled catalog has unexpected tools: %v", after)
	}
	for tool, fields := range expected {
		var schema struct{ Properties map[string]json.RawMessage }
		if err := json.Unmarshal(after[tool], &schema); err != nil {
			t.Fatalf("%s schema: %v", tool, err)
		}
		for _, field := range fields {
			if schema.Properties[field] == nil {
				t.Fatalf("%s missing %s: %s", tool, field, after[tool])
			}
		}
	}
	result := rpc(t, endpoint, "tools/call", map[string]any{"name": "desktop_end_session", "arguments": map[string]string{"session": "unknown"}})
	if string(result["isError"]) != "true" {
		t.Fatalf("unknown session result: %v", result)
	}
	host.close()
	if after := tools(); len(after) != 1 || after["powershell"] == nil {
		t.Fatalf("disabled catalog: %v", after)
	}
}
