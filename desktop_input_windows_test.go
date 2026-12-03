//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/json"
	"image"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestDesktopInput(t *testing.T) {
	if os.Getenv("TEST_DESKTOP_INPUT") != "1" {
		t.Skip("requires the interactive Windows desktop")
	}
	if err := desktopInteractive(); err != nil {
		t.Fatal(err)
	}
	t.Run("primary", func(t *testing.T) { testDesktopInput(t, image.Pt(120, 120)) })
	left, _, _ := deskMetrics.Call(76)
	top, _, _ := deskMetrics.Call(77)
	width, _, _ := deskMetrics.Call(78)
	height, _, _ := deskMetrics.Call(79)
	primaryWidth, _, _ := deskMetrics.Call(0)
	primaryHeight, _, _ := deskMetrics.Call(1)
	secondary := image.Pt(int(int32(left)), int(int32(top)))
	switch {
	case secondary.X < 0:
		secondary.Y = 0
	case secondary.Y < 0:
		secondary.X = 0
	case width > primaryWidth:
		secondary.X = int(primaryWidth)
	case height > primaryHeight:
		secondary.Y = int(primaryHeight)
	default:
		return
	}
	t.Run("secondary", func(t *testing.T) { testDesktopInput(t, secondary.Add(image.Pt(120, 120))) })
}

func testDesktopInput(t *testing.T, origin image.Point) {
	type fixture struct{ window, edit uintptr }
	setup := make(chan fixture, 1)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer desktopThread()()
		instance, _, _ := iconModuleHandle.Call(0)
		static := windows.StringToUTF16Ptr("STATIC")
		title := windows.StringToUTF16Ptr("Computer Access desktop test")
		window, _, _ := overlayCreate.Call(0, uintptr(unsafe.Pointer(static)), uintptr(unsafe.Pointer(title)), 0x10CF0000, uintptr(origin.X), uintptr(origin.Y), 420, 240, 0, 0, instance, 0)
		if window == 0 {
			setup <- fixture{}
			return
		}
		defer overlayDestroy.Call(window)
		editClass := windows.StringToUTF16Ptr("EDIT")
		edit, _, _ := overlayCreate.Call(0x200, uintptr(unsafe.Pointer(editClass)), 0, 0x50000080, 60, 50, 230, 32, window, 100, instance, 0)
		if edit == 0 {
			setup <- fixture{}
			return
		}
		overlayShow.Call(window, 6) // SW_MINIMIZE
		setup <- fixture{window, edit}
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				var msg [64]byte
				for {
					n, _, _ := overlayPeek.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 1)
					if n == 0 {
						break
					}
					desktopUser.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg[0])))
					overlayDispatch.Call(uintptr(unsafe.Pointer(&msg[0])))
				}
			}
		}
	}()
	defer func() { close(stop); <-done }()
	ui := <-setup
	if ui.window == 0 {
		t.Fatal("could not open input fixture")
	}
	awaitDesktop(t, func() bool {
		minimized, _, _ := deskIconic.Call(ui.window)
		return minimized != 0 && desktopForeground() != ui.window
	}, "test window to minimize")

	host := newComputerMCPHost(testToken, &powerShell{})
	defer host.close()
	host.configure(computerUseConfig{Enabled: true})
	server := httptest.NewServer(host)
	defer server.Close()
	call := func(name string, args map[string]any, wantError bool) map[string]json.RawMessage {
		t.Helper()
		result := rpc(t, server.URL+"/mcp", "tools/call", map[string]any{"name": name, "arguments": args})
		if (string(result["isError"]) == "true") != wantError {
			t.Fatalf("%s: %s", name, result["content"])
		}
		return result
	}
	structured := func(result map[string]json.RawMessage, key string) string {
		t.Helper()
		var object map[string]json.RawMessage
		if err := json.Unmarshal(result["structuredContent"], &object); err != nil {
			t.Fatal(err)
		}
		var value string
		if err := json.Unmarshal(object[key], &value); err != nil || value == "" {
			t.Fatalf("missing %s: %v", key, object)
		}
		return value
	}
	session := structured(call("desktop_start_session", map[string]any{}, false), "session")
	call("desktop_focus", map[string]any{"session": session, "window_id": ui.window}, false)
	if desktopForeground() != ui.window {
		t.Fatal("desktop focus did not activate the minimized test window")
	}
	if got := countDesktopIndicators(); got != 4 {
		t.Fatalf("expected four visible border edges, got %d", got)
	}
	capture := func() string {
		t.Helper()
		result := call("desktop_capture", map[string]any{"session": session, "window_id": ui.window}, false)
		var content []struct {
			Type, MIMEType string
			Data           []byte
		}
		if err := json.Unmarshal(result["content"], &content); err != nil || len(content) != 1 || content[0].Type != "image" || content[0].MIMEType != "image/jpeg" || len(content[0].Data) == 0 {
			t.Fatalf("unexpected screenshot content, decode error: %v", err)
		}
		return structured(result, "capture_id")
	}
	var field winRect
	desktopUser.NewProc("GetWindowRect").Call(ui.edit, uintptr(unsafe.Pointer(&field)))
	display, err := desktopDisplay(ui.window)
	if err != nil {
		t.Fatal(err)
	}
	at := field.rect().Min.Add(image.Pt(30, 14)).Sub(display.Min)
	cursor := func() winPoint {
		var p winPoint
		deskCursor.Call(uintptr(unsafe.Pointer(&p)))
		return p
	}
	snapshot := capture()
	before := cursor()
	clickArgs := map[string]any{"session": session, "capture_id": snapshot, "x": at.X, "y": at.Y}
	call("desktop_click", clickArgs, false)
	if after := cursor(); after != before {
		t.Fatalf("mouse click did not restore the pointer from %v to %v", after, before)
	}
	if got := countDesktopIndicators(); got < 5 {
		t.Fatalf("expected a visible assistant pointer, got %d indicator windows", got)
	}
	call("desktop_click", clickArgs, true)
	// Let the fixture process the mouse input before observing its post-click state.
	time.Sleep(80 * time.Millisecond)
	call("desktop_keys", map[string]any{"session": session, "capture_id": capture(), "text": "Native desktop ✓"}, false)
	awaitDesktop(t, func() bool {
		var value [128]uint16
		desktopUser.NewProc("SendMessageW").Call(ui.edit, 0x000D, uintptr(len(value)), uintptr(unsafe.Pointer(&value[0])))
		return windows.UTF16ToString(value[:]) == "Native desktop ✓"
	}, "test edit field to receive the typed text")
	finalCapture := capture()
	call("desktop_focus", map[string]any{"session": session, "window_id": ui.window}, false)
	stale := call("desktop_click", map[string]any{"session": session, "capture_id": finalCapture, "x": -1, "y": -1}, true)
	if !strings.Contains(string(stale["content"]), "capture is stale") {
		t.Fatalf("focus did not invalidate the previous capture: %s", stale["content"])
	}
	call("desktop_end_session", map[string]any{"session": session}, false)
	if got := countDesktopIndicators(); got != 0 {
		t.Fatalf("%d visible indicator windows remain after session end", got)
	}
}

func countDesktopIndicators() int {
	find := desktopUser.NewProc("FindWindowExW")
	count := 0
	for previous := uintptr(0); ; {
		window, _, _ := find.Call(0, previous, uintptr(unsafe.Pointer(overlayClass)), 0)
		if window == 0 {
			return count
		}
		previous = window
		if visible, _, _ := deskVisible.Call(window); visible != 0 {
			count++
		}
	}
}

func awaitDesktop(t *testing.T, condition func() bool, description string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if condition() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", description)
}
