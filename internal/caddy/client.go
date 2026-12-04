package caddy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cpm/internal/i18n"
)

// APIError is an error response from the Caddy Admin API (Caddy is reachable
// but rejected the request).
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

var ErrNoAdminURL = i18n.Errorf("caddy.no_admin_url")

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func NewClient(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTP:    &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) do(method, path, contentType string, body []byte, headers ...string) ([]byte, error) {
	if c.BaseURL == "" {
		return nil, ErrNoAdminURL
	}
	req, err := http.NewRequest(method, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, i18n.Errorf("caddy.unreachable", c.BaseURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		if msg == "" {
			msg = resp.Status
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	return data, nil
}

// Adapt validates a Caddyfile by converting it to JSON. Returns adapter warnings.
func (c *Client) Adapt(caddyfile string) ([]string, error) {
	data, err := c.do(http.MethodPost, "/adapt", "text/caddyfile", []byte(caddyfile))
	if err != nil {
		return nil, err
	}
	var res struct {
		Warnings []struct {
			File      string `json:"file"`
			Line      int    `json:"line"`
			Directive string `json:"directive"`
			Message   string `json:"message"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, i18n.Errorf("caddy.adapt_unexpected", err)
	}
	var warnings []string
	for _, w := range res.Warnings {
		warnings = append(warnings, fmt.Sprintf("line %d: %s", w.Line, w.Message))
	}
	return warnings, nil
}

// Load replaces Caddy's running config with the given Caddyfile.
func (c *Client) Load(caddyfile string) error {
	_, err := c.do(http.MethodPost, "/load", "text/caddyfile", []byte(caddyfile))
	return err
}

// Reload is Load, but Caddy also reloads when the config did not change, so
// files it reads (such as certificates) are read again.
func (c *Client) Reload(caddyfile string) error {
	_, err := c.do(http.MethodPost, "/load", "text/caddyfile", []byte(caddyfile), "Cache-Control", "must-revalidate")
	return err
}

// Config returns Caddy's running JSON config; used as a health check.
func (c *Client) Config() (json.RawMessage, error) {
	data, err := c.do(http.MethodGet, "/config/", "", nil)
	return data, err
}
