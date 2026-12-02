package link

import (
	"crypto/rand"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	AssistPath         = "/v1/assist"
	AssistCheckPath    = AssistPath + "/check"
	AssistCodesPath    = "/v1/assist-codes"
	AssistCodeLifetime = 5 * time.Minute
	assistAlphabet     = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

type AssistTarget struct {
	DeviceID      string `json:"device_id,omitempty"`
	CloudflareURL string `json:"cloudflare_url,omitempty"`
	Ticket        string `json:"ticket"`
}

type AssistCode struct {
	Code string `json:"code"`
}

func NewAssistCode() string {
	var code [10]byte
	_, _ = rand.Read(code[:])
	for i, b := range code {
		code[i] = assistAlphabet[b&31]
	}
	return string(code[:])
}

var codeAliases = strings.NewReplacer("-", "", " ", "", "O", "0", "I", "1", "L", "1")

func NormalizeAssistCode(raw string) string {
	code := codeAliases.Replace(strings.ToUpper(strings.TrimSpace(raw)))
	if len(code) != 10 || strings.ContainsFunc(code, func(r rune) bool { return !strings.ContainsRune(assistAlphabet, r) }) {
		return ""
	}
	return code
}

var quickTunnelHost = regexp.MustCompile(`^[a-z0-9-]+\.trycloudflare\.com$`)

func ValidAssistTarget(t AssistTarget) bool {
	if !ValidID(t.Ticket) {
		return false
	}
	if t.DeviceID != "" {
		return t.CloudflareURL == "" && ValidID(t.DeviceID)
	}
	u, err := url.Parse(t.CloudflareURL)
	return err == nil && u.Scheme == "https" && quickTunnelHost.MatchString(u.Host) && t.CloudflareURL == "https://"+u.Host
}
