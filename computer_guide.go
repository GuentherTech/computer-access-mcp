package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const computerGuideURI = "computer-access://guides/computer-use"

//go:embed docs/guides/computer-use.md
var computerGuideText string

//go:embed docs/guides/HERMES-LICENSE.txt
var computerGuideLicense string

//go:embed docs/guides/NOTICE.md
var computerGuideNotice string

type guideScopeKey struct{}
type computerGuide struct{ key string }

func newComputerGuide() *computerGuide { return &computerGuide{key: rand.Text()} }
func (g *computerGuide) receipt(ctx context.Context) string {
	scope, _ := ctx.Value(guideScopeKey{}).(string)
	mac := hmac.New(sha256.New, []byte(g.key))
	mac.Write([]byte(scope))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (g *computerGuide) text(ctx context.Context) string {
	return computerGuideText + "\n\nguide_receipt: " + g.receipt(ctx) + "\nCopy this receipt into every cua_ call.\n"
}
func (g *computerGuide) register(server *mcp.Server) {
	const licenseURI = "computer-access://licenses/computer-use-guide"
	server.AddResource(&mcp.Resource{URI: licenseURI, Name: "Computer-use guide attribution and license", MIMEType: "text/plain"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: licenseURI, MIMEType: "text/plain", Text: computerGuideNotice + "\n" + computerGuideLicense}}}, nil
	})
	server.AddResource(&mcp.Resource{URI: computerGuideURI, Name: "Required computer-use guide", MIMEType: "text/markdown", Description: "Read before any cua_ call; includes the required guide_receipt."}, func(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: computerGuideURI, MIMEType: "text/markdown", Text: g.text(ctx)}}}, nil
	})
	server.AddTool(&mcp.Tool{Name: "computer_read_guide", Description: "REQUIRED FIRST STEP before any cua_ tool. Reads the complete computer-use resource and returns guide_receipt. Use this when your client cannot read MCP resources. Follow the guide and copy its receipt into every cua_ call.", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: g.text(ctx)}}}, nil
	})
}
func (g *computerGuide) describe(tool *mcp.Tool) {
	data, _ := json.Marshal(tool.InputSchema)
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		panic(err)
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		props = map[string]any{}
		schema["properties"] = props
	}
	props["guide_receipt"] = map[string]any{"type": "string", "description": "Required receipt from computer_read_guide or resource " + computerGuideURI + ". Read the entire guide first; do not invent this value."}
	required, _ := schema["required"].([]any)
	schema["required"] = append(required, "guide_receipt")
	tool.InputSchema = schema
	tool.Description = "FIRST read " + computerGuideURI + " or call computer_read_guide, then supply guide_receipt. " + tool.Description
}
func (g *computerGuide) authorize(ctx context.Context, params *mcp.CallToolParamsRaw) (*mcp.CallToolParamsRaw, error) {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(params.Arguments, &args); err != nil {
		return nil, fmt.Errorf("read computer_read_guide before computer use")
	}
	var receipt string
	_ = json.Unmarshal(args["guide_receipt"], &receipt)
	if !hmac.Equal([]byte(receipt), []byte(g.receipt(ctx))) {
		return nil, fmt.Errorf("guide required: read %s or call computer_read_guide, then copy guide_receipt into this call; no desktop action was sent", computerGuideURI)
	}
	delete(args, "guide_receipt")
	copy := *params
	copy.Arguments, _ = json.Marshal(args)
	return &copy, nil
}
