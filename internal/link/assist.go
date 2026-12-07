package link

import (
	"crypto/rand"
	"strings"
	"time"
)

const (
	AssistPath         = "/v1/assist"
	AssistCodesPath    = "/v1/assist-codes"
	AssistCodeLifetime = 5 * time.Minute
	assistAlphabet     = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

type AssistTarget struct {
	DeviceID string `json:"device_id"`
	Ticket   string `json:"ticket"`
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

func ValidAssistTarget(t AssistTarget) bool {
	return ValidID(t.DeviceID) && ValidID(t.Ticket)
}
