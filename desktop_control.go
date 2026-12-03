package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type desktopScopeKey struct{}
type desktopLifetimeKey struct{}
type desktopConnectionKey struct{}

type desktopControl struct {
	mu      sync.Mutex
	closed  bool
	session *desktopSession
}

type desktopSession struct {
	id, owner, mode string
	overlay         *desktopOverlay
	timer           *time.Timer
	stop            []func() bool
	generation      uint64
	capture         desktopCapture
}

type desktopCapture struct {
	id                   string
	bounds, windowBounds image.Rectangle
	window, pid          uintptr
	inputTick            uint32
}

type desktopWindow struct {
	ID         uint64 `json:"window_id"`
	Title      string `json:"title"`
	Foreground bool   `json:"foreground"`
	Minimized  bool   `json:"minimized"`
}

type desktopSessionInput struct {
	Session string `json:"session" jsonschema:"Session ID returned by desktop_start_session"`
}

type desktopCaptureInput struct {
	desktopSessionInput
	Window uint64 `json:"window_id" jsonschema:"Window ID from desktop_list_windows. The window must be foreground."`
}

type desktopFocusInput struct {
	desktopSessionInput
	Window uint64 `json:"window_id" jsonschema:"Window ID from desktop_list_windows"`
}

type desktopActionInput struct {
	desktopSessionInput
	Capture string `json:"capture_id" jsonschema:"ID of the latest screenshot in this session"`
}

func desktopID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func (d *desktopControl) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.end()
}

func (d *desktopControl) end() {
	if s := d.session; s != nil {
		d.session = nil
		s.timer.Stop()
		for _, stop := range s.stop {
			stop()
		}
		s.overlay.close()
	}
}

func (d *desktopControl) renew(s *desktopSession) {
	if s.timer != nil {
		s.timer.Stop()
	}
	s.generation++
	generation := s.generation
	s.timer = time.AfterFunc(90*time.Second, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.session == s && s.generation == generation {
			d.end()
		}
	})
}

func (d *desktopControl) current(ctx context.Context, id string) (*desktopSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if lifetime, ok := ctx.Value(desktopLifetimeKey{}).(context.Context); ok && lifetime.Err() != nil {
		return nil, errors.New("desktop access ended")
	}
	owner, _ := ctx.Value(desktopScopeKey{}).(string)
	if s := d.session; s != nil && s.id == id && s.owner == owner {
		return s, nil
	}
	return nil, errors.New("desktop session is unavailable or expired")
}

func (d *desktopControl) start(ctx context.Context, mode string) (string, error) {
	defer desktopThread()()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return "", errors.New("desktop access is disabled")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var lifetimes []context.Context
	for _, key := range []any{desktopLifetimeKey{}, desktopConnectionKey{}} {
		if lifetime, ok := ctx.Value(key).(context.Context); ok {
			if err := lifetime.Err(); err != nil {
				return "", err
			}
			lifetimes = append(lifetimes, lifetime)
		}
	}
	if d.session != nil {
		return "", errors.New("a desktop session is already active")
	}
	if mode == "" {
		mode = "mouse"
	}
	if mode != "mouse" && mode != "touch" && mode != "shared_mouse" {
		return "", errors.New("pointer_mode must be mouse, touch, or shared_mouse")
	}
	if err := desktopInteractive(); err != nil {
		return "", err
	}
	bounds, err := desktopDisplay(desktopForeground())
	if err != nil {
		return "", err
	}
	overlay, err := openDesktopOverlay(bounds)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		overlay.close()
		return "", err
	}
	owner, _ := ctx.Value(desktopScopeKey{}).(string)
	s := &desktopSession{id: desktopID(), owner: owner, mode: mode, overlay: overlay}
	d.session = s
	d.renew(s)
	for _, lifetime := range lifetimes {
		s.stop = append(s.stop, context.AfterFunc(lifetime, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.session == s {
				d.end()
			}
		}))
	}
	return s.id, nil
}

func (d *desktopControl) focus(ctx context.Context, in desktopFocusInput) error {
	defer desktopThread()()
	d.mu.Lock()
	defer d.mu.Unlock()
	s, err := d.current(ctx, in.Session)
	if err != nil {
		return err
	}
	s.capture = desktopCapture{}
	window := uintptr(in.Window)
	if err := desktopFocus(ctx, window); err != nil {
		return err
	}
	bounds, err := desktopDisplay(window)
	if err != nil {
		return err
	}
	if err := s.overlay.move(bounds, nil, false); err != nil {
		return err
	}
	d.renew(s)
	return nil
}

func (d *desktopControl) capture(ctx context.Context, in desktopCaptureInput) (*mcp.CallToolResult, any, error) {
	defer desktopThread()()
	d.mu.Lock()
	defer d.mu.Unlock()
	s, err := d.current(ctx, in.Session)
	if err != nil {
		return nil, nil, err
	}
	s.capture = desktopCapture{}
	window := uintptr(in.Window)
	bounds, err := desktopDisplay(window)
	if err != nil {
		return nil, nil, err
	}
	windowBounds, pid, err := desktopTarget(window)
	if err != nil {
		return nil, nil, err
	}
	if err := s.overlay.move(bounds, nil, false); err != nil {
		return nil, nil, err
	}
	tick, err := desktopInputTick()
	if err != nil {
		return nil, nil, err
	}
	pixels, err := desktopScreenshot(bounds)
	if err != nil {
		return nil, nil, err
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, pixels, &jpeg.Options{Quality: 90}); err != nil {
		return nil, nil, err
	}
	c := desktopCapture{id: desktopID(), bounds: bounds, windowBounds: windowBounds, window: window, pid: pid, inputTick: tick}
	s.capture = c
	d.renew(s)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{MIMEType: "image/jpeg", Data: encoded.Bytes()}}}, map[string]any{
		"capture_id": c.id, "width": bounds.Dx(), "height": bounds.Dy(), "window_id": in.Window,
	}, nil
}

func (d *desktopControl) act(ctx context.Context, in desktopActionInput, point *image.Point, text string, keys []string) error {
	defer desktopThread()()
	d.mu.Lock()
	defer d.mu.Unlock()
	s, err := d.current(ctx, in.Session)
	if err != nil {
		return err
	}
	c := s.capture
	if in.Capture == "" || c.id != in.Capture {
		return errors.New("capture is stale; take a new screenshot before acting")
	}
	s.capture = desktopCapture{}
	if point != nil && !point.In(image.Rect(0, 0, c.bounds.Dx(), c.bounds.Dy())) {
		return errors.New("click is outside the screenshot")
	}
	var target *image.Point
	if point != nil {
		absolute := point.Add(c.bounds.Min)
		target = &absolute
		if !absolute.In(c.windowBounds) {
			return errors.New("click is outside the target window")
		}
	}
	validate := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		bounds, pid, err := desktopTarget(c.window)
		if err != nil {
			return err
		}
		display, err := desktopDisplay(c.window)
		if err != nil {
			return err
		}
		if bounds != c.windowBounds || pid != c.pid || display != c.bounds {
			return errors.New("target moved or changed; take a new screenshot")
		}
		tick, err := desktopInputTick()
		if err != nil {
			return err
		}
		if tick != c.inputTick {
			return errors.New("desktop input changed since capture; paused, take a new screenshot")
		}
		if target != nil && !desktopPointBelongs(*target, c.window) {
			return errors.New("click target is covered or moved; take a new screenshot")
		}
		return nil
	}
	if err := validate(); err != nil {
		return err
	}
	if target != nil {
		if err := s.overlay.move(c.bounds, target, false); err != nil {
			return err
		}
		timer := time.NewTimer(115 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
		if err := validate(); err != nil {
			return err
		}
		err = desktopClick(*target, s.mode)
		if err == nil {
			_ = s.overlay.move(c.bounds, target, true)
		}
	} else {
		err = desktopKeys(text, keys)
	}
	if err == nil {
		d.renew(s)
	}
	return err
}

func (d *desktopControl) register(server *mcp.Server) {
	type startInput struct {
		Mode string `json:"pointer_mode,omitempty" jsonschema:"mouse (default, clicks and restores the previous pointer position), touch (sends a native tap), or shared_mouse (leaves the pointer at the click; requires user authorization)"`
	}
	type clickInput struct {
		desktopActionInput
		X int `json:"x" jsonschema:"Horizontal pixel in the screenshot, starting at zero"`
		Y int `json:"y" jsonschema:"Vertical pixel in the screenshot, starting at zero"`
	}
	type keysInput struct {
		desktopActionInput
		Text string   `json:"text,omitempty" jsonschema:"Text to type. Supply text or keys."`
		Keys []string `json:"keys,omitempty" jsonschema:"One key or a shortcut such as [ctrl, a]. Modifiers go first."`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_start_session", Description: "Start a desktop session and show the blue border. Default mouse clicks restore the pointer after each click."}, func(ctx context.Context, _ *mcp.CallToolRequest, in startInput) (*mcp.CallToolResult, map[string]string, error) {
		ctx, cancel := toolRequestContext(ctx)
		defer cancel()
		id, err := d.start(ctx, in.Mode)
		return nil, map[string]string{"session": id}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_list_windows", Description: "List titled Windows desktop windows, including minimized windows, and identify the foreground window.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, map[string][]desktopWindow, error) {
		windows, err := desktopWindows()
		return nil, map[string][]desktopWindow{"windows": windows}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_focus", Description: "Restore a minimized window and bring it to the foreground. Use a window ID from desktop_list_windows, then take a fresh desktop_capture before sending input."}, func(ctx context.Context, _ *mcp.CallToolRequest, in desktopFocusInput) (*mcp.CallToolResult, map[string]bool, error) {
		ctx, cancel := toolRequestContext(ctx)
		defer cancel()
		err := d.focus(ctx, in)
		return nil, map[string]bool{"foreground": err == nil}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_capture", Description: "Capture the monitor containing the foreground target. Use its capture_id and image-local pixels for one action, then capture again to verify."}, func(ctx context.Context, _ *mcp.CallToolRequest, in desktopCaptureInput) (*mcp.CallToolResult, any, error) {
		ctx, cancel := toolRequestContext(ctx)
		defer cancel()
		return d.capture(ctx, in)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_click", Description: "Show the assistant pointer and tap or click a screenshot pixel on the verified foreground window. Windows input acceptance requires visual verification."}, func(ctx context.Context, _ *mcp.CallToolRequest, in clickInput) (*mcp.CallToolResult, map[string]bool, error) {
		ctx, cancel := toolRequestContext(ctx)
		defer cancel()
		point := image.Pt(in.X, in.Y)
		err := d.act(ctx, in.desktopActionInput, &point, "", nil)
		return nil, map[string]bool{"input_sent": err == nil}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_keys", Description: "Type text or send a key shortcut to the verified foreground window. Capture again to verify the result."}, func(ctx context.Context, _ *mcp.CallToolRequest, in keysInput) (*mcp.CallToolResult, map[string]bool, error) {
		ctx, cancel := toolRequestContext(ctx)
		defer cancel()
		err := d.act(ctx, in.desktopActionInput, nil, in.Text, in.Keys)
		return nil, map[string]bool{"input_sent": err == nil}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "desktop_end_session", Description: "End this desktop session and remove the border and pointer."}, func(ctx context.Context, _ *mcp.CallToolRequest, in desktopSessionInput) (*mcp.CallToolResult, map[string]bool, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		_, err := d.current(ctx, in.Session)
		if err == nil {
			d.end()
		}
		return nil, map[string]bool{"ended": err == nil}, err
	})
}
