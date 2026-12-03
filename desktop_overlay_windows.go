//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"image"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	overlayRegister  = desktopUser.NewProc("RegisterClassExW")
	overlayCreate    = desktopUser.NewProc("CreateWindowExW")
	overlayDefault   = desktopUser.NewProc("DefWindowProcW")
	overlayDestroy   = desktopUser.NewProc("DestroyWindow")
	overlayPosition  = desktopUser.NewProc("SetWindowPos")
	overlayLayer     = desktopUser.NewProc("SetLayeredWindowAttributes")
	overlayShow      = desktopUser.NewProc("ShowWindow")
	overlayPeek      = desktopUser.NewProc("PeekMessageW")
	overlayDispatch  = desktopUser.NewProc("DispatchMessageW")
	overlayAffinity  = desktopUser.NewProc("SetWindowDisplayAffinity")
	overlayBrush     = desktopGDI.NewProc("CreateSolidBrush")
	overlayClass     = windows.StringToUTF16Ptr("ComputerAccessDesktopIndicator")
	overlayClassOnce sync.Once
	overlayClassErr  error
)

type desktopOverlay struct {
	commands chan overlayUpdate
	done     chan struct{}
}

type overlayUpdate struct {
	bounds image.Rectangle
	point  *image.Point
	ripple bool
	reply  chan error
}

type overlayWindowClass struct {
	size, style                                          uint32
	proc                                                 uintptr
	classExtra, windowExtra                              int32
	instance, icon, cursor, brush, menu, name, smallIcon uintptr
}

func registerOverlayClass() error {
	overlayClassOnce.Do(func() {
		brush, _, _ := overlayBrush.Call(0xF47B28)
		if brush == 0 {
			overlayClassErr = errors.New("could not create desktop indicator brush")
			return
		}
		instance, _, _ := iconModuleHandle.Call(0)
		class := overlayWindowClass{proc: overlayDefault.Addr(), instance: instance, brush: brush, name: uintptr(unsafe.Pointer(overlayClass))}
		class.size = uint32(unsafe.Sizeof(class))
		atom, _, _ := overlayRegister.Call(uintptr(unsafe.Pointer(&class)))
		if atom == 0 {
			deskDeleteObject.Call(brush)
			overlayClassErr = errors.New("could not register desktop indicator")
		}
	})
	return overlayClassErr
}

func openDesktopOverlay(bounds image.Rectangle) (*desktopOverlay, error) {
	overlay := &desktopOverlay{commands: make(chan overlayUpdate), done: make(chan struct{})}
	ready := make(chan error, 1)
	go overlay.run(bounds, ready)
	if err := <-ready; err != nil {
		<-overlay.done
		return nil, err
	}
	return overlay, nil
}

func (o *desktopOverlay) run(bounds image.Rectangle, ready chan<- error) {
	defer close(o.done)
	defer desktopThread()()
	mutexName := windows.StringToUTF16Ptr(`Local\GuentherTech.ComputerAccessDesktopSession`)
	mutex, err := windows.CreateMutex(nil, false, mutexName)
	if mutex == 0 {
		ready <- err
		return
	}
	defer windows.CloseHandle(mutex)
	status, err := windows.WaitForSingleObject(mutex, 0)
	if err != nil {
		ready <- err
		return
	}
	if status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED {
		ready <- errors.New("a desktop session is already active")
		return
	}
	defer windows.ReleaseMutex(mutex)
	if err := registerOverlayClass(); err != nil {
		ready <- err
		return
	}
	var windows [5]uintptr
	instance, _, _ := iconModuleHandle.Call(0)
	for i := range windows {
		hwnd, _, _ := overlayCreate.Call(0x080800A8, uintptr(unsafe.Pointer(overlayClass)), 0, 0x80000000, 0, 0, 1, 1, 0, 0, instance, 0)
		if hwnd == 0 {
			ready <- errors.New("could not open desktop indicator")
			return
		}
		windows[i] = hwnd
		defer overlayDestroy.Call(hwnd)
		if i < 4 {
			ok, _, _ := overlayLayer.Call(hwnd, 0, 235, 2)
			if ok == 0 {
				ready <- errors.New("could not draw desktop border")
				return
			}
		}
		overlayAffinity.Call(hwnd, 0x11) // leave the indicator out of supported capture APIs
	}
	cursor, err := newAssistantCursor(windows[4])
	if err != nil {
		ready <- err
		return
	}
	defer cursor.close()
	err = positionDesktopBorder(windows[:4], bounds)
	ready <- err
	if err != nil {
		return
	}
	tick := time.NewTicker(16 * time.Millisecond)
	defer tick.Stop()
	const rippleDuration = 340 * time.Millisecond
	var rippleStart time.Time
	var point image.Point
	for {
		select {
		case update, ok := <-o.commands:
			if !ok {
				return
			}
			var err error
			if update.bounds != bounds {
				err = positionDesktopBorder(windows[:4], update.bounds)
				if err == nil {
					bounds = update.bounds
					rippleStart = time.Time{}
					overlayShow.Call(cursor.window, 0)
				}
			}
			if update.point != nil && err == nil {
				point = *update.point
				rippleStart = time.Time{}
				if update.ripple {
					rippleStart = time.Now()
					err = cursor.show(point, 0)
				} else {
					err = cursor.show(point, 1)
				}
			}
			update.reply <- err
		case now := <-tick.C:
			if !rippleStart.IsZero() {
				progress := max(0, min(1, float64(now.Sub(rippleStart))/float64(rippleDuration)))
				if err := cursor.show(point, progress); err != nil || progress == 1 {
					rippleStart = time.Time{}
				}
			}
		}
		var message struct {
			window         uintptr
			id             uint32
			wparam, lparam uintptr
			time           uint32
			point          winPoint
			private        uint32
		}
		for {
			ok, _, _ := overlayPeek.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0, 1)
			if ok == 0 {
				break
			}
			overlayDispatch.Call(uintptr(unsafe.Pointer(&message)))
		}
	}
}

func positionDesktopBorder(windows []uintptr, b image.Rectangle) error {
	const thickness = 4
	edges := [...]image.Rectangle{
		image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+thickness),
		image.Rect(b.Min.X, b.Max.Y-thickness, b.Max.X, b.Max.Y),
		image.Rect(b.Min.X, b.Min.Y+thickness, b.Min.X+thickness, b.Max.Y-thickness),
		image.Rect(b.Max.X-thickness, b.Min.Y+thickness, b.Max.X, b.Max.Y-thickness),
	}
	for i, edge := range edges {
		if !placeDesktopIndicator(windows[i], edge) {
			return errors.New("could not position desktop border")
		}
	}
	return nil
}

func placeDesktopIndicator(window uintptr, box image.Rectangle) bool {
	ok, _, _ := overlayPosition.Call(window, ^uintptr(0), uintptr(box.Min.X), uintptr(box.Min.Y), uintptr(box.Dx()), uintptr(box.Dy()), 0x0050)
	return ok != 0
}

func (o *desktopOverlay) move(bounds image.Rectangle, point *image.Point, ripple bool) error {
	reply := make(chan error, 1)
	o.commands <- overlayUpdate{bounds: bounds, point: point, ripple: ripple, reply: reply}
	return <-reply
}

func (o *desktopOverlay) close() {
	close(o.commands)
	<-o.done
}
