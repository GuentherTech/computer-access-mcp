package main

import (
	"net/http"
	"sync"
)

type computerUseConfig struct {
	Enabled bool `json:"enabled"`
}

type computerMCPHost struct {
	mu            sync.RWMutex
	handler       http.Handler
	authenticated http.Handler
	build         func(*desktopControl) http.Handler
	desktop       *desktopControl
}

func newComputerMCPHost(token string, shell *powerShell) *computerMCPHost {
	return newRoutedMCPHost(token, shell, nil)
}

func newRoutedMCPHost(token string, shell *powerShell, a *agent) *computerMCPHost {
	h := &computerMCPHost{build: func(desktop *desktopControl) http.Handler {
		server := newRoutedMCPServer(shell, instructions, a)
		if desktop != nil {
			desktop.register(server)
		}
		return mcpTransport(server)
	}}
	h.handler = h.build(nil)
	h.authenticated = authenticateMCP(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.RLock()
		handler := h.handler
		h.mu.RUnlock()
		handler.ServeHTTP(w, r)
	}))
	return h
}

func (h *computerMCPHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.authenticated.ServeHTTP(w, r)
}

func (h *computerMCPHost) configure(config computerUseConfig) {
	h.mu.Lock()
	defer h.mu.Unlock()
	enabled := config.Enabled && desktopSupported
	if enabled == (h.desktop != nil) {
		return
	}
	if enabled {
		h.desktop = &desktopControl{}
	} else {
		h.desktop.close()
		h.desktop = nil
	}
	h.handler = h.build(h.desktop)
}

func (h *computerMCPHost) close() {
	h.configure(computerUseConfig{})
}
