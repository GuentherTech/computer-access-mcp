package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/GuentherTech/computer-access-mcp/internal/link"
)

const hostedPairingRelay = "https://computer-acesss.gtinc.ca"

func pairingRelayURL() string {
	if base := os.Getenv("COMPUTER_ACCESS_PAIRING_RELAY"); base != "" {
		return base
	}
	return hostedPairingRelay
}

func requestAssistCode(ctx context.Context, base, suffix, authorization string, input, output any) error {
	base, err := link.BaseURL(base)
	if err != nil {
		return err
	}
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+link.AssistCodesPath+suffix, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if authorization != "" {
		request.Header.Set("Authorization", "Bearer "+authorization)
	}
	response, err := relayClient().Do(request)
	if err != nil {
		return errors.New("could not connect to the pairing relay")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(response.Body, 1024)).Decode(output); err != nil {
			return errors.New("the pairing relay returned an invalid response")
		}
		return nil
	case http.StatusUnauthorized:
		if suffix == "/redeem" {
			return errors.New("the code is invalid, expired, or already used. Ask for a new code")
		}
	case http.StatusNotFound:
		return errors.New("the pairing relay needs an update to support short codes")
	}
	return errors.New("the pairing relay could not start the session. Try again")
}

func runAssistHelper(ctx context.Context, base, code, hostname string, handler func(string, bool) http.Handler, online func(bool)) error {
	code = link.NormalizeAssistCode(code)
	if code == "" {
		return errors.New("enter the 10-character session code")
	}
	base, err := link.BaseURL(base)
	if err != nil {
		return err
	}
	var target link.AssistTarget
	if err := requestAssistCode(ctx, base, "/redeem", "", link.AssistCode{Code: code}, &target); err != nil {
		return err
	}
	if !link.ValidAssistTarget(target) {
		return errors.New("the pairing relay returned an invalid destination")
	}
	endpoint := target.CloudflareURL + link.AssistPath
	if target.DeviceID != "" {
		endpoint = base + link.AssistPath + "/" + target.DeviceID
	}
	return runAssistTunnel(ctx, endpoint, target.Ticket, hostname, handler, online)
}
