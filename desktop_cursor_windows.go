//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"image"
	"image/color"
	"math"
	"unsafe"

	"golang.org/x/image/vector"
)

const cursorCanvas = 64
const cursorHotspot = 25

var overlayComposite = desktopUser.NewProc("UpdateLayeredWindow")

type assistantCursor struct {
	window, dc, bitmap, previous uintptr
	pixels                       []byte
}

func newAssistantCursor(window uintptr) (*assistantCursor, error) {
	dc, _, _ := deskCreateDC.Call(0)
	if dc == 0 {
		return nil, errors.New("could not allocate assistant cursor surface")
	}
	info := desktopBitmapInfo{Size: 40, Width: cursorCanvas, Height: -cursorCanvas, Planes: 1, Bits: 32}
	var pixels unsafe.Pointer
	bitmap, _, _ := deskDIB.Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bitmap == 0 || pixels == nil {
		deskDeleteDC.Call(dc)
		return nil, errors.New("could not allocate assistant cursor pixels")
	}
	previous, _, _ := deskSelect.Call(dc, bitmap)
	if previous == 0 || previous == ^uintptr(0) {
		deskDeleteObject.Call(bitmap)
		deskDeleteDC.Call(dc)
		return nil, errors.New("could not select assistant cursor bitmap")
	}
	return &assistantCursor{window: window, dc: dc, bitmap: bitmap, previous: previous, pixels: unsafe.Slice((*byte)(pixels), cursorCanvas*cursorCanvas*4)}, nil
}

func (c *assistantCursor) close() {
	deskSelect.Call(c.dc, c.previous)
	deskDeleteObject.Call(c.bitmap)
	deskDeleteDC.Call(c.dc)
}

func (c *assistantCursor) show(point image.Point, progress float64) error {
	dst := winPoint{int32(point.X - cursorHotspot), int32(point.Y - cursorHotspot)}
	size := winPoint{cursorCanvas, cursorCanvas}
	origin := winPoint{}
	blend := [4]byte{0, 0, 255, 1} // AC_SRC_OVER, full opacity, per-pixel alpha
	frame := assistantCursorImage(progress)
	for i := 0; i < len(frame.Pix); i += 4 {
		c.pixels[i], c.pixels[i+1], c.pixels[i+2], c.pixels[i+3] = frame.Pix[i+2], frame.Pix[i+1], frame.Pix[i], frame.Pix[i+3]
	}
	ok, _, _ := overlayComposite.Call(c.window, 0, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&size)), c.dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend[0])), 2)
	if ok == 0 {
		return errors.New("could not draw assistant cursor")
	}
	overlayShow.Call(c.window, 4) // SW_SHOWNOACTIVATE
	return nil
}

func assistantCursorImage(progress float64) *image.RGBA {
	frame := image.NewRGBA(image.Rect(0, 0, cursorCanvas, cursorCanvas))
	if progress < 1 {
		ease := 1 - (1-progress)*(1-progress)
		radius := 6 + 15*ease
		width := 2.4 - 1.2*ease
		strength := (1 - progress) * (1 - progress) * 190
		for y := range cursorCanvas {
			for x := range cursorCanvas {
				distance := math.Hypot(float64(x)+0.5-cursorHotspot, float64(y)+0.5-cursorHotspot)
				coverage := max(0, min(1, width/2+0.5-math.Abs(distance-radius)))
				if coverage > 0 {
					frame.Set(x, y, color.NRGBA{R: 94, G: 174, B: 255, A: uint8(strength * coverage)})
				}
			}
		}
	}
	drawAssistantArrow(frame, 1.23, -0.2, 2.4, color.NRGBA{R: 12, G: 29, B: 64, A: 55})
	drawAssistantArrow(frame, 1.17, 0.1, 1.4, color.NRGBA{R: 12, G: 29, B: 64, A: 95})
	drawAssistantArrow(frame, 1.08, -0.5, -0.5, color.NRGBA{R: 249, G: 252, B: 255, A: 255})
	drawAssistantArrow(frame, 0.88, 0.8, 0.8, color.NRGBA{R: 37, G: 112, B: 240, A: 255})
	return frame
}

func drawAssistantArrow(frame *image.RGBA, scale, dx, dy float32, fill color.NRGBA) {
	path := vector.NewRasterizer(cursorCanvas, cursorCanvas)
	x := func(v float32) float32 { return cursorHotspot + dx + scale*v }
	y := func(v float32) float32 { return cursorHotspot + dy + scale*v }
	path.MoveTo(x(1), y(0))
	path.QuadTo(x(0), y(-0.7), x(0), y(1))
	path.LineTo(x(0.3), y(18))
	path.QuadTo(x(0.3), y(20), x(2.1), y(19))
	path.LineTo(x(6.6), y(15.3))
	path.LineTo(x(10.4), y(22.8))
	path.QuadTo(x(11), y(24), x(12.3), y(23.4))
	path.LineTo(x(14.5), y(22.2))
	path.QuadTo(x(15.8), y(21.5), x(15.1), y(20.2))
	path.LineTo(x(11.4), y(13))
	path.LineTo(x(17.6), y(12.3))
	path.QuadTo(x(19.2), y(12.1), x(18), y(10.9))
	path.ClosePath()
	path.Draw(frame, frame.Bounds(), image.NewUniform(fill), image.Point{})
}
