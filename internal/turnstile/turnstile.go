// Package turnstile checks Cloudflare Turnstile tokens of the login pages.
package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ScriptURL is the widget script the login pages load.
const ScriptURL = "https://challenges.cloudflare.com/turnstile/v0/api.js"

// ResponseField is the form field the widget fills with its token.
const ResponseField = "cf-turnstile-response"

// VerifyURL is the siteverify endpoint; tests point it at a local server.
var VerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

var client = &http.Client{Timeout: 5 * time.Second}

// ErrNoToken means the form held no token, so the widget was not solved.
var ErrNoToken = errors.New("turnstile: no token")

// Error holds the error codes Cloudflare gave for a rejected token.
type Error struct{ Codes []string }

func (e *Error) Error() string {
	return "turnstile: rejected (" + strings.Join(e.Codes, ", ") + ")"
}

// BadSecret reports whether Cloudflare rejected the secret key itself.
func (e *Error) BadSecret() bool {
	for _, c := range e.Codes {
		if c == "missing-input-secret" || c == "invalid-input-secret" {
			return true
		}
	}
	return false
}

// Verify asks Cloudflare whether token is a valid solution of the widget with
// this secret key; ip is the address of the visitor and may be empty.
func Verify(ctx context.Context, secret, token, ip string) error {
	if token == "" {
		return ErrNoToken
	}
	form := url.Values{"secret": {secret}, "response": {token}}
	if ip != "" {
		form.Set("remoteip", ip)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, VerifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("turnstile: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Success bool     `json:"success"`
		Codes   []string `json:"error-codes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("turnstile: %s: %w", resp.Status, err)
	}
	if !out.Success {
		return &Error{Codes: out.Codes}
	}
	return nil
}
