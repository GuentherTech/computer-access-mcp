//go:build windows && assisthelper && !headless

package main

import (
	"context"
	"net/http"
	"os"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/GuentherTech/computer-access-mcp/internal/link"
)

func main() {
	window := new(app.Window)
	window.Option(app.Title("Computer Access Assist"), app.Size(unit.Dp(560), unit.Dp(290)), app.MinSize(unit.Dp(480), unit.Dp(290)))
	u := &desktopUI{theme: material.NewTheme(), buttons: make(map[string]*widget.Clickable)}
	u.theme.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	u.theme.Palette.ContrastBg = guiAccent
	u.theme.Palette.ContrastFg = guiInk
	u.theme.Palette.Fg = guiInk
	u.theme.Palette.Bg = guiBackground
	u.theme.TextSize = 13
	code := widget.Editor{SingleLine: true}
	var desktop widget.Bool
	var cancel context.CancelFunc
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()
	type update struct {
		online bool
		err    error
	}
	updates := make(chan update, 2)
	var status string
	var ops op.Ops
	for {
		switch e := window.Event().(type) {
		case app.Win32ViewEvent:
			setDesktopWindowIcons(e.HWND)
		case app.DestroyEvent:
			return
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			select {
			case state := <-updates:
				if state.online {
					status = "Session active. This computer is accessible through MCP."
				} else {
					cancel()
					cancel = nil
					status = "Session ended."
					if state.err != nil {
						status = state.err.Error()
					}
				}
				if len(updates) > 0 {
					window.Invalidate()
				}
			default:
			}
			if cancel == nil && u.button("join").Clicked(gtx) {
				value := link.NormalizeAssistCode(code.Text())
				if value == "" {
					status = "Enter the 10-character session code."
				} else if _, err := findPowerShell("pwsh"); err != nil {
					status = "Install PowerShell 7 before starting a session."
				} else {
					var driver string
					if desktop.Value {
						driver, err = findCuaDriver("cua-driver")
					}
					if err != nil {
						status = "Install Cua Driver or clear Allow desktop control."
					} else {
						var ctx context.Context
						ctx, cancel = context.WithCancel(context.Background())
						status = "Connecting…"
						code.SetText("")
						go func() {
							defer window.Invalidate()
							home, _ := os.UserHomeDir()
							name, _ := os.Hostname()
							var host *computerMCPHost
							err := runAssistHelper(ctx, pairingRelayURL(), value, name, func(secret string) http.Handler {
								host = newComputerMCPHost(secret, &powerShell{lookup: func() (string, error) { return findPowerShell("pwsh") }, workdir: home, slots: make(chan struct{}, 4)})
								host.configure(computerUseConfig{Enabled: driver != "", Executable: driver})
								return host
							}, func() { updates <- update{online: true}; window.Invalidate() })
							if host != nil {
								host.close()
							}
							updates <- update{err: err}
						}()
					}
				}
			}
			if cancel != nil && u.button("end").Clicked(gtx) {
				cancel()
				status = "Ending session…"
			}
			filledBox(gtx, guiBackground, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = gtx.Constraints.Max
				return layout.UniformInset(20).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					children := []layout.Widget{u.label("Computer Access Assist", 19, true, guiInk)}
					if cancel == nil {
						children = append(children, u.label("Allow assistants connected to the host app to run PowerShell commands as your Windows user.", 13, false, guiMuted),
							u.field("Session code", &code, "Enter the 10-character code"),
							func(gtx layout.Context) layout.Dimensions {
								return material.CheckBox(u.theme, &desktop, "Allow desktop control with Cua Driver").Layout(gtx)
							}, u.btn("join", "Allow access", true))
					} else {
						children = append(children, u.btn("end", "End Session", true))
					}
					if status != "" {
						children = append(children, u.label(status, 13, false, guiInk))
					}
					return column(gtx, children...)
				})
			})
			e.Frame(gtx.Ops)
		}
	}
}
