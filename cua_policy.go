package main

import (
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const cuaInstructions = `REQUIRED: read computer-access://guides/computer-use or call computer_read_guide before ANY cua_ tool. Copy its guide_receipt into every cua_ call. The server refuses calls without a valid receipt. Read again after driver restarts.
Desktop and lifecycle session tools are exposed. After reading the guide, start a named session, repeat that label on tools that accept session, inspect its state as needed, and end only that session when the task is complete. Browser setup, driver configuration, updates, and recording tools are not part of this endpoint.
For visible desktop tasks: start with a screenshot, identify the intended control visually, click/type, then take a fresh screenshot to verify. Accessibility is an optional aid, not the default. For a locked desktop or failed input delivery, stop and report the obstacle. Never substitute PowerShell, an API, or another channel to complete that same visible task unless the user explicitly changes the requested method. Never claim a message was sent without observing the result.
Use the existing browser as a normal desktop window; do not attempt to enable DevTools or attach browser profiles.
Window snapshots default to 250 UI elements and depth 12. A partial tree does not prove a control is absent: inspect the image, use query, or explicitly request a larger bound.
Use cua_get_desktop_state for a screenshot without walking a large UI tree. Use screenshot pixel coordinates with the correct window or desktop target.
Keep screenshot_out_file unset for remote observation: a local file path is not an image the remote model can see.
If browser inspection requires a profile grant, respect the refusal and use native window screenshots for the user's authorized task; do not repeat refused setup calls.
If images are not visible to your client, report that limitation explicitly instead of treating a text-only snapshot as visual verification.
Do not run computer actions in parallel. After a timeout, inspect state before deciding whether an action needs retrying.
`

func acceptCuaTool(tool *mcp.Tool) bool {
	switch tool.Name {
	case "list_apps", "list_windows", "launch_app", "bring_to_front",
		"start_session", "get_session", "list_sessions", "end_session",
		"verify_state", "set_window_frame", "clipboard_read", "clipboard_write",
		"get_window_state", "get_desktop_state", "zoom", "click", "double_click",
		"right_click", "drag", "scroll", "type_text", "set_value", "press_key", "hotkey":
		return true
	}
	return false
}

func prepareCuaArguments(name string, raw json.RawMessage) (json.RawMessage, error) {
	if !cuaImageTool(name) {
		return raw, nil
	}
	var args map[string]json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("window state arguments must be an object: %w", err)
		}
	}
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	if _, _, err := cuaImageOptions(name, raw); err != nil {
		return nil, err
	}
	delete(args, "image_format")
	delete(args, "image_only")
	delete(args, "include_accessibility")
	if name == "get_window_state" {
		accessibility, err := cuaAccessibilityRequested(raw)
		if err != nil {
			return nil, err
		}
		if !accessibility {
			args["max_elements"] = json.RawMessage("1")
			args["max_depth"] = json.RawMessage("1")
		}
		if _, supplied := args["max_elements"]; !supplied {
			args["max_elements"] = json.RawMessage("250")
		}
		if _, supplied := args["max_depth"]; !supplied {
			args["max_depth"] = json.RawMessage("12")
		}
	}
	return json.Marshal(args)
}

// Include guidance in descriptions because some clients omit server instructions.
func describeCuaTool(tool *mcp.Tool) {
	// Keep the upstream schemas and selectors, while replacing long repeated
	// implementation notes with the instructions a model needs to act correctly.
	var schema map[string]any
	if encoded, err := json.Marshal(tool.InputSchema); err == nil && json.Unmarshal(encoded, &schema) == nil {
		if props, ok := schema["properties"].(map[string]any); ok {
			if tool.Name == "get_window_state" {
				props["include_accessibility"] = map[string]any{"type": "boolean", "default": false, "description": "Optional aid: include a bounded accessibility tree when the screenshot is unclear. Default returns the window screenshot only. Explicit query or tree bounds also opt into accessibility unless this is false."}
				tool.OutputSchema = nil
			}
			if cuaImageTool(tool.Name) {
				props["image_format"] = map[string]any{"type": "string", "enum": []string{"jpeg", "png"}, "default": "jpeg", "description": "JPEG reduces image payload size without changing pixel dimensions. PNG preserves the original PNG bytes."}
				if tool.Name == "get_desktop_state" {
					props["image_only"] = map[string]any{"type": "boolean", "default": true, "description": "Return only the image for client compatibility. Set false to include the driver's text and structured metadata."}
					tool.OutputSchema = nil
				}
			}
			guidance := map[string]string{
				"delivery_mode":       "Try background first. Use foreground only after background_unavailable or a verified no-op; it may briefly change focus.",
				"target":              "Use the exact window or primary desktop observed in the latest screenshot. Window targets use window-local screenshot pixels; desktop targets use screen pixels.",
				"session":             "Optional task label. Reuse the same label on every call that accepts it, or consistently omit it.",
				"element_token":       "Token from the latest cua_get_window_state for this exact window. Refresh the snapshot if stale.",
				"element_index":       "Index from the latest snapshot. Also pass its snapshot_id and window_id. Prefer element_token.",
				"screenshot_out_file": "For file export only. Omit for remote observation: setting this returns a file path instead of a visible image.",
			}
			for name, description := range guidance {
				if prop, ok := props[name].(map[string]any); ok {
					prop["description"] = description
				}
			}
			if tool.Name == "get_window_state" {
				for name, value := range map[string]int{"max_elements": 250, "max_depth": 12} {
					if prop, ok := props[name].(map[string]any); ok {
						delete(prop, "default")
						prop["description"] = fmt.Sprintf("Optional accessibility bound, default %d when the tree is requested. Setting a bound opts into accessibility. Omit for the screenshot-first default.", value)
					}
				}
			}
		}
		tool.InputSchema = schema
	}
	switch tool.Name {
	case "verify_state":
		tool.Description = "Check expected state in one exact pid/window_id after an action. Supply one to eight expect predicates for window existence/bounds or accessible element existence, enabled/selected state, or value. Results may be satisfied, unsatisfied, or unknown: unknown is never success. timeout_ms bounds the wait, stable_samples requires consecutive matching observations. include_screenshot optionally returns visual evidence. This verifies state; it does not perform input."
	case "set_window_frame":
		tool.Description = "Move or resize one exact pid/window_id using x, y, width, height in desktop coordinates from cua_list_windows. The driver reads back actual geometry. Use when the task needs more room or a window must be repositioned. This changes the user's layout. Capture again after resizing or moving before using element handles or pixel coordinates."
	case "clipboard_read":
		tool.Description = "Inspect system clipboard types. Plain text is returned only with include_text=true; request text only when needed for the user's task. The clipboard is shared across applications and sessions and may contain unrelated private data. Do not print secrets or inspect unrelated clipboard contents."
	case "clipboard_write":
		tool.Description = "Replace the system clipboard with exactly one of text, image_path, or file_path. Paths must be absolute and refer to files on this PC. This changes the user's shared clipboard. Use for task-related copy/paste; verify the intended target field before pasting with cua_hotkey, then verify the result. Do not overwrite the clipboard unnecessarily or treat a successful write as a successful paste."
	case "start_session":
		tool.Description = "Start or resume a named computer-use lifecycle session before a multi-step task. Choose a short unique public session label and reuse it on every later tool that accepts session. This explicitly revives an ended label; ordinary actions do not. Optionally choose the initial cursor_theme. Do not use deprecated capture_scope: choose a window or desktop target per action. End your session with cua_end_session when finished."
	case "get_session":
		tool.Description = "Inspect lifecycle, cursor, recording, and idle status of your named session. Pass the same session label used with cua_start_session. Omitting session inspects the shared connection's implicit session. This does not capture the screen or verify an app change."
	case "list_sessions":
		tool.Description = "List lifecycle session summaries on the driver connection, with limit and cursor for pagination. This connection is shared across this PC's services, so listed sessions may belong to other tasks. Identify your own label; do not end or change another task's session."
	case "end_session":
		tool.Description = "End your named lifecycle session and release its cursor, recording, and configuration state. Pass the exact session label you started. Idempotent. This does not close the target app or shut down the driver. Do not omit session unless you intentionally mean the shared implicit session. To reuse an ended label, explicitly call cua_start_session again."
	case "list_apps":
		tool.Description = "List apps. For an open window's pid and window_id, use cua_list_windows instead. Use PowerShell for file and process work."
	case "list_windows":
		tool.Description = "Find the app window for the task. Returns app_name, title, pid, window_id, bounds, and visibility. Use on_screen_only=true to start, or filter by pid. Next call cua_get_window_state with the exact pid and window_id and inspect its image."
	case "get_window_state":
		tool.Description = "Take a screenshot of one exact pid/window_id from cua_list_windows. Screenshot-first default: inspect the image and use its window-local pixels for actions. include_accessibility=true optionally adds a bounded UI tree when visual identification is unclear; query or explicit tree bounds also opt in. Do not treat missing tree elements as absent controls. Leave screenshot_out_file unset. Capture again after input to verify. A locked desktop or delivery failure requires stopping and reporting, not switching to PowerShell or claiming success."
	case "get_desktop_state":
		tool.Description = "Take a desktop screenshot as MCP IMAGE content at native pixel dimensions. Defaults to compact JPEG, image_only=true. Set image_format=png for the original PNG, or image_only=false to include driver metadata. Inspect the actual image before acting; use its native pixel coordinates with a desktop target. Leave screenshot_out_file unset so the image reaches the model. If your client does not supply the image, say so explicitly."
	case "click", "double_click", "right_click":
		tool.Description = "Click the intended control identified in a fresh screenshot, using x/y in that exact window's screenshot pixels and its window target. Desktop screenshot pixels require a desktop target. Optional accessibility tokens may help identify unclear controls. Never guess hidden positions. Try background first; foreground is only an authorized response to background_unavailable or a verified no-op. Capture afterward and visually verify. If the desktop is locked or input cannot be delivered reliably, stop and report; do not substitute PowerShell or claim completion."
	case "type_text":
		tool.Description = "Type into the intended field located in a fresh screenshot, using that exact window target and screenshot coordinates. Accessibility tokens are an optional aid. Do not assume focus. Capture afterward to verify the intended field changed. Stop and report locked-desktop or unreliable delivery failures; do not substitute PowerShell, clipboard automation, or an API to finish a failed visible-desktop task without the user's explicit change of approach."
	case "press_key", "hotkey":
		tool.Description = "Send a key or key combination to the exact target window or currently focused desktop app. Use the schema's key/keys fields. For a specific field, target its current element_token or screenshot coordinates. Try background delivery first; use foreground only after background_unavailable or a verified no-op. Take a fresh screenshot afterward to verify the result."
	case "set_value":
		tool.Description = "Set a supported accessible field, slider, or selector using its fresh element_token and exact window target. Prefer this to fragile sequences of clicks. Follow the live value schema, then capture again to verify the intended value."
	case "scroll":
		tool.Description = "Scroll the exact target window or desktop region in the requested direction. Use a small amount, then take a fresh screenshot to see the newly visible controls. Try background delivery first; use foreground only after background_unavailable or a verified no-op."
	case "zoom":
		tool.Description = "Get a cropped image of small text or controls in the current window screenshot. Supply pid, window_id, and x1/y1/x2/y2 in that screenshot's pixels. Read the returned image. If acting on coordinates measured in the zoomed image, set from_zoom=true on the action."
	}
}

func toolFailure(code, message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Meta: mcp.Meta{"computer-access/error": code}, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}
