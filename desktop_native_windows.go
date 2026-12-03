//go:build windows && (amd64 || arm64)

package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const desktopSupported = true

var (
	desktopUser       = windows.NewLazySystemDLL("user32.dll")
	desktopGDI        = windows.NewLazySystemDLL("gdi32.dll")
	desktopDWM        = windows.NewLazySystemDLL("dwmapi.dll")
	deskForeground    = desktopUser.NewProc("GetForegroundWindow")
	deskSetForeground = desktopUser.NewProc("SetForegroundWindow")
	deskShowAsync     = desktopUser.NewProc("ShowWindowAsync")
	deskKeyState      = desktopUser.NewProc("GetAsyncKeyState")
	deskVisible       = desktopUser.NewProc("IsWindowVisible")
	deskIconic        = desktopUser.NewProc("IsIconic")
	deskEnum          = desktopUser.NewProc("EnumWindows")
	deskTitle         = desktopUser.NewProc("GetWindowTextW")
	deskPID           = desktopUser.NewProc("GetWindowThreadProcessId")
	deskAncestor      = desktopUser.NewProc("GetAncestor")
	deskAtPoint       = desktopUser.NewProc("WindowFromPoint")
	deskMonitor       = desktopUser.NewProc("MonitorFromWindow")
	deskMonitorInfo   = desktopUser.NewProc("GetMonitorInfoW")
	deskDPI           = desktopUser.NewProc("SetThreadDpiAwarenessContext")
	deskOpenInput     = desktopUser.NewProc("OpenInputDesktop")
	deskCloseInput    = desktopUser.NewProc("CloseDesktop")
	deskObjectInfo    = desktopUser.NewProc("GetUserObjectInformationW")
	deskLastInput     = desktopUser.NewProc("GetLastInputInfo")
	deskGetDC         = desktopUser.NewProc("GetDC")
	deskReleaseDC     = desktopUser.NewProc("ReleaseDC")
	deskMetrics       = desktopUser.NewProc("GetSystemMetrics")
	deskCursor        = desktopUser.NewProc("GetCursorPos")
	deskSetCursor     = desktopUser.NewProc("SetCursorPos")
	deskSend          = desktopUser.NewProc("SendInput")
	deskInitTouch     = desktopUser.NewProc("InitializeTouchInjection")
	deskInjectTouch   = desktopUser.NewProc("InjectTouchInput")
	deskGetFrame      = desktopDWM.NewProc("DwmGetWindowAttribute")
	deskCreateDC      = desktopGDI.NewProc("CreateCompatibleDC")
	deskDeleteDC      = desktopGDI.NewProc("DeleteDC")
	deskSelect        = desktopGDI.NewProc("SelectObject")
	deskDeleteObject  = desktopGDI.NewProc("DeleteObject")
	deskDIB           = desktopGDI.NewProc("CreateDIBSection")
	deskBitBlt        = desktopGDI.NewProc("BitBlt")
	deskFlush         = desktopGDI.NewProc("GdiFlush")
)

type winPoint struct{ X, Y int32 }
type winRect struct{ Left, Top, Right, Bottom int32 }

func (r winRect) rect() image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

func desktopThread() func() {
	runtime.LockOSThread()
	previous, _, _ := deskDPI.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	return func() {
		if previous != 0 {
			deskDPI.Call(previous)
		}
		runtime.UnlockOSThread()
	}
}

func desktopInteractive() error {
	handle, _, _ := deskOpenInput.Call(0, 0, 1)
	if handle == 0 {
		return errors.New("Windows input desktop is unavailable or locked")
	}
	defer deskCloseInput.Call(handle)
	var name [64]uint16
	ok, _, _ := deskObjectInfo.Call(handle, 2, uintptr(unsafe.Pointer(&name[0])), unsafe.Sizeof(name), 0)
	if ok == 0 || windows.UTF16ToString(name[:]) != "Default" {
		return errors.New("Windows input desktop is unavailable or locked")
	}
	return nil
}

func desktopForeground() uintptr {
	w, _, _ := deskForeground.Call()
	return w
}

var desktopWindowList struct {
	sync.Mutex
	foreground uintptr
	windows    []desktopWindow
}

func desktopWindows() ([]desktopWindow, error) {
	if err := desktopInteractive(); err != nil {
		return nil, err
	}
	desktopWindowList.Lock()
	defer desktopWindowList.Unlock()
	desktopWindowList.foreground = desktopForeground()
	desktopWindowList.windows = make([]desktopWindow, 0)
	ok, _, err := deskEnum.Call(deskEnumCallback, 0)
	result := desktopWindowList.windows
	desktopWindowList.windows = nil
	if ok == 0 {
		return nil, fmt.Errorf("could not list desktop windows: %w", err)
	}
	return result, nil
}

var deskEnumCallback = windows.NewCallback(func(window, _ uintptr) uintptr {
	visible, _, _ := deskVisible.Call(window)
	if visible == 0 {
		return 1
	}
	var title [512]uint16
	n, _, _ := deskTitle.Call(window, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	if n != 0 {
		minimized, _, _ := deskIconic.Call(window)
		desktopWindowList.windows = append(desktopWindowList.windows, desktopWindow{
			ID:         uint64(window),
			Title:      windows.UTF16ToString(title[:]),
			Foreground: window == desktopWindowList.foreground,
			Minimized:  minimized != 0,
		})
	}
	return 1
})

func desktopFocus(ctx context.Context, window uintptr) error {
	if err := desktopInteractive(); err != nil {
		return err
	}
	var pid uint32
	deskPID.Call(window, uintptr(unsafe.Pointer(&pid)))
	root, _, _ := deskAncestor.Call(window, 2) // GA_ROOT
	visible, _, _ := deskVisible.Call(window)
	if window == 0 || root != window || visible == 0 || pid == 0 {
		return errors.New("window is unavailable; list windows and select a current window ID")
	}
	sameWindow := func() bool {
		var currentPID uint32
		deskPID.Call(window, uintptr(unsafe.Pointer(&currentPID)))
		shown, _, _ := deskVisible.Call(window)
		return shown != 0 && currentPID == pid
	}
	restored := func() bool {
		minimized, _, _ := deskIconic.Call(window)
		return minimized == 0 && sameWindow()
	}
	wasMinimized := !restored()
	if wasMinimized {
		deskShowAsync.Call(window, 9) // SW_RESTORE
		if !waitForDesktopFocus(ctx, time.Second, restored) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("Windows did not restore the minimized window")
		}
	}
	foreground := func() bool { return desktopForeground() == window && restored() }
	finish := func() error {
		if !wasMinimized {
			return nil
		}
		// A restored window can reach the foreground before its frame settles.
		var last winRect
		var stableSince time.Time
		if waitForDesktopFocus(ctx, 900*time.Millisecond, func() bool {
			var frame winRect
			status, _, _ := deskGetFrame.Call(window, 9, uintptr(unsafe.Pointer(&frame)), unsafe.Sizeof(frame))
			if status != 0 || !foreground() || frame.rect().Empty() {
				stableSince = time.Time{}
				return false
			}
			now := time.Now()
			if frame != last || stableSince.IsZero() {
				last, stableSince = frame, now
			}
			return now.Sub(stableSince) >= 150*time.Millisecond
		}) {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return errors.New("the restored window did not settle in the foreground; list windows and try again")
	}
	if foreground() {
		return finish()
	}

	previous := desktopForeground()
	deskSetForeground.Call(window)
	if waitForDesktopFocus(ctx, 160*time.Millisecond, foreground) {
		return finish()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !restored() {
		return errors.New("window changed while activating; list windows and try again")
	}
	if current := desktopForeground(); current != 0 && current != previous {
		return errors.New("the foreground window changed while activating; list windows and try again")
	}
	for _, key := range []uintptr{0x10, 0x11, 0x12, 0x5b, 0x5c} { // Shift, Ctrl, Alt, Windows
		state, _, _ := deskKeyState.Call(key)
		if state&0x8000 != 0 {
			return errors.New("a modifier key is held; release it before activating the window")
		}
	}

	// Alt lets Windows reconsider a foreground request from a background process.
	if err := desktopKeys("", []string{"alt"}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !restored() {
		return errors.New("window changed while activating; list windows and try again")
	}
	deskSetForeground.Call(window)
	if waitForDesktopFocus(ctx, 350*time.Millisecond, foreground) {
		return finish()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("Windows denied foreground activation; bring the target window forward manually")
}

func waitForDesktopFocus(ctx context.Context, timeout time.Duration, check func() bool) bool {
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		if ctx.Err() != nil {
			return false
		}
		if check() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return check()
		case <-tick.C:
		}
	}
}

func desktopDisplay(window uintptr) (image.Rectangle, error) {
	monitor, _, _ := deskMonitor.Call(window, 2) // nearest monitor
	info := struct {
		Size          uint32
		Monitor, Work winRect
		Flags         uint32
	}{}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := deskMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return image.Rectangle{}, errors.New("could not identify the target monitor")
	}
	return info.Monitor.rect(), nil
}

func desktopTarget(window uintptr) (image.Rectangle, uintptr, error) {
	if err := desktopInteractive(); err != nil {
		return image.Rectangle{}, 0, err
	}
	if window == 0 || window != desktopForeground() {
		return image.Rectangle{}, 0, errors.New("target window is not foreground; use desktop_focus and take a fresh capture")
	}
	visible, _, _ := deskVisible.Call(window)
	minimized, _, _ := deskIconic.Call(window)
	if visible == 0 || minimized != 0 {
		return image.Rectangle{}, 0, errors.New("target window is hidden or minimized")
	}
	var frame winRect
	status, _, _ := deskGetFrame.Call(window, 9, uintptr(unsafe.Pointer(&frame)), unsafe.Sizeof(frame)) // extended frame bounds in physical pixels
	var pid uint32
	deskPID.Call(window, uintptr(unsafe.Pointer(&pid)))
	if status != 0 || pid == 0 || frame.rect().Empty() {
		return image.Rectangle{}, 0, errors.New("could not identify the target window bounds")
	}
	return frame.rect(), uintptr(pid), nil
}

func desktopPointBelongs(point image.Point, window uintptr) bool {
	coords := winPoint{int32(point.X), int32(point.Y)}
	hit, _, _ := deskAtPoint.Call(*(*uintptr)(unsafe.Pointer(&coords)))
	root, _, _ := deskAncestor.Call(hit, 2) // GA_ROOT, so child controls count
	return hit == window || root == window
}

func desktopInputTick() (uint32, error) {
	info := struct{ Size, Tick uint32 }{Size: 8}
	ok, _, _ := deskLastInput.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0, errors.New("could not check for local input")
	}
	return info.Tick, nil
}

type desktopBitmapInfo struct {
	Size                   uint32
	Width, Height          int32
	Planes, Bits           uint16
	Compression, ImageSize uint32
	XPerMeter, YPerMeter   int32
	Colors, Important      uint32
}

func desktopScreenshot(bounds image.Rectangle) (*image.RGBA, error) {
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 || int64(w)*int64(h) > 36_000_000 {
		return nil, errors.New("monitor dimensions are outside the capture limit")
	}
	screen, _, _ := deskGetDC.Call(0)
	if screen == 0 {
		return nil, errors.New("could not read the screen")
	}
	defer deskReleaseDC.Call(0, screen)
	dc, _, _ := deskCreateDC.Call(screen)
	if dc == 0 {
		return nil, errors.New("could not allocate the screen capture")
	}
	defer deskDeleteDC.Call(dc)
	info := desktopBitmapInfo{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, Bits: 32}
	var pixels unsafe.Pointer
	bitmap, _, _ := deskDIB.Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bitmap == 0 || pixels == nil {
		return nil, errors.New("could not allocate capture pixels")
	}
	defer deskDeleteObject.Call(bitmap)
	previous, _, _ := deskSelect.Call(dc, bitmap)
	if previous == 0 || previous == ^uintptr(0) {
		return nil, errors.New("could not select capture bitmap")
	}
	defer deskSelect.Call(dc, previous)
	ok, _, _ := deskBitBlt.Call(dc, 0, 0, uintptr(w), uintptr(h), screen, uintptr(bounds.Min.X), uintptr(bounds.Min.Y), 0x00cc0020)
	if ok == 0 {
		return nil, errors.New("screen capture failed")
	}
	deskFlush.Call()
	src := unsafe.Slice((*byte)(pixels), w*h*4)
	output := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(src); i += 4 {
		output.Pix[i], output.Pix[i+1], output.Pix[i+2], output.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return output, nil
}

type desktopMousePacket struct {
	X, Y              int32
	Data, Flags, Time uint32
	Extra             uintptr
}

type desktopInputPacket struct {
	Kind uint32
	Data desktopMousePacket
}

type desktopKeyPacket struct {
	Key, Scan   uint16
	Flags, Time uint32
	Extra       uintptr
}

func sendDesktopInput(packets []desktopInputPacket) error {
	n, _, _ := deskSend.Call(uintptr(len(packets)), uintptr(unsafe.Pointer(&packets[0])), unsafe.Sizeof(packets[0]))
	if n == uintptr(len(packets)) {
		return nil
	}
	return fmt.Errorf("Windows accepted %d of %d input events; inspect the screen before retrying", n, len(packets))
}

type desktopPointerInfo struct {
	Kind, ID, Frame, Flags                 uint32
	Source, Target                         uintptr
	Pixel, Himetric, RawPixel, RawHimetric winPoint
	Time, History                          uint32
	Input                                  int32
	Keys                                   uint32
	Performance                            uint64
	ButtonChange                           uint32
}

type desktopTouchPacket struct {
	Pointer               desktopPointerInfo
	Flags, Mask           uint32
	Contact, RawContact   winRect
	Orientation, Pressure uint32
}

func desktopClick(point image.Point, mode string) error {
	var original winPoint
	originalOK, _, _ := deskCursor.Call(uintptr(unsafe.Pointer(&original)))
	target := winPoint{int32(point.X), int32(point.Y)}
	if mode == "touch" {
		ok, _, _ := deskInitTouch.Call(1, 3) // no system touch feedback, the overlay supplies it
		if ok == 0 {
			return errors.New("Windows could not initialize touch input")
		}
		packet := desktopTouchPacket{
			Pointer:     desktopPointerInfo{Kind: 2, Pixel: target, Flags: 0x10006},
			Mask:        7,
			Contact:     winRect{target.X - 2, target.Y - 2, target.X + 2, target.Y + 2},
			Orientation: 90,
			Pressure:    512,
		}
		ok, _, touchErr := deskInjectTouch.Call(1, uintptr(unsafe.Pointer(&packet)))
		if ok == 0 {
			return fmt.Errorf("Windows rejected the touch-down event: %w", touchErr)
		}
		time.Sleep(12 * time.Millisecond)
		packet.Pointer.Flags = 0x40000
		ok, _, _ = deskInjectTouch.Call(1, uintptr(unsafe.Pointer(&packet)))
		if ok == 0 {
			packet.Pointer.Flags |= 0x8000
			deskInjectTouch.Call(1, uintptr(unsafe.Pointer(&packet)))
			return errors.New("Windows accepted touch-down but rejected release; inspect before retrying")
		}
		// Windows promotes touch to mouse input for some desktop controls.
		if originalOK != 0 {
			return restoreDesktopPointer(original, target, 120*time.Millisecond)
		}
		return nil
	}
	x, _, _ := deskMetrics.Call(76)
	y, _, _ := deskMetrics.Call(77)
	w, _, _ := deskMetrics.Call(78)
	h, _, _ := deskMetrics.Call(79)
	if w < 2 || h < 2 {
		return errors.New("could not determine Windows pointer coordinates")
	}
	dx := int32(int64(point.X-int(int32(x)))*65536/int64(w) + 32768/int64(w))
	dy := int32(int64(point.Y-int(int32(y)))*65536/int64(h) + 32768/int64(h))
	packets := []desktopInputPacket{
		{Data: desktopMousePacket{X: dx, Y: dy, Flags: 0xC001}},
		{Data: desktopMousePacket{Flags: 2}},
		{Data: desktopMousePacket{Flags: 4}},
	}
	if err := sendDesktopInput(packets); err != nil {
		_ = sendDesktopInput(packets[2:])
		if mode == "mouse" && originalOK != 0 {
			_ = restoreDesktopPointer(original, target, 25*time.Millisecond)
		}
		return err
	}
	if mode == "mouse" && originalOK != 0 {
		return restoreDesktopPointer(original, target, 25*time.Millisecond)
	}
	return nil
}

func restoreDesktopPointer(original, target winPoint, delay time.Duration) error {
	if original == target {
		return nil
	}
	time.Sleep(delay)
	var current winPoint
	ok, _, _ := deskCursor.Call(uintptr(unsafe.Pointer(&current)))
	// A different position can mean the person has taken over the mouse.
	if ok != 0 && current == target {
		restored, _, _ := deskSetCursor.Call(uintptr(original.X), uintptr(original.Y))
		if restored == 0 {
			return errors.New("input was sent but Windows could not restore the mouse position; inspect before retrying")
		}
	}
	return nil
}

func desktopKeys(text string, keys []string) error {
	if (text == "") == (len(keys) == 0) {
		return errors.New("supply exactly one of text or keys")
	}
	var packets []desktopInputPacket
	appendKey := func(vk, scan uint16, flags uint32) {
		packet := desktopInputPacket{Kind: 1}
		*(*desktopKeyPacket)(unsafe.Pointer(&packet.Data)) = desktopKeyPacket{Key: vk, Scan: scan, Flags: flags}
		packets = append(packets, packet)
	}
	if text != "" {
		units := utf16.Encode([]rune(text))
		if len(units) > 4096 {
			return errors.New("text exceeds 4096 UTF-16 units")
		}
		for _, unit := range units {
			appendKey(0, unit, 4)
			appendKey(0, unit, 6)
		}
	} else {
		if len(keys) > 5 {
			return errors.New("provide at most five keys")
		}
		for i, key := range keys {
			vk, flags, modifier := desktopVirtualKey(key)
			if vk == 0 || (i < len(keys)-1 && !modifier) {
				return fmt.Errorf("invalid shortcut key %q", key)
			}
			appendKey(vk, 0, flags)
		}
		for i := len(keys) - 1; i >= 0; i-- {
			vk, flags, _ := desktopVirtualKey(keys[i])
			appendKey(vk, 0, flags|2)
		}
	}
	err := sendDesktopInput(packets)
	if err != nil {
		releases := make([]desktopInputPacket, 0, len(packets)/2)
		for _, packet := range packets {
			key := (*desktopKeyPacket)(unsafe.Pointer(&packet.Data))
			if key.Flags&2 != 0 {
				releases = append(releases, packet)
			}
		}
		_ = sendDesktopInput(releases)
	}
	return err
}

func desktopVirtualKey(key string) (uint16, uint32, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	if len(key) == 1 && ((key[0] >= 'a' && key[0] <= 'z') || (key[0] >= '0' && key[0] <= '9')) {
		return uint16(strings.ToUpper(key)[0]), 0, false
	}
	switch key {
	case "ctrl", "control":
		return 0x11, 0, true
	case "shift":
		return 0x10, 0, true
	case "alt":
		return 0x12, 0, true
	case "win":
		return 0x5b, 1, true
	case "enter", "return":
		return 0x0d, 0, false
	case "tab":
		return 9, 0, false
	case "escape", "esc":
		return 0x1b, 0, false
	case "space":
		return 0x20, 0, false
	case "backspace":
		return 8, 0, false
	case "left":
		return 0x25, 1, false
	case "up":
		return 0x26, 1, false
	case "right":
		return 0x27, 1, false
	case "down":
		return 0x28, 1, false
	case "delete":
		return 0x2e, 1, false
	case "home":
		return 0x24, 1, false
	case "end":
		return 0x23, 1, false
	case "pageup":
		return 0x21, 1, false
	case "pagedown":
		return 0x22, 1, false
	case "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		if len(key) == 2 {
			return 0x70 + uint16(key[1]-'1'), 0, false
		}
		return 0x79 + uint16(key[2]-'0'), 0, false
	}
	return 0, 0, false
}
