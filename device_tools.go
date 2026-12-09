package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type deviceTarget struct {
	Device string `json:"device" jsonschema:"Device label or ID returned by list_devices"`
}

type deviceCommand struct {
	commandInput
	Device string `json:"device,omitempty" jsonschema:"Device label or ID from list_devices; defaults to the main computer when exposed"`
}

func registerDeviceTools(server *mcp.Server, powershellTool *mcp.Tool, shell *powerShell, a *agent) {
	outputSchema, err := jsonschema.For[commandOutput](nil)
	if err != nil {
		panic(err)
	}
	powershellTool.OutputSchema = outputSchema
	mcp.AddTool(server, &mcp.Tool{Name: "list_devices", Description: "List the exposed main computer and connected Quick Assist computers.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, struct {
			Devices []deviceInfo `json:"devices"`
		}, error) {
			return nil, struct {
				Devices []deviceInfo `json:"devices"`
			}{a.listDevices()}, nil
		})
	mcp.AddTool(server, powershellTool, func(ctx context.Context, req *mcp.CallToolRequest, input deviceCommand) (*mcp.CallToolResult, any, error) {
		client, access, _, err := a.resolveDevice(input.Device, true)
		if err != nil {
			return nil, nil, err
		}
		ctx, cancel := deviceCallContext(ctx, access)
		defer cancel()
		if client == nil {
			worker, err := a.activeAdmin(ctx)
			if err != nil {
				return nil, nil, err
			}
			if worker != nil {
				result, err := callAdminTool(ctx, worker, "powershell", input.commandInput)
				return result, nil, err
			}
			result, out, err := shell.call(ctx, req, input.commandInput)
			return result, out, err
		}
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "powershell", Arguments: input.commandInput})
		return result, nil, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "device_list_tools", Description: "List the MCP tools, including desktop tools when enabled, on a Quick Assist computer.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, input deviceTarget) (*mcp.CallToolResult, *mcp.ListToolsResult, error) {
			client, access, desktopEnabled, err := a.resolveDevice(input.Device, false)
			if err != nil {
				return nil, nil, err
			}
			ctx, cancel := deviceCallContext(ctx, access)
			defer cancel()
			tools := &mcp.ListToolsResult{Tools: []*mcp.Tool{}}
			for tool, err := range client.Tools(ctx, nil) {
				if err != nil {
					return nil, nil, err
				}
				if !desktopEnabled && tool.Name != "powershell" {
					continue
				}
				tools.Tools = append(tools.Tools, tool)
			}
			return nil, tools, nil
		})
	type deviceToolCall struct {
		Device    string         `json:"device" jsonschema:"Quick Assist device label or ID"`
		Name      string         `json:"name" jsonschema:"Tool name from device_list_tools"`
		Arguments map[string]any `json:"arguments,omitempty" jsonschema:"Arguments matching the remote tool schema"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "device_call_tool", Description: "Call a tool on a Quick Assist computer. For desktop use, start a session on that device, capture before every action, and visually verify the result."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input deviceToolCall) (*mcp.CallToolResult, any, error) {
			client, access, desktopEnabled, err := a.resolveDevice(input.Device, false)
			if err != nil {
				return nil, nil, err
			}
			if !desktopEnabled && input.Name != "powershell" {
				return nil, nil, errors.New("Quick Assist desktop control is disabled in Computer Access settings")
			}
			ctx, cancel := deviceCallContext(ctx, access)
			defer cancel()
			result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: input.Name, Arguments: input.Arguments})
			return result, nil, err
		})
}

func (a *agent) resolveDevice(selector string, allowLocal bool) (*mcp.ClientSession, context.Context, bool, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	selector = strings.TrimSpace(selector)
	if selector == "" || strings.EqualFold(selector, "local") || strings.EqualFold(selector, a.config.Name) {
		if allowLocal && a.localAccess != nil {
			return nil, a.localAccess, false, nil
		}
		return nil, nil, false, errors.New("choose a Quick Assist computer from list_devices and pass its label or ID as device")
	}
	for id, device := range a.assist.devices {
		if (strings.EqualFold(selector, id) || strings.EqualFold(selector, device.info.Label)) && device.client != nil && device.ctx.Err() == nil {
			return device.client, device.ctx, device.desktopEnabled, nil
		}
	}
	return nil, nil, false, fmt.Errorf("device %q is unavailable. Call list_devices to refresh the list", selector)
}

func deviceCallContext(ctx, access context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := toolRequestContext(ctx)
	stop := context.AfterFunc(access, cancel)
	if access.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}
