package relay

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
)

const maxPendingAssistCodes = 4096

type assistCodeEntry struct {
	target  link.AssistTarget
	expires time.Time
}

func (s *Server) handleAssistCodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Origin") != "" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if r.URL.Path == link.AssistCodesPath+"/redeem" {
		var request link.AssistCode
		if decoder.Decode(&request) != nil {
			http.Error(w, "Invalid session code", http.StatusBadRequest)
			return
		}
		code := link.NormalizeAssistCode(request.Code)
		s.mu.Lock()
		entry, ok := s.assistCodes[code]
		delete(s.assistCodes, code)
		s.mu.Unlock()
		if !ok || !time.Now().Before(entry.expires) {
			http.Error(w, "Session code is unavailable", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(entry.target)
		return
	}
	var target link.AssistTarget
	if decoder.Decode(&target) != nil || !link.ValidAssistTarget(target) {
		http.Error(w, "Invalid pairing target", http.StatusBadRequest)
		return
	}
	if target.CloudflareURL != "" && !s.checkAssistTunnel(r, target) {
		http.Error(w, "Quick Tunnel did not confirm pairing", http.StatusServiceUnavailable)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		http.Error(w, "Relay is stopping", http.StatusServiceUnavailable)
		return
	}
	if target.DeviceID != "" {
		device, ok := s.db.Devices[target.DeviceID]
		session := s.sessions[target.DeviceID]
		if !ok || !link.Match(link.Bearer(r), device.SecretHash) || !device.Manifest.Enabled || session == nil || session.IsClosed() {
			deny(w)
			return
		}
	}
	now := time.Now()
	for code, entry := range s.assistCodes {
		if !now.Before(entry.expires) || (entry.target.DeviceID == target.DeviceID && entry.target.CloudflareURL == target.CloudflareURL) {
			delete(s.assistCodes, code)
		}
	}
	if len(s.assistCodes) >= maxPendingAssistCodes {
		http.Error(w, "Too many pending sessions", http.StatusServiceUnavailable)
		return
	}
	if s.assistCodes == nil {
		s.assistCodes = make(map[string]assistCodeEntry)
	}
	code := link.NewAssistCode()
	for s.assistCodes[code].expires.After(now) {
		code = link.NewAssistCode()
	}
	expires := now.Add(link.AssistCodeLifetime)
	s.assistCodes[code] = assistCodeEntry{target: target, expires: expires}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(link.AssistCode{Code: code})
}

func (s *Server) checkAssistTunnel(r *http.Request, target link.AssistTarget) bool {
	select {
	case s.assistProbes <- struct{}{}:
		defer func() { <-s.assistProbes }()
	default:
		return false
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.CloudflareURL+link.AssistCheckPath, nil)
	if err != nil {
		return false
	}
	request.Header.Set("Authorization", "Bearer "+target.Ticket)
	response, err := s.assistHTTP.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode == http.StatusNoContent
}
