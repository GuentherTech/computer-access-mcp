package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/GuentherTech/computer-access-mcp/internal/persist"
	"github.com/GuentherTech/computer-access-mcp/internal/relay"
)

func TestSecondInstanceActivation(t *testing.T) {
	a, err := openAgent(filepath.Join(t.TempDir(), "agent.dat"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	c := a.snapshot()
	handler := a.activationHandler(c.ManagementToken, "127.0.0.1:17877")
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/api/state"},
		{http.MethodPost, "/api/shutdown"},
		{http.MethodPost, "/api/power"},
		{http.MethodPost, "/api/settings"},
		{http.MethodPost, "/api/services"},
		{http.MethodGet, activationPath},
	} {
		r := httptest.NewRequest(route.method, "http://127.0.0.1:17877"+route.path, nil)
		r.Header.Set("Authorization", "Bearer "+c.ManagementToken)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s returned %d, want 404", route.method, route.path, w.Code)
		}
	}
	for _, tc := range []struct {
		token, host, origin string
		want                int
	}{
		{"", "127.0.0.1:17877", "", http.StatusUnauthorized},
		{c.ManagementToken, "evil.example", "", http.StatusForbidden},
		{c.ManagementToken, "127.0.0.1:17877", "https://evil.example", http.StatusForbidden},
		{c.ManagementToken, "127.0.0.1:17877", "http://127.0.0.1:17877", http.StatusNoContent},
	} {
		r := httptest.NewRequest(http.MethodPost, "http://"+tc.host+activationPath, nil)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("activation returned %d, want %d", w.Code, tc.want)
		}
	}
	shown := false
	a.showGUI = func() { shown = true }
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:17877"+activationPath, nil)
	r.Header.Set("Authorization", "Bearer "+c.ManagementToken)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 204 || !shown {
		t.Fatal("second-instance activation failed")
	}
	shown = false
	r.Header.Set(elevatedLaunchHeader, "true")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if processIsElevated() {
		if w.Code != http.StatusNoContent || w.Header().Get(elevatedLaunchHeader) != "true" || !shown {
			t.Fatal("second elevated instance should activate the elevated agent")
		}
	} else if w.Code != http.StatusConflict || shown {
		t.Fatal("elevated launch should not activate a standard agent")
	}
}

func TestDesktopAddEditAndDelete(t *testing.T) {
	a, err := openAgent(filepath.Join(t.TempDir(), "agent.dat"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	if err := a.saveDesktopService("", "Other MCP"); err != nil {
		t.Fatal(err)
	}
	s := a.snapshot().Services[1]
	if err := a.saveDesktopService(s.ID, "Renamed MCP"); err != nil {
		t.Fatal(err)
	}
	updated := a.snapshot().Services[1]
	if updated.Password != s.Password || updated.URLID != s.URLID || updated.Name != "Renamed MCP" {
		t.Fatal("editing changed credentials or did not save name")
	}
	if err := a.desktopServiceAction(s.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	if len(a.snapshot().Services) != 1 {
		t.Fatal("service was not removed")
	}
}

func TestRenameKeepsRunningCommands(t *testing.T) {
	a, err := openAgent(filepath.Join(t.TempDir(), "agent.dat"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	id := a.snapshot().Services[0].ID
	running := a.runtimes[id].ctx
	if err := a.saveDesktopService(id, "Renamed MCP"); err != nil {
		t.Fatal(err)
	}
	if running.Err() != nil {
		t.Fatal("renaming a service canceled its running commands")
	}
	if got := a.runtimes[id].config.Name; got != "Renamed MCP" {
		t.Fatalf("runtime kept stale name %q", got)
	}
	if err := a.desktopServiceAction(id, "password"); err != nil {
		t.Fatal(err)
	}
	if running.Err() == nil {
		t.Fatal("rotating the password did not cancel running commands")
	}
}

func TestDesktopRelayAddressChangeKeepsCredentials(t *testing.T) {
	f := newFixture(t)
	before := f.agent.snapshot()
	next, err := relay.Open(filepath.Join(t.TempDir(), "relay.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	server := httptest.NewServer(next)
	defer server.Close()

	if err := f.agent.saveDesktopSettings(before.Name, server.URL+"/", "", before.ComputerUse, before.HideLocal); err != nil {
		t.Fatal(err)
	}
	service := before.Services[0]
	path := "/s/" + service.URLID
	waitFor(t, func() bool { return f.agent.view().Connected }, "connection to the new relay")
	status, body, err := publicRequest(server.URL+path, service.Password, http.MethodPost, []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil || status != http.StatusOK {
		t.Fatalf("new relay returned HTTP %d: %s (%v)", status, body, err)
	}
	waitStatus(t, before.RelayURL+path, service.Password, http.StatusServiceUnavailable)

	var stored agentConfig
	if err := persist.Load(f.configPath, &stored, true); err != nil {
		t.Fatal(err)
	}
	before.RelayURL = server.URL
	if !reflect.DeepEqual(stored, before) {
		t.Fatal("changing the relay URL altered other saved settings")
	}
}

func TestLegacyConnectionSettings(t *testing.T) {
	for _, relayURL := range []string{"", "https://relay.example.com"} {
		path := filepath.Join(t.TempDir(), "agent.dat")
		a, err := openAgent(path)
		if err != nil {
			t.Fatal(err)
		}
		legacy := struct {
			agentConfig
			Mode string `json:"mode"`
		}{a.snapshot(), "retired"}
		a.close()
		legacy.RelayURL = relayURL
		if err := persist.Save(path, legacy, true); err != nil {
			t.Fatal(err)
		}
		a, err = openAgent(path)
		if err != nil {
			t.Fatal(err)
		}
		got, service := a.snapshot(), a.view().Services[0]
		a.close()
		if !reflect.DeepEqual(got, legacy.agentConfig) {
			t.Fatalf("loading legacy settings changed saved configuration for relay %q", relayURL)
		}
		wantURL := ""
		if relayURL != "" {
			wantURL = relayURL + "/s/" + legacy.Services[0].URLID
		}
		if service.URL != wantURL {
			t.Errorf("service URL = %q, want %q", service.URL, wantURL)
		}
	}
}

func TestRetiredProxyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.dat")
	a, err := openAgent(path)
	if err != nil {
		t.Fatal(err)
	}
	before := a.snapshot().Services[0]
	saved := a.snapshot()
	proxy := newService("Old proxy")
	proxy.Kind = "http"
	saved.Services = append(saved.Services, proxy)
	a.close()
	if err := persist.Save(path, saved, true); err != nil {
		t.Fatal(err)
	}
	a, err = openAgent(path)
	if err != nil {
		t.Fatal(err)
	}
	after := a.snapshot()
	a.close()
	if len(after.Services) != 1 || !reflect.DeepEqual(after.Services[0], before) {
		t.Fatal("migration did not remove only the proxy")
	}
	var disk agentConfig
	if err := persist.Load(path, &disk, true); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(disk.Services, after.Services) {
		t.Fatal("migration was not persisted")
	}
}
