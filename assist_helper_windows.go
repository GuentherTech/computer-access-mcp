//go:build windows && assisthelper && !headless

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"unsafe"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
	"golang.org/x/sys/windows"
)

const (
	assistTitle = "Computer Access Assist"

	assistOK       = 1
	assistCancel   = 2
	assistCode     = 100
	assistDesktop  = 101
	assistStatus   = 102
	assistWMUpdate = 0x8001
)

var (
	assistUser32             = windows.NewLazySystemDLL("user32.dll")
	assistDialogBox          = assistUser32.NewProc("DialogBoxIndirectParamW")
	assistEndDialog          = assistUser32.NewProc("EndDialog")
	assistGetDlgItem         = assistUser32.NewProc("GetDlgItem")
	assistGetDlgItemText     = assistUser32.NewProc("GetDlgItemTextW")
	assistSetDlgItemText     = assistUser32.NewProc("SetDlgItemTextW")
	assistIsDlgButtonChecked = assistUser32.NewProc("IsDlgButtonChecked")
	assistEnableWindow       = assistUser32.NewProc("EnableWindow")
	assistSetFocus           = assistUser32.NewProc("SetFocus")
	assistMessageBox         = assistUser32.NewProc("MessageBoxW")
)

type assistUpdate struct {
	online bool
	err    error
}

type assistDialog struct {
	cancel  context.CancelFunc
	ending  bool
	updates chan assistUpdate
}

func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	setDesktopAppIdentity()

	dialog := assistDialog{updates: make(chan assistUpdate, 2)}
	defer func() {
		if dialog.cancel != nil {
			dialog.cancel()
		}
	}()

	module, _, _ := iconModuleHandle.Call(0)
	template := assistDialogTemplate()
	result, _, err := assistDialogBox.Call(module, uintptr(unsafe.Pointer(&template[0])), 0, windows.NewCallback(dialog.handleMessage), 0)
	runtime.KeepAlive(template)
	if result == ^uintptr(0) {
		message, _ := windows.UTF16PtrFromString(fmt.Sprintf("Could not open the Assist window. %v", err))
		title, _ := windows.UTF16PtrFromString(assistTitle)
		assistMessageBox.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x10)
	}
}

func (d *assistDialog) handleMessage(hwnd, message, wParam, _ uintptr) uintptr {
	switch message {
	case 0x0110: // WM_INITDIALOG
		setDesktopWindowIcons(hwnd)
		code, _, _ := assistGetDlgItem.Call(hwnd, assistCode)
		// Allow pasted codes with separators or spaces while bounding input.
		iconPostMessage.Call(code, 0x00C5, 128, 0) // EM_SETLIMITTEXT
		return 1
	case 0x0010: // WM_CLOSE
		assistEndDialog.Call(hwnd, 0)
		return 1
	case 0x0111: // WM_COMMAND
		if wParam>>16 != 0 {
			return 0
		}
		switch uint16(wParam) {
		case assistCancel:
			assistEndDialog.Call(hwnd, 0)
			return 1
		case assistOK:
			if d.cancel == nil {
				d.join(hwnd)
			} else if !d.ending {
				d.ending = true
				d.cancel()
				setAssistControlEnabled(hwnd, assistOK, false)
				setAssistText(hwnd, assistStatus, "Ending session…")
			}
			return 1
		}
	case assistWMUpdate:
		var state assistUpdate
		select {
		case state = <-d.updates:
		default:
			return 0
		}
		if state.online {
			if !d.ending {
				setAssistText(hwnd, assistStatus, "Session active. This computer is accessible through MCP.")
			}
		} else {
			d.cancel()
			d.cancel = nil
			d.ending = false
			d.setConnecting(hwnd, false)
			if state.err != nil {
				setAssistText(hwnd, assistStatus, state.err.Error())
			} else {
				setAssistText(hwnd, assistStatus, "Session ended.")
			}
		}
		return 1
	}
	return 0
}

func (d *assistDialog) join(hwnd uintptr) {
	var input [129]uint16
	assistGetDlgItemText.Call(hwnd, assistCode, uintptr(unsafe.Pointer(&input[0])), uintptr(len(input)))
	code := link.NormalizeAssistCode(windows.UTF16ToString(input[:]))
	if code == "" {
		setAssistText(hwnd, assistStatus, "Enter the 10-character session code.")
		return
	}
	if _, err := findPowerShell(""); err != nil {
		setAssistText(hwnd, assistStatus, "PowerShell is unavailable on this PC.")
		return
	}

	var driver string
	if checked, _, _ := assistIsDlgButtonChecked.Call(hwnd, assistDesktop); checked == 1 {
		var err error
		driver, err = findCuaDriver("cua-driver")
		if err != nil {
			setAssistText(hwnd, assistStatus, "Install Cua Driver or clear Allow desktop control.")
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	setAssistText(hwnd, assistStatus, "Connecting…")
	setAssistText(hwnd, assistCode, "")
	d.setConnecting(hwnd, true)
	go d.runSession(ctx, hwnd, code, driver)
}

func (d *assistDialog) setConnecting(hwnd uintptr, connecting bool) {
	setAssistControlEnabled(hwnd, assistCode, !connecting)
	setAssistControlEnabled(hwnd, assistDesktop, !connecting)
	setAssistControlEnabled(hwnd, assistOK, true)
	if connecting {
		setAssistText(hwnd, assistOK, "End Session")
		button, _, _ := assistGetDlgItem.Call(hwnd, assistOK)
		assistSetFocus.Call(button)
	} else {
		setAssistText(hwnd, assistOK, "Allow access")
		code, _, _ := assistGetDlgItem.Call(hwnd, assistCode)
		assistSetFocus.Call(code)
	}
}

func (d *assistDialog) runSession(ctx context.Context, hwnd uintptr, code, driver string) {
	notify := func(state assistUpdate) {
		d.updates <- state
		iconPostMessage.Call(hwnd, assistWMUpdate, 0, 0)
	}
	home, _ := os.UserHomeDir()
	name, _ := os.Hostname()
	var host *computerMCPHost
	err := runAssistHelper(ctx, pairingRelayURL(), code, name, func(secret string) http.Handler {
		host = newComputerMCPHost(secret, &powerShell{lookup: func() (string, error) { return findPowerShell("") }, workdir: home, slots: make(chan struct{}, 4)})
		host.configure(computerUseConfig{Enabled: driver != "", Executable: driver})
		return host
	}, func() { notify(assistUpdate{online: true}) })
	if host != nil {
		host.close()
	}
	notify(assistUpdate{err: err})
}

func setAssistText(hwnd uintptr, id uint16, value string) {
	text, err := windows.UTF16PtrFromString(value)
	if err == nil {
		assistSetDlgItemText.Call(hwnd, uintptr(id), uintptr(unsafe.Pointer(text)))
	}
}

func setAssistControlEnabled(hwnd uintptr, id uint16, enabled bool) {
	control, _, _ := assistGetDlgItem.Call(hwnd, uintptr(id))
	var flag uintptr
	if enabled {
		flag = 1
	}
	assistEnableWindow.Call(control, flag)
}

// DialogBoxIndirectParamW takes a DLGTEMPLATE followed by DWORD-aligned
// DLGITEMTEMPLATE entries. Positions and dimensions are in dialog units.
func assistDialogTemplate() []uint16 {
	const (
		dialogStyle = 0x90C808C0 // WS_POPUP | WS_VISIBLE | WS_CAPTION | WS_SYSMENU | DS_CENTER | DS_MODALFRAME | DS_SETFONT
		control     = 0x5000     // High word of WS_CHILD | WS_VISIBLE.
		tabStop     = 0x0001     // High word of WS_TABSTOP.
		button      = 0x0080
		edit        = 0x0081
		static      = 0x0082
	)
	template := []uint16{dialogStyle & 0xffff, dialogStyle >> 16, 0, 0, 5, 0, 0, 242, 111, 0, 0}
	template = append(template, windows.StringToUTF16(assistTitle)...)
	template = append(template, 9)
	template = append(template, windows.StringToUTF16("MS Shell Dlg")...)

	add := func(styleLo, styleHi, x, y, width, height, id, class uint16, label string) {
		if len(template)%2 != 0 {
			template = append(template, 0)
		}
		template = append(template, styleLo, styleHi, 0, 0, x, y, width, height, id, 0xffff, class)
		template = append(template, windows.StringToUTF16(label)...)
		template = append(template, 0) // No creation data.
	}
	add(0, control, 12, 10, 218, 9, 0xffff, static, "Session code")
	add(0x0080, control|tabStop|0x0080, 12, 23, 218, 14, assistCode, edit, "") // ES_AUTOHSCROLL | WS_BORDER
	add(3, control|tabStop, 12, 43, 218, 12, assistDesktop, button, "Allow desktop control with Cua Driver")
	add(1, control|tabStop, 12, 62, 78, 15, assistOK, button, "Allow access")
	add(0x0080, control, 12, 83, 218, 23, assistStatus, static, "") // SS_NOPREFIX
	return template
}
