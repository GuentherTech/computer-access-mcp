//go:build windows

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
	"github.com/hashicorp/yamux"
	"golang.org/x/sys/windows"
)

const adminWorkerSupported = true

func launchAdminWorker(address, secret string, desktop bool) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return err
	}
	args := windows.ComposeCommandLine([]string{"admin-worker", address, secret, strconv.FormatBool(desktop)})
	parameters, err := windows.UTF16PtrFromString(args)
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cwd, err := windows.UTF16PtrFromString(systemDir)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil || err == syscall.Errno(windows.S_FALSE) {
		defer windows.CoUninitialize()
	}
	err = windows.ShellExecute(0, verb, file, parameters, cwd, windows.SW_SHOWNORMAL)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return errUACDeclined
	}
	return err
}

func runAdminWorker(args []string) error {
	if len(args) != 3 || !processIsElevated() {
		return errors.New("an administrator worker requires a launch from Computer Access and Windows elevation")
	}
	address, err := netip.ParseAddrPort(args[0])
	if err != nil || address.Addr() != netip.AddrFrom4([4]byte{127, 0, 0, 1}) || len(args[1]) < 40 {
		return errors.New("invalid administrator worker endpoint")
	}
	desktop, err := strconv.ParseBool(args[2])
	if err != nil {
		return err
	}
	workdir, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("tcp4", address.String(), 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := adminHandshake(conn, args[1], false); err != nil {
		return err
	}
	session, err := yamux.Server(conn, link.MuxConfig())
	if err != nil {
		return err
	}
	defer session.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-session.CloseChan(); cancel() }()
	shell := &powerShell{lookup: findAdminPowerShell, workdir: workdir, slots: make(chan struct{}, 4)}
	host := newComputerMCPHost(args[1], shell)
	host.configure(computerUseConfig{Enabled: desktop})
	defer host.close()
	server := &http.Server{
		Handler: host, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(ctx, desktopConnectionKey{}, ctx)
		},
	}
	server.SetKeepAlivesEnabled(false)
	defer server.Close()
	_ = server.Serve(muxListener{session})
	cancel()
	shutdown, endShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer endShutdown()
	_ = server.Shutdown(shutdown)
	return nil
}

func findAdminPowerShell() (string, error) {
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); err == nil {
		path := filepath.Join(dir, "PowerShell", "7", "pwsh.exe")
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), nil
}
