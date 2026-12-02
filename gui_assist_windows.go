//go:build windows && !headless && !assisthelper

package main

import (
	"context"

	"gioui.org/layout"
)

func (u *desktopUI) updateAssist(gtx layout.Context) {
	if u.assistResult != nil {
		select {
		case err := <-u.assistResult:
			u.assistResult = nil
			u.report(err)
		default:
		}
	}
	if u.assistResult == nil && u.button("assist-start").Clicked(gtx) {
		u.message = ""
		u.errorText = ""
		result := make(chan error, 1)
		u.assistResult = result
		go func() { result <- u.agent.startAssist(context.Background()) }()
	}
	if u.button("assist-cancel").Clicked(gtx) {
		u.agent.cancelAssistInvite()
		u.message = ""
	}
	if u.button("assist-copy").Clicked(gtx) {
		if invite := u.agent.pendingAssist(); invite.code != "" {
			u.copy(gtx, invite.code, "Session code copied")
		}
	}
	for _, device := range u.agent.listDevices() {
		if device.Local {
			continue
		}
		if u.button("assist-end-" + device.ID).Clicked(gtx) {
			u.agent.endAssist(device.ID)
			delete(u.buttons, "assist-label-"+device.ID)
			delete(u.buttons, "assist-end-"+device.ID)
			continue
		}
		if u.button("assist-label-" + device.ID).Clicked(gtx) {
			u.modal, u.modalID, u.errorText = "assist-label", device.ID, ""
			u.name.SetText(device.Label)
			return
		}
	}
}

func (u *desktopUI) assistLayout(gtx layout.Context) layout.Dimensions {
	return u.content.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		children := []layout.Widget{u.label("Quick Assist", 18, true, guiInk)}
		if invite := u.agent.pendingAssist(); invite.code != "" {
			children = append(children,
				u.label("Enter this code in Computer Access Assist on the other PC. It expires at "+invite.expires.Format("3:04 PM")+".", 13, false, guiMuted),
				u.label(invite.code, 24, true, guiInk),
				func(gtx layout.Context) layout.Dimensions {
					return row(gtx, u.btn("assist-copy", "Copy code", true), u.btn("assist-cancel", "Cancel code", false))
				})
		} else if u.assistResult != nil {
			children = append(children, u.label("Getting a session code…", 13, false, guiMuted))
		} else {
			children = append(children, u.btn("assist-start", "Start Session", true))
		}
		children = append(children, u.label("Connected computers", 14, true, guiInk))
		count := 0
		for _, device := range u.agent.listDevices() {
			if device.Local {
				continue
			}
			count++
			children = append(children, func(gtx layout.Context) layout.Dimensions {
				return u.card(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, u.label(device.Label, 13, true, guiInk)),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return row(gtx, u.btn("assist-label-"+device.ID, "Rename", false), u.btn("assist-end-"+device.ID, "End Session", false))
						}),
					)
				})
			})
		}
		if count == 0 {
			children = append(children, u.label("No assisted computers connected", 13, false, guiMuted))
		}
		if u.errorText != "" {
			children = append(children, u.label(u.errorText, 13, false, guiRed))
		}
		return column(gtx, children...)
	})
}
