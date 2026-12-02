package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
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
	assistPath         = "/v1/assist"
	assistCodeLifetime = 5 * time.Minute
	maxAssistDevices   = 16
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
	info   deviceInfo
	client *mcp.ClientSession
	ctx    context.Context
	cancel context.CancelFunc
}

func (a *agent) startAssist() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.config.Enabled || !a.connected || len(a.runtimes) == 0 {
		return errors.New("start Computer Access and enable an MCP service before pairing")
	}
	if len(a.assist.devices) >= maxAssistDevices {
		return errors.New("end a session before connecting another computer")
	}
	endpoint := a.publicURL + assistPath
	if a.config.Mode == "relay" {
		endpoint = a.config.RelayURL + assistPath + "/" + a.config.DeviceID
	}
	secret := link.NewID()
	a.assist.invite = assistInvite{code: endpoint + "#" + secret, hash: link.Hash(secret), expires: time.Now().Add(assistCodeLifetime)}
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

func (a *agent) cancelAssistInvite() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.assist.invite = assistInvite{}
}

func (a *agent) clearAssistLocked() {
	for _, device := range a.assist.devices {
		device.cancel()
	}
	a.assist = assistState{}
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
	device := &assistDevice{info: deviceInfo{ID: id, Label: label, Hostname: hostname}, ctx: ctx, cancel: cancel}
	if a.assist.devices == nil {
		a.assist.devices = make(map[string]*assistDevice)
	}
	a.assist.devices[id] = device
	a.assist.invite = assistInvite{}
	a.mu.Unlock()
	defer a.endAssist(id)

	ws, err := websocket.Accept(w, r, nil)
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

func parseAssistCode(code string) (*url.URL, string, error) {
	endpoint, secret, ok := strings.Cut(strings.TrimSpace(code), "#")
	u, err := url.Parse(endpoint)
	if !ok || !link.ValidID(secret) || err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && link.IsLoopback(u.Hostname()))) ||
		(u.Path != assistPath && (!strings.HasPrefix(u.Path, assistPath+"/") || !link.ValidID(strings.TrimPrefix(u.Path, assistPath+"/")))) {
		return nil, "", errors.New("paste the full code from Quick Assist")
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	return u, secret, nil
}

func runAssistHelper(ctx context.Context, code, hostname string, handler func(string) http.Handler, online func()) error {
	u, secret, err := parseAssistCode(code)
	if err != nil {
		return err
	}
	dial, cancel := context.WithTimeout(ctx, 15*time.Second)
	ws, response, err := websocket.Dial(dial, u.String(), &websocket.DialOptions{
		HTTPClient: relayClient(),
		HTTPHeader: http.Header{"Authorization": {"Bearer " + secret}, "X-Assist-Hostname": {hostname}},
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
	server := &http.Server{Handler: handler(secret), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	server.SetKeepAlivesEnabled(false)
	stop := context.AfterFunc(ctx, func() { _ = server.Close(); _ = session.Close() })
	defer stop()
	defer server.Close()
	online()
	_ = server.Serve(muxListener{session})
	if ctx.Err() != nil {
		return nil
	}
	return errors.New("the Quick Assist session ended")
}
