package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	Addr          string
	DataDir       string
	Secret        []byte
	CaddyAdminURL string
	// Initial values for the config storage settings (Global page).
	ConfigMode     string
	ConfigDir      string
	CaddyConfigDir string
	// LogListen is where the log collector accepts Caddy's `output net` stream.
	LogListen string
	// LogAllow holds the networks that may deliver logs: loopback and private
	// networks unless CPM_LOG_ALLOW is set.
	LogAllow []*net.IPNet
	// Initial values for the Admin listen and log address fields (Global page).
	AdminListen string
	LogAddress  string
	// AccessAddress is the initial host:port where Caddy reaches CPM for the
	// logins of access rules.
	AccessAddress string
	// CaddyRun is the command CPM starts Caddy with; empty means Caddy runs
	// elsewhere.
	CaddyRun []string
	// CaddyDataDir is Caddy's data dir (with the certificate storage) as CPM
	// sees it; empty means $XDG_DATA_HOME/caddy or /data/caddy.
	CaddyDataDir string
	// TurnstileOff ignores the Turnstile settings of the login pages, to get
	// back in after a wrong site key or secret key.
	TurnstileOff bool
	// DryRun is "1" or "0" to set Dry-run at every start; empty keeps the
	// value from the UI.
	DryRun string
}

func Load() (*Config, error) {
	cfg := &Config{
		Addr:           ":" + env("PORT", "8080"),
		DataDir:        env("DATA_DIR", "./data"),
		CaddyAdminURL:  strings.TrimRight(env("CADDY_ADMIN_URL", ""), "/"),
		LogListen:      env("LOG_LISTEN", ":9514"),
		ConfigDir:      env("CONFIG_DIR", ""),
		CaddyConfigDir: env("CADDY_CONFIG_DIR", ""),
		AdminListen:    env("ADMIN_LISTEN", ""),
		LogAddress:     env("LOG_ADDRESS", ""),
		AccessAddress:  env("ACCESS_ADDRESS", ""),
		CaddyRun:       strings.Fields(env("CADDY_RUN", "")),
		CaddyDataDir:   env("CADDY_DATA_DIR", ""),
	}
	if cfg.AccessAddress == "" && len(cfg.CaddyRun) > 0 {
		// Caddy runs next to CPM, so it reaches CPM on the loopback address.
		cfg.AccessAddress = "127.0.0.1:" + env("PORT", "8080")
	}
	switch mode := strings.ToLower(env("CONFIG_MODE", "")); mode {
	case "":
	case "memory", "file":
		cfg.ConfigMode = mode
	default:
		return nil, fmt.Errorf("CPM_CONFIG_MODE: %q is invalid, use memory or file", mode)
	}
	switch v := strings.ToLower(env("TURNSTILE", "")); v {
	case "", "on":
	case "off":
		cfg.TurnstileOff = true
	default:
		return nil, fmt.Errorf("CPM_TURNSTILE: %q is invalid, use off or on", v)
	}
	switch v := strings.ToLower(env("DRY_RUN", "")); v {
	case "":
	case "on", "true", "1":
		cfg.DryRun = "1"
	case "off", "false", "0":
		cfg.DryRun = "0"
	default:
		return nil, fmt.Errorf("CPM_DRY_RUN: %q is invalid, use on or off", v)
	}
	var err error
	if cfg.LogAllow, err = parseAllow(env("LOG_ALLOW", "")); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("data dir: %w", err)
	}

	secret := env("SECRET", "")
	if secret == "" {
		var err error
		secret, err = loadOrCreateSecret(filepath.Join(cfg.DataDir, "secret.key"))
		if err != nil {
			return nil, err
		}
	}
	cfg.Secret = []byte(secret)
	return cfg, nil
}

// env reads CPM_<key>, falling back to the SCPM_<key> name of older versions.
func env(key, def string) string {
	for _, prefix := range []string{"CPM_", "SCPM_"} {
		if v := strings.TrimSpace(os.Getenv(prefix + key)); v != "" {
			return v
		}
	}
	return def
}

// privateRangesKey stands for privateRanges in CPM_LOG_ALLOW.
const privateRangesKey = "private_ranges"

// privateRanges are the networks that may send logs by default. CGNAT
// (100.64.0.0/10) is left out on purpose: providers use it for customers too.
var privateRanges = []string{
	"127.0.0.0/8", "::1/128",
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7",
}

// parseAllow reads the comma-separated CPM_LOG_ALLOW. Without any entry it
// returns privateRanges.
func parseAllow(raw string) ([]*net.IPNet, error) {
	var parts []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		switch {
		case part == "":
		case strings.EqualFold(part, privateRangesKey):
			parts = append(parts, privateRanges...)
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		parts = privateRanges
	}
	var out []*net.IPNet
	for _, part := range parts {
		if !strings.Contains(part, "/") {
			ip := net.ParseIP(part)
			if ip == nil {
				return nil, fmt.Errorf("CPM_LOG_ALLOW: %q is not an IP address or CIDR", part)
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(part)
		if err != nil {
			return nil, fmt.Errorf("CPM_LOG_ALLOW: %q is not an IP address or CIDR", part)
		}
		out = append(out, n)
	}
	return out, nil
}

func loadOrCreateSecret(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read secret: %w", err)
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		return "", fmt.Errorf("write secret: %w", err)
	}
	return secret, nil
}
