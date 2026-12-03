//go:build !windows || (!amd64 && !arm64)

package main

import (
	"context"
	"errors"
	"image"
)

const desktopSupported = false

var errDesktopUnsupported = errors.New("desktop control requires 64-bit Windows")

type desktopOverlay struct{}

func desktopThread() func()                       { return func() {} }
func desktopForeground() uintptr                  { return 0 }
func desktopInteractive() error                   { return errDesktopUnsupported }
func desktopFocus(context.Context, uintptr) error { return errDesktopUnsupported }
func desktopWindows() ([]desktopWindow, error)    { return nil, errDesktopUnsupported }
func desktopDisplay(uintptr) (image.Rectangle, error) {
	return image.Rectangle{}, errDesktopUnsupported
}
func desktopTarget(uintptr) (image.Rectangle, uintptr, error) {
	return image.Rectangle{}, 0, errDesktopUnsupported
}
func desktopPointBelongs(image.Point, uintptr) bool                    { return false }
func desktopInputTick() (uint32, error)                                { return 0, errDesktopUnsupported }
func desktopScreenshot(image.Rectangle) (*image.RGBA, error)           { return nil, errDesktopUnsupported }
func desktopClick(image.Point, string) error                           { return errDesktopUnsupported }
func desktopKeys(string, []string) error                               { return errDesktopUnsupported }
func openDesktopOverlay(image.Rectangle) (*desktopOverlay, error)      { return nil, errDesktopUnsupported }
func (*desktopOverlay) move(image.Rectangle, *image.Point, bool) error { return errDesktopUnsupported }
func (*desktopOverlay) close()                                         {}
