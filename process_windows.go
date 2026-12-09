//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

func processIsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func showAgentLaunchError(message string) {
	text, err := windows.UTF16PtrFromString(message)
	if err == nil {
		title, _ := windows.UTF16PtrFromString("Computer Access")
		windows.MessageBox(0, text, title, windows.MB_ICONERROR)
	}
}

// Inno Setup checks this marker before upgrading or uninstalling a running
// agent, including one with its main window closed. Windows releases it on exit.
func registerInstallerMutex() error {
	name, _ := windows.UTF16PtrFromString(`Local\GuentherTech.ComputerAccess`)
	handle, err := windows.CreateMutex(nil, false, name)
	if handle == 0 {
		return err
	}
	return nil
}

func configureProcess(cmd *exec.Cmd) {
	// An unset Token lets children inherit the host's token, including UAC elevation.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Cancel = func() error {
		// Kill descendants too, including native programs started by PowerShell.
		dir, err := windows.GetSystemDirectory()
		if err != nil {
			return cmd.Process.Kill()
		}
		killer := exec.Command(filepath.Join(dir, "taskkill.exe"), "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		killer.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := killer.Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
