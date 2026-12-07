package main

import (
	"net/http"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
)

const activationPath = "/api/show"

const elevatedLaunchHeader = "X-Computer-Access-Elevated"

type serviceView struct {
	serviceConfig
	URL string
}
type agentView struct {
	Name      string
	RelayURL  string
	Enabled   bool
	Connected bool
	Error     string
	Services  []serviceView
}

func (a *agent) view() agentView {
	a.mu.RLock()
	defer a.mu.RUnlock()
	v := agentView{Name: a.config.Name, RelayURL: a.config.RelayURL, Enabled: a.config.Enabled, Connected: a.connected, Error: a.lastError, Services: []serviceView{}}
	base := a.config.RelayURL
	for _, s := range a.config.Services {
		u := ""
		if base != "" {
			u = base + "/s/" + s.URLID
		}
		v.Services = append(v.Services, serviceView{serviceConfig: s, URL: u})
	}
	return v
}

func (a *agent) activationHandler(token, host string) http.Handler {
	tokenHash := link.Hash(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost || r.URL.Path != activationPath {
			http.NotFound(w, r)
			return
		}
		if r.Host != host {
			http.Error(w, "Invalid host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+host {
			http.Error(w, "Invalid origin", http.StatusForbidden)
			return
		}
		if !link.Match(link.Bearer(r), tokenHash) {
			http.Error(w, "Invalid activation token", http.StatusUnauthorized)
			return
		}
		if processIsElevated() {
			w.Header().Set(elevatedLaunchHeader, "true")
		} else if r.Header.Get(elevatedLaunchHeader) == "true" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		a.mu.RLock()
		show := a.showGUI
		a.mu.RUnlock()
		if show != nil {
			show()
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
