package export_test

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"cpm/internal/caddy"
	"cpm/internal/export"
	"cpm/internal/models"
)

const secret = "SECRET-"

// seedSecrets fills a store with every secret CPM knows; each value starts
// with secret.
func seedSecrets(t *testing.T, s *models.Store) {
	t.Helper()
	// Replace stores a missing setting as an empty one, which means the same.
	for _, k := range export.SettingKeys {
		must(t, s.SetSetting(k, ""))
	}
	for k, v := range map[string]string{
		models.KeyCloudflareAPIToken: secret + "cloudflare",
		models.KeyTurnstileEnabled:   "1",
		models.KeyTurnstileSiteKey:   "site-1",
		models.KeyTurnstileSecretKey: secret + "turnstile",
		models.KeyMailHost:           "smtp.example.com",
		models.KeyMailFrom:           "cpm@example.com",
		models.KeyMailUsername:       "mailer",
		models.KeyMailPassword:       secret + "mail",
	} {
		must(t, s.SetSetting(k, v))
	}
	for _, def := range caddy.Plugins {
		p := models.Plugin{Key: def.Key, Settings: map[string]string{"unknown": secret + def.Key}}
		for _, f := range def.Fields {
			switch {
			case f.Setting != "":
			case f.Type == "password":
				p.Settings[f.Key] = secret + def.Key + "-" + f.Key
			default:
				p.Settings[f.Key] = "public-" + f.Key
			}
		}
		must(t, s.SavePlugin(p))
	}
	// Some plugins that are in use, with and without a secret.
	for key, settings := range map[string]map[string]string{
		"cloudflare":  {},
		"crowdsec":    {"api_url": "http://crowdsec:8080", "api_key": secret + "crowdsec"},
		"dynamic_dns": {"provider": "duckdns", "domains": "example.com"},
		"webdav":      {"root": "/srv/webdav"},
	} {
		must(t, s.SavePlugin(models.Plugin{Key: key, Enabled: true, ApplyAll: key == "cloudflare", Settings: settings}))
	}
	admin := models.User{Email: "admin@example.com", PasswordHash: secret + "admin", IsAdmin: true}
	bob := models.User{Email: "bob@example.com", PasswordHash: secret + "bob"}
	must(t, s.SaveUser(&admin))
	must(t, s.SaveUser(&bob))
	must(t, s.SaveAccessRule(&models.AccessRule{Name: "Shared", AuthMode: models.AuthPassword, Satisfy: models.SatisfyAll, PasswordHash: secret + "rule"}))
	cert := models.Certificate{Name: "Wild", CertPEM: "cert", KeyPEM: secret + "key", Domains: "*.example.com"}
	must(t, s.SaveCertificate(&cert))
	must(t, s.SaveProxyHost(&models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true,
		HostLinks: models.HostLinks{CertificateID: cert.ID}}))
}

// publicBundle exports without secrets and parses the result.
func publicBundle(t *testing.T, s *models.Store) (export.Bundle, string) {
	t.Helper()
	b, err := export.Build(s, secret+"caddyfile", false)
	must(t, err)
	raw, err := json.Marshal(b)
	must(t, err)
	out, err := export.Parse(bytes.NewReader(raw))
	must(t, err)
	return out, string(raw)
}

func apply(t *testing.T, s *models.Store, b export.Bundle, mode caddy.ImportMode, userID int64) export.Stats {
	t.Helper()
	var stats export.Stats
	must(t, s.InTx(func(tx *models.Store) error {
		var err error
		stats, err = export.Apply(tx, b, mode, userID)
		return err
	}))
	return stats
}

func fullJSON(t *testing.T, s *models.Store) string {
	t.Helper()
	b, err := export.Build(s, "", true)
	must(t, err)
	b.ExportedAt = 0
	raw, err := json.MarshalIndent(b, "", " ")
	must(t, err)
	return string(raw)
}

func TestExportLeavesOutSecrets(t *testing.T) {
	src := newStore(t)
	seedSecrets(t, src)
	b, raw := publicBundle(t, src)
	if i := strings.Index(raw, secret); i >= 0 {
		t.Errorf("secret exported: %s", raw[max(0, i-80):min(len(raw), i+60)])
	}
	if !b.SecretsOmitted || !strings.Contains(raw, "public-") || !strings.Contains(raw, "site-1") {
		t.Errorf("bundle: %s", raw)
	}
	if full := fullJSON(t, src); !strings.Contains(full, secret+"key") || strings.Contains(full, "secrets_omitted") {
		t.Error("full export lacks the secrets")
	}
}

// A new setting with a name like a secret must be left out as well.
func TestSecretSettingsAreListed(t *testing.T) {
	src := newStore(t)
	for _, k := range export.SettingKeys {
		must(t, src.SetSetting(k, "x"))
	}
	b, _ := publicBundle(t, src)
	re := regexp.MustCompile(`secret|token|_password$|api_key|private`)
	for k := range b.Settings {
		if re.MatchString(k) {
			t.Errorf("setting %s looks like a secret but is exported", k)
		}
	}
}

func TestImportWithoutSecretsKeepsThem(t *testing.T) {
	for _, mode := range []caddy.ImportMode{caddy.ImportMerge, caddy.ImportReplace} {
		s := newStore(t)
		seedSecrets(t, s)
		me, err := s.GetUserByEmail("admin@example.com")
		must(t, err)
		before := fullJSON(t, s)
		b, _ := publicBundle(t, s)
		stats := apply(t, s, b, mode, me.ID)
		if len(stats.MissingSecrets) > 0 || len(stats.Warnings) > 0 {
			t.Errorf("%s: %+v", mode, stats)
		}
		if after := fullJSON(t, s); after != before {
			t.Errorf("%s changed the configuration:\n%s\nwas:\n%s", mode, after, before)
		}
	}
}

func TestImportWithoutSecretsIntoEmptyInstallation(t *testing.T) {
	src := newStore(t)
	seedSecrets(t, src)
	must(t, src.SavePlugin(models.Plugin{Key: "duckdns", Settings: map[string]string{"api_token": secret}}))
	b, _ := publicBundle(t, src)

	dst := newStore(t)
	me := models.User{Email: "me@example.com", PasswordHash: "h", IsAdmin: true}
	must(t, dst.SaveUser(&me))
	stats := apply(t, dst, b, caddy.ImportReplace, me.ID)

	var got []string
	for _, e := range stats.MissingSecrets {
		got = append(got, e.Error())
	}
	text := strings.Join(got, "\n")
	for _, want := range []string{"Cloudflare DNS", "CrowdSec", "Dynamic DNS", `"Wild"`, `"Shared"`, "without a password: 2", "Turnstile", "mail server"} {
		if !strings.Contains(text, want) {
			t.Errorf("no report about %s in:\n%s", want, text)
		}
	}
	if len(got) != 8 || !strings.HasPrefix(got[0], "plugin ") || len(stats.Warnings) > 0 {
		t.Errorf("reports: %q, warnings: %v", got, stats.Warnings)
	}
	plugins, _ := dst.ListPlugins()
	if plugins["cloudflare"].Enabled || plugins["crowdsec"].Enabled || plugins["dynamic_dns"].Enabled || !plugins["webdav"].Enabled {
		t.Errorf("plugins: %+v", plugins)
	}
	if plugins["crowdsec"].Settings["api_url"] != "http://crowdsec:8080" {
		t.Errorf("settings of a switched off plugin lost: %+v", plugins["crowdsec"])
	}
	if hosts, _ := dst.ListProxyHosts(); len(hosts) != 1 || hosts[0].CertificateID != 0 {
		t.Errorf("hosts: %+v", hosts)
	}
	in, err := caddy.LoadInput(dst)
	must(t, err)
	if _, err := caddy.Generate(in); err != nil {
		t.Errorf("imported configuration does not generate: %v", err)
	}
}

func TestImportKeepsPairsTogether(t *testing.T) {
	src := newStore(t)
	seedSecrets(t, src)
	b, _ := publicBundle(t, src)

	dst := newStore(t)
	me := models.User{Email: "me@example.com", PasswordHash: "h", IsAdmin: true}
	must(t, dst.SaveUser(&me))
	must(t, dst.SetSetting(models.KeyTurnstileSiteKey, "site-2"))
	must(t, dst.SetSetting(models.KeyTurnstileSecretKey, "secret-2"))
	must(t, dst.SaveCertificate(&models.Certificate{Name: "Wild", CertPEM: "cert-2", KeyPEM: "key-2"}))
	stats := apply(t, dst, b, caddy.ImportReplace, me.ID)

	st, _ := dst.GetSettings()
	if st.TurnstileEnabled || st.TurnstileSiteKey != "site-2" || st.TurnstileSecretKey != "secret-2" {
		t.Errorf("Turnstile keys mixed: %v %q %q", st.TurnstileEnabled, st.TurnstileSiteKey, st.TurnstileSecretKey)
	}
	kept := false
	for _, e := range stats.MissingSecrets {
		kept = kept || strings.Contains(e.Error(), "another widget")
	}
	if !kept {
		t.Errorf("no report about Turnstile: %v", stats.MissingSecrets)
	}
	certs, _ := dst.ListCertificates()
	if len(certs) != 1 || certs[0].CertPEM != "cert-2" || certs[0].KeyPEM != "key-2" {
		t.Errorf("certificate and key mixed: %+v", certs)
	}
	if hosts, _ := dst.ListProxyHosts(); len(hosts) != 1 || hosts[0].CertificateID != certs[0].ID {
		t.Errorf("host lost its certificate: %+v", hosts)
	}
}

func TestAdminChanges(t *testing.T) {
	s := newStore(t)
	me := models.User{Email: "me@example.com", PasswordHash: "h-me", IsAdmin: true}
	must(t, s.SaveUser(&me))
	for _, u := range []models.User{
		{Email: "admin@example.com", PasswordHash: "h-admin", IsAdmin: true},
		{Email: "user@example.com", PasswordHash: "h-user"},
	} {
		must(t, s.SaveUser(&u))
	}
	for name, tc := range map[string]struct {
		user    export.User
		omitted bool
		want    string
	}{
		"new administrator":           {user: export.User{Email: "new@example.com", IsAdmin: true}, want: export.AdminNew},
		"new administrator, omitted":  {user: export.User{Email: "new@example.com", IsAdmin: true}, omitted: true, want: export.AdminNew},
		"new user":                    {user: export.User{Email: "new@example.com", PasswordHash: "x"}},
		"promoted":                    {user: export.User{Email: "user@example.com", PasswordHash: "h-user", IsAdmin: true}, want: export.AdminPromoted},
		"promoted, other case":        {user: export.User{Email: "User@Example.com", IsAdmin: true}, omitted: true, want: export.AdminPromoted},
		"other password":              {user: export.User{Email: "admin@example.com", PasswordHash: "x", IsAdmin: true}, want: export.AdminPassword},
		"other password, other case":  {user: export.User{Email: "ADMIN@example.com", PasswordHash: "x", IsAdmin: true}, want: export.AdminPassword},
		"other password, omitted":     {user: export.User{Email: "admin@example.com", PasswordHash: "x", IsAdmin: true}, omitted: true, want: export.AdminPassword},
		"password left out":           {user: export.User{Email: "admin@example.com", IsAdmin: true}, omitted: true},
		"unchanged administrator":     {user: export.User{Email: "admin@example.com", PasswordHash: "h-admin", IsAdmin: true}},
		"administrator becomes user":  {user: export.User{Email: "admin@example.com", PasswordHash: "x"}},
		"user with another password":  {user: export.User{Email: "user@example.com", PasswordHash: "x"}},
		"own account, other password": {user: export.User{Email: "Me@example.com", PasswordHash: "x", IsAdmin: true}},
	} {
		got, err := export.AdminChanges(s, export.Bundle{SecretsOmitted: tc.omitted, Users: []export.User{tc.user}}, me.ID)
		must(t, err)
		if tc.want == "" {
			if len(got) != 0 {
				t.Errorf("%s: %+v", name, got)
			}
		} else if len(got) != 1 || got[0].Kind != tc.want || got[0].Email != tc.user.Email {
			t.Errorf("%s: %+v, want %s", name, got, tc.want)
		}
	}
}

// A full bundle restores empty values too, also from older versions.
func TestFullBundleClearsSecrets(t *testing.T) {
	for _, version := range []string{"1", "2", "3"} {
		b, err := export.Parse(strings.NewReader(`{"version":` + version + `,"settings":{"mail_password":""},
			"plugins":[{"key":"crowdsec","enabled":false}],"users":[{"email":"invited@example.com"}]}`))
		must(t, err)
		dst := newStore(t)
		me := models.User{Email: "me@example.com", PasswordHash: "h", IsAdmin: true}
		must(t, dst.SaveUser(&me))
		must(t, dst.SetSetting(models.KeyMailPassword, "old"))
		must(t, dst.SavePlugin(models.Plugin{Key: "crowdsec", Settings: map[string]string{"api_key": "old"}}))
		stats := apply(t, dst, b, caddy.ImportReplace, me.ID)
		st, _ := dst.GetSettings()
		plugins, _ := dst.ListPlugins()
		if st.MailPassword != "" || plugins["crowdsec"].Settings["api_key"] != "" || len(stats.MissingSecrets) > 0 {
			t.Errorf("version %s: %q %+v %v", version, st.MailPassword, plugins["crowdsec"], stats.MissingSecrets)
		}
		if u, err := dst.GetUserByEmail("invited@example.com"); err != nil || u.PasswordHash != "" {
			t.Errorf("version %s: invited user: %+v %v", version, u, err)
		}
	}
}
