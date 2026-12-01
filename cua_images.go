package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"maps"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func cuaImageTool(name string) bool {
	return name == "get_desktop_state" || name == "get_window_state" || name == "zoom" || name == "verify_state"
}

func cuaImageOptions(name string, raw json.RawMessage) (format string, only bool, err error) {
	format, only = "jpeg", name == "get_desktop_state"
	if name == "get_window_state" {
		accessibility, err := cuaAccessibilityRequested(raw)
		if err != nil {
			return "", false, err
		}
		only = !accessibility
	}
	var args map[string]json.RawMessage
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &args); err != nil {
			return "", false, err
		}
	}
	if value, ok := args["image_format"]; ok {
		if err = json.Unmarshal(value, &format); err != nil || (format != "jpeg" && format != "png") {
			return "", false, fmt.Errorf("image_format must be jpeg or png")
		}
	}
	if value, ok := args["image_only"]; ok {
		if name != "get_desktop_state" {
			return "", false, fmt.Errorf("image_only is supported only for desktop screenshots")
		}
		if err = json.Unmarshal(value, &only); err != nil {
			return "", false, fmt.Errorf("image_only must be a boolean")
		}
	}
	return format, only, nil
}

func cuaAccessibilityRequested(raw json.RawMessage) (bool, error) {
	var args map[string]json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return false, err
		}
	}
	if value, ok := args["include_accessibility"]; ok {
		if string(value) != "true" && string(value) != "false" {
			return false, fmt.Errorf("include_accessibility must be a boolean")
		}
		return string(value) == "true", nil
	}
	for _, key := range []string{"query", "max_elements", "max_depth"} {
		if _, ok := args[key]; ok {
			return true, nil
		}
	}
	if string(args["include_screenshot"]) == "false" {
		return true, nil
	}
	return false, nil
}

// Change encoding, never dimensions: existing screenshot coordinates and Cua
// capture targets must continue to refer to the same pixel space.
func prepareCuaImageResult(name string, raw json.RawMessage, result *mcp.CallToolResult) (*mcp.CallToolResult, error) {
	if !cuaImageTool(name) || result == nil || result.IsError {
		return result, nil
	}
	format, only, err := cuaImageOptions(name, raw)
	if err != nil {
		return nil, err
	}
	copy := *result
	copy.Content = make([]mcp.Content, 0, len(result.Content))
	images := 0
	mime := "image/" + format
	for _, content := range result.Content {
		img, ok := content.(*mcp.ImageContent)
		if !ok {
			if !only {
				copy.Content = append(copy.Content, content)
			}
			continue
		}
		images++
		encoded := *img
		if img.MIMEType != mime {
			config, _, decodeErr := image.DecodeConfig(bytes.NewReader(img.Data))
			if decodeErr != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 32_000_000 {
				return nil, fmt.Errorf("cannot encode screenshot: invalid image or dimensions")
			}
			pixels, _, decodeErr := image.Decode(bytes.NewReader(img.Data))
			if decodeErr != nil {
				return nil, fmt.Errorf("decode screenshot: %w", decodeErr)
			}
			var buffer bytes.Buffer
			if format == "jpeg" {
				err = jpeg.Encode(&buffer, pixels, &jpeg.Options{Quality: 80})
			} else {
				err = png.Encode(&buffer, pixels)
			}
			if err != nil {
				return nil, fmt.Errorf("encode screenshot: %w", err)
			}
			encoded.MIMEType, encoded.Data = mime, buffer.Bytes()
		}
		copy.Content = append(copy.Content, &encoded)
	}
	// File exports have no image; retain their path/result rather than returning
	// an empty success that the model could mistake for a delivered screenshot.
	if images == 0 {
		return result, nil
	}
	if only {
		copy.StructuredContent = nil
	} else if metadata, ok := result.StructuredContent.(map[string]any); ok {
		copyMeta := maps.Clone(metadata)
		if _, exists := copyMeta["screenshot_mime_type"]; exists {
			copyMeta["screenshot_mime_type"] = mime
		}
		copy.StructuredContent = copyMeta
	}
	return &copy, nil
}
