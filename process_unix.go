//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func registerInstallerMutex() error { return nil }

func processIsElevated() bool { return false }

func showAgentLaunchError(string) {}

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
