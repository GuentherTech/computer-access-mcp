package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxAssistDevices      = 16
	assistDesktopProtocol = "computer-access-desktop"
)

type assistState struct {
	invite  assistInvite
	devices map[string]*assistDevice
}

type assistInvite struct {
	code    string
	hash    string
	expires time.Time
}

type deviceInfo struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Hostname string `json:"hostname"`
	Local    bool   `json:"local"`
}

type assistDevice struct {
	info           deviceInfo
	client         *mcp.ClientSession
	ctx            context.Context
	cancel         context.CancelFunc
	desktopEnabled bool
}

func (a *agent) startAssist(ctx context.Context) error {
	a.mu.Lock()
	if !a.config.Enabled || !a.connected || len(a.runtimes) == 0 {
		a.mu.Unlock()
		return errors.New("start Computer Access and enable an MCP service before pairing")
	}
	if len(a.assist.devices) >= maxAssistDevices {
		a.mu.Unlock()
		return errors.New("end a session before connecting another computer")
	}
	target := link.AssistTarget{Ticket: link.NewID(), CloudflareURL: a.publicURL}
	base, authorization := pairingRelayURL(), ""
	if a.config.Mode == "relay" {
		base, authorization = a.config.RelayURL, a.config.DeviceSecret
		target.DeviceID, target.CloudflareURL = a.config.DeviceID, ""
	}
	hash := link.Hash(target.Ticket)
	a.assist.invite = assistInvite{hash: hash}
	a.mu.Unlock()
	var response link.AssistCode
	started := time.Now()
	err := requestAssistCode(ctx, base, "", authorization, target, &response)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.assist.invite.hash != hash {
		return errors.New("the pairing request was cancelled")
	}
	if err != nil {
		a.assist.invite = assistInvite{}
		return err
	}
	code := link.NormalizeAssistCode(response.Code)
	if code == "" {
		a.assist.invite = assistInvite{}
		return errors.New("the pairing relay returned an invalid session code")
	}
	// Keep the local deadline independent of the relay's clock.
	a.assist.invite = assistInvite{code: code[:5] + "-" + code[5:], hash: hash, expires: started.Add(link.AssistCodeLifetime)}
	return nil
}

func (a *agent) pendingAssist() assistInvite {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if time.Now().Before(a.assist.invite.expires) {
		return a.assist.invite
	}
	return assistInvite{}
}

func (a *agent) checkAssistTunnel(w http.ResponseWriter, r *http.Request) {
	ticket := link.Bearer(r)
	if r.Method != http.MethodGet || r.ContentLength != 0 || r.Header.Get("Origin") != "" || !link.ValidID(ticket) {
		http.NotFound(w, r)
		return
	}
	a.mu.RLock()
	invite := a.assist.invite
	ok := a.config.Enabled && a.config.Mode == "cloudflare" && a.connected && invite.code == "" && link.Match(ticket, invite.hash)
	a.mu.RUnlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *agent) cancelAssistInvite() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.assist.invite = assistInvite{}
}

func (a *agent) clearAssistLocked() {
	a.disconnectAssistDevicesLocked()
	a.assist.invite = assistInvite{}
}

func (a *agent) disconnectAssistDevicesLocked() {
	for _, device := range a.assist.devices {
		device.cancel()
	}
	a.assist.devices = nil
}

func (a *agent) endAssist(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if device := a.assist.devices[id]; device != nil {
		device.cancel()
		delete(a.assist.devices, id)
	}
}

func validDeviceLabel(label string) bool {
	return label != "" && len(label) <= 100 && !strings.ContainsFunc(label, unicode.IsControl) &&
		!strings.EqualFold(label, "local") && !link.ValidID(strings.ToLower(label))
}

func (a *agent) labelTakenLocked(label, except string) bool {
	if strings.EqualFold(label, a.config.Name) {
		return true
	}
	for id, device := range a.assist.devices {
		if id != except && strings.EqualFold(label, device.info.Label) {
			return true
		}
	}
	return false
}

func (a *agent) renameAssist(id, label string) error {
	label = strings.TrimSpace(label)
	a.mu.Lock()
	defer a.mu.Unlock()
	device := a.assist.devices[id]
	if device == nil {
		return errors.New("the computer has disconnected")
	}
	if !validDeviceLabel(label) || a.labelTakenLocked(label, id) {
		return errors.New("enter a unique device label of up to 100 bytes")
	}
	device.info.Label = label
	return nil
}

func (a *agent) listDevices() []deviceInfo {
	a.mu.RLock()
	defer a.mu.RUnlock()
	devices := make([]deviceInfo, 0, len(a.assist.devices)+1)
	if a.localAccess != nil {
		devices = append(devices, deviceInfo{ID: "local", Label: a.config.Name, Hostname: a.hostname, Local: true})
	}
	for _, device := range a.assist.devices {
		if device.client != nil && device.ctx.Err() == nil {
			devices = append(devices, device.info)
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Local != devices[j].Local {
			return devices[i].Local
		}
		return devices[i].Label < devices[j].Label
	})
	return devices
}

func (a *agent) acceptAssist(w http.ResponseWriter, r *http.Request, mode string) {
	secret := link.Bearer(r)
	if r.Method != http.MethodGet || r.ContentLength != 0 || r.Header.Get("Origin") != "" || !link.ValidID(secret) ||
		!strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.NotFound(w, r)
		return
	}
	hostname := strings.TrimSpace(r.Header.Get("X-Assist-Hostname"))
	if hostname == "" || len(hostname) > 80 || strings.ContainsFunc(hostname, unicode.IsControl) {
		hostname = "Remote computer"
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	a.mu.Lock()
	invite := a.assist.invite
	if !a.config.Enabled || len(a.runtimes) == 0 || mode != a.config.Mode || !time.Now().Before(invite.expires) ||
		!link.Match(secret, invite.hash) || len(a.assist.devices) >= maxAssistDevices {
		a.mu.Unlock()
		http.Error(w, "Pairing code is invalid, expired, or already used", http.StatusUnauthorized)
		return
	}
	id := link.NewID()
	label := hostname
	for suffix := 2; !validDeviceLabel(label) || a.labelTakenLocked(label, ""); suffix++ {
		label = fmt.Sprintf("%s (%d)", hostname, suffix)
	}
	device := &assistDevice{
		info: deviceInfo{ID: id, Label: label, Hostname: hostname}, ctx: ctx, cancel: cancel,
		desktopEnabled: a.config.ComputerUse.Enabled,
	}
	if a.assist.devices == nil {
		a.assist.devices = make(map[string]*assistDevice)
	}
	a.assist.devices[id] = device
	a.assist.invite = assistInvite{}
	a.mu.Unlock()
	defer a.endAssist(id)

	options := &websocket.AcceptOptions{}
	if device.desktopEnabled {
		options.Subprotocols = []string{assistDesktopProtocol}
	}
	ws, err := websocket.Accept(w, r, options)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	session, err := yamux.Client(websocket.NetConn(ctx, ws, websocket.MessageBinary), link.MuxConfig())
	if err != nil {
		return
	}
	defer session.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "computer-access-quick-assist", Version: "1"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: "http://127.0.0.1/mcp", DisableStandaloneSSE: true, MaxRetries: -1,
		HTTPClient: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     assistTransport{session: session, secret: secret}, Timeout: 125 * time.Second,
		},
	}
	setup, stopSetup := context.WithTimeout(ctx, 15*time.Second)
	mcpSession, err := client.Connect(setup, transport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	stopSetup()
	if err != nil {
		return
	}
	defer mcpSession.Close()
	a.mu.Lock()
	device.client = mcpSession
	a.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-session.CloseChan():
	}
}

type assistTransport struct {
	session *yamux.Session
	secret  string
}

func (t assistTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.secret)
	return (link.Transport{Session: t.session}).RoundTrip(r)
}

func runAssistTunnel(ctx context.Context, endpoint, secret, hostname string, handler func(string, bool) http.Handler, online func(bool)) error {
	if strings.HasPrefix(endpoint, "https://") {
		endpoint = "wss://" + strings.TrimPrefix(endpoint, "https://")
	} else {
		endpoint = "ws://" + strings.TrimPrefix(endpoint, "http://")
	}
	dial, cancel := context.WithTimeout(ctx, 15*time.Second)
	ws, response, err := websocket.Dial(dial, endpoint, &websocket.DialOptions{
		HTTPClient:   relayClient(),
		HTTPHeader:   http.Header{"Authorization": {"Bearer " + secret}, "X-Assist-Hostname": {hostname}},
		Subprotocols: []string{assistDesktopProtocol},
	})
	cancel()
	if err != nil {
		if response != nil {
			response.Body.Close()
			switch response.StatusCode {
			case http.StatusUnauthorized:
				return errors.New("the code expired or was already used. Ask for a new code")
			case http.StatusNotFound:
				return errors.New("the host or relay does not support this code. Check that both support Quick Assist")
			}
		}
		return errors.New("could not reach the Quick Assist host. Check the connection and ask for a fresh code")
	}
	defer ws.CloseNow()
	session, err := yamux.Server(websocket.NetConn(ctx, ws, websocket.MessageBinary), link.MuxConfig())
	if err != nil {
		return err
	}
	defer session.Close()
	desktopEnabled := ws.Subprotocol() == assistDesktopProtocol
	server := &http.Server{Handler: handler(secret, desktopEnabled), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	server.SetKeepAlivesEnabled(false)
	stop := context.AfterFunc(ctx, func() { _ = server.Close(); _ = session.Close() })
	defer stop()
	defer server.Close()
	online(desktopEnabled)
	_ = server.Serve(muxListener{session})
	if ctx.Err() != nil {
		return nil
	}
	return errors.New("the Quick Assist session ended")
}
