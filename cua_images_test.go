package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCuaImageEncodingAndShape(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for y := 0; y < 360; y++ {
		for x := 0; x < 640; x++ {
			pixels.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8(x * y), A: 255})
		}
	}
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, pixels); err != nil {
		t.Fatal(err)
	}
	source := &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{MIMEType: "image/png", Data: pngBytes.Bytes()}, &mcp.TextContent{Text: "driver metadata"}}, StructuredContent: map[string]any{"screenshot_width": 640, "screenshot_height": 360, "screenshot_mime_type": "image/png", "elements": []any{"token"}}}
	result, err := prepareCuaImageResult("get_desktop_state", json.RawMessage(`{}`), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 || result.StructuredContent != nil {
		t.Fatal("desktop compatibility result is not image-only")
	}
	jpegImage, ok := result.Content[0].(*mcp.ImageContent)
	if !ok || jpegImage.MIMEType != "image/jpeg" {
		t.Fatal("desktop did not produce JPEG")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(jpegImage.Data))
	if err != nil || format != "jpeg" || config.Width != 640 || config.Height != 360 {
		t.Fatalf("encoding changed screenshot coordinates: %v, %v", config, err)
	}
	if source.Content[0].(*mcp.ImageContent).MIMEType != "image/png" || source.StructuredContent.(map[string]any)["screenshot_mime_type"] != "image/png" {
		t.Fatal("upstream result mutated")
	}
	window, err := prepareCuaImageResult("get_window_state", json.RawMessage(`{"include_accessibility":true}`), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(window.Content) != 2 || window.StructuredContent.(map[string]any)["elements"] == nil || window.StructuredContent.(map[string]any)["screenshot_mime_type"] != "image/jpeg" {
		t.Fatal("window tree or image metadata lost")
	}
	lossless, err := prepareCuaImageResult("get_desktop_state", json.RawMessage(`{"image_format":"png","image_only":false}`), source)
	if err != nil {
		t.Fatal(err)
	}
	if len(lossless.Content) != 2 || !bytes.Equal(lossless.Content[0].(*mcp.ImageContent).Data, pngBytes.Bytes()) || lossless.StructuredContent == nil {
		t.Fatal("PNG passthrough changed bytes or omitted metadata")
	}
}

func TestCuaImageAdapterArguments(t *testing.T) {
	args, err := prepareCuaArguments("get_desktop_state", json.RawMessage(`{"image_format":"png","image_only":false,"session":"test"}`))
	if err != nil {
		t.Fatal(err)
	}
	var forwarded map[string]any
	if err := json.Unmarshal(args, &forwarded); err != nil {
		t.Fatal(err)
	}
	if len(forwarded) != 1 || forwarded["session"] != "test" {
		t.Fatalf("adapter options leaked to driver: %s", args)
	}
	if _, err := prepareCuaArguments("get_desktop_state", json.RawMessage(`{"image_format":"gif"}`)); err == nil {
		t.Fatal("unsupported image format accepted")
	}
	fileResult := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "exported file"}}, StructuredContent: map[string]any{"screenshot_file_path": "test.png"}}
	if got, err := prepareCuaImageResult("get_desktop_state", nil, fileResult); err != nil || got != fileResult {
		t.Fatal("file export result was stripped")
	}
}
