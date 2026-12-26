package export_test

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"cpm/internal/caddy"
	"cpm/internal/db"
	"cpm/internal/export"
	"cpm/internal/models"
)

func newStore(t *testing.T) *models.Store {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	return models.NewStore(sqlDB)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

var pluginKey = caddy.Plugins[0].Key

// seed fills a store with one of everything, linked together.
func seed(t *testing.T, s *models.Store) {
	t.Helper()
	must(t, s.SetSetting(models.KeyCaddyAdminURL, "http://source:2019"))
	must(t, s.SetSetting(models.KeyCloudflareAPIToken, "cf-secret"))
	must(t, s.SetSetting(models.KeyACMEEmail, "ops@example.com"))

	admin := models.User{Email: "admin@example.com", Name: "Admin", PasswordHash: "hash-admin", IsAdmin: true}
	bob := models.User{Email: "bob@example.com", PasswordHash: "hash-bob"}
	must(t, s.SaveUser(&admin))
	must(t, s.SaveUser(&bob))
	team := models.Group{Name: "Team", MemberIDs: []int64{bob.ID}}
	must(t, s.SaveGroup(&team))
	rule := models.AccessRule{Name: "Office", AuthMode: models.AuthUser, Satisfy: models.SatisfyAll, GroupIDs: []int64{team.ID}}
	must(t, s.SaveAccessRule(&rule))
	cert := models.Certificate{Name: "Wild", CertPEM: "cert", KeyPEM: "key", Domains: "*.example.com"}
	must(t, s.SaveCertificate(&cert))
	snippet := models.Set{Name: "extra", Body: "encode gzip", ApplyAll: true,
		Badge: models.Badge{BadgeType: models.BadgeTypeText, BadgeText: "X", BadgeBG: "bg-red"}}
	must(t, s.SaveSet(models.KindSnippets, &snippet))
	must(t, s.SavePlugin(models.Plugin{Key: pluginKey, Enabled: true, Settings: map[string]string{"a": "b"}}))

	headers, _ := s.ListSets(models.KindHeaderSets)
	must(t, s.SaveProxyHost(&models.ProxyHost{
		Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true,
		HostLinks: models.HostLinks{
			HeaderSetIDs: []int64{headers[0].ID}, Plugins: []string{pluginKey}, CertificateID: cert.ID,
			AccessRuleIDs: []int64{rule.ID}, ExcludedSnippetIDs: []int64{snippet.ID},
			SessionHours: 8, SessionRemember: models.RememberOff,
			Badge: models.Badge{BadgeType: models.BadgeTypeIcon, BadgeIcon: "star", BadgeDotColor: "yellow", BadgeText: "Fav"},
		},
	}))
	must(t, s.SaveRedirectHost(&models.RedirectHost{Domains: "old.example.com", Scheme: "auto", ForwardScheme: "auto", Target: "app.example.com", StatusCode: 301, Enabled: true}))
	must(t, s.SaveFileHost(&models.FileHost{Domains: "files.example.com", Scheme: "auto", Folder: "files", Browse: true, Enabled: true,
		FileHostOptions: models.FileHostOptions{SortBy: "name", Template: "gallery"}}))
}

// roundTrip exports src to JSON and parses it again.
func roundTrip(t *testing.T, src *models.Store) export.Bundle {
	t.Helper()
	b, err := export.Build(src, "# caddyfile", true)
	must(t, err)
	raw, err := json.Marshal(b)
	must(t, err)
	out, err := export.Parse(bytes.NewReader(raw))
	must(t, err)
	return out
}

func TestBuildLeavesOutConnection(t *testing.T) {
	src := newStore(t)
	seed(t, src)
	b := roundTrip(t, src)
	if _, ok := b.Settings[models.KeyCaddyAdminURL]; ok {
		t.Error("admin URL exported")
	}
	if b.Settings[models.KeyCloudflareAPIToken] != "cf-secret" || b.Caddyfile != "# caddyfile" {
		t.Errorf("settings or caddyfile missing: %+v", b.Settings)
	}
	if len(b.ProxyHosts) != 1 || b.ProxyHosts[0].Certificate != "Wild" || !slices.Equal(b.ProxyHosts[0].AccessRules, []string{"Office"}) {
		t.Errorf("links not by name: %+v", b.ProxyHosts)
	}
}

func TestOrderRoundTrip(t *testing.T) {
	src := newStore(t)
	seed(t, src)
	second := models.ProxyHost{Domains: "api.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.2:80"}
	must(t, src.SaveProxyHost(&second))
	sep := models.Separator{HostType: models.HostProxy, Label: "APIs", Color: "#123456"}
	must(t, src.SaveSeparator(&sep))
	app, _ := src.ListProxyHosts()
	var appID int64
	for _, h := range app {
		if h.Domains == "app.example.com" {
			appID = h.ID
		}
	}
	// api, then the separator, then app.
	must(t, src.SaveOrder(models.HostProxy, []string{"h:" + itoa(second.ID), "s:" + itoa(sep.ID), "h:" + itoa(appID)}))
	admin, _ := src.GetUserByEmail("admin@example.com")
	must(t, src.SetUserHostSort(admin.ID, `{"proxy":"manual"}`))
	b := roundTrip(t, src)

	dst := newStore(t)
	me := models.User{Email: "me@example.com", PasswordHash: "hash-me", IsAdmin: true}
	must(t, dst.SaveUser(&me))
	must(t, dst.SaveSeparator(&models.Separator{HostType: models.HostProxy, Label: "Old"}))
	must(t, dst.InTx(func(tx *models.Store) error {
		_, err := export.Apply(tx, b, caddy.ImportReplace, me.ID)
		return err
	}))

	pos := map[string]int64{}
	hosts, _ := dst.ListProxyHosts()
	for _, h := range hosts {
		pos[h.Domains] = h.Position
	}
	seps, _ := dst.ListSeparators(models.HostProxy)
	if len(seps) != 1 || seps[0].Label != "APIs" || seps[0].Color != "#123456" {
		t.Fatalf("separators: %+v", seps)
	}
	if !(pos["api.example.com"] < seps[0].Position && seps[0].Position < pos["app.example.com"]) {
		t.Errorf("order lost: hosts %v, separator %d", pos, seps[0].Position)
	}
	if u, _ := dst.GetUserByEmail("admin@example.com"); u.HostSort != `{"proxy":"manual"}` {
		t.Errorf("host sort = %q", u.HostSort)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestReplaceIntoOtherInstallation(t *testing.T) {
	src := newStore(t)
	seed(t, src)
	b := roundTrip(t, src)

	dst := newStore(t)
	must(t, dst.SetSetting(models.KeyCaddyAdminURL, "http://target:2019"))
	me := models.User{Email: "me@example.com", PasswordHash: "hash-me", IsAdmin: true}
	must(t, dst.SaveUser(&me))
	// Shift the IDs so they differ from the source.
	must(t, dst.SaveCertificate(&models.Certificate{Name: "Gone", CertPEM: "c", KeyPEM: "k"}))
	must(t, dst.SaveProxyHost(&models.ProxyHost{Domains: "stale.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "x:1"}))

	var stats export.Stats
	err := dst.InTx(func(tx *models.Store) error {
		var e error
		stats, e = export.Apply(tx, b, caddy.ImportReplace, me.ID)
		return e
	})
	must(t, err)
	if len(stats.Warnings) > 0 || stats.ProxyHosts != 1 || stats.Users != 2 {
		t.Fatalf("stats: %+v", stats)
	}

	st, _ := dst.GetSettings()
	if st.CaddyAdminURL != "http://target:2019" || st.CloudflareAPIToken != "cf-secret" || st.ACMEEmail != "ops@example.com" {
		t.Errorf("settings: %+v", st)
	}
	if u, err := dst.GetUser(me.ID); err != nil || !u.IsAdmin {
		t.Errorf("current admin lost: %v %+v", err, u)
	}
	bob, err := dst.GetUserByEmail("bob@example.com")
	must(t, err)
	groups, _ := dst.ListGroups()
	if len(groups) != 1 || !slices.Equal(groups[0].MemberIDs, []int64{bob.ID}) {
		t.Errorf("groups: %+v", groups)
	}
	rules, _ := dst.ListAccessRules()
	if len(rules) != 1 || !slices.Equal(rules[0].GroupIDs, []int64{groups[0].ID}) {
		t.Errorf("rules: %+v", rules)
	}
	certs, _ := dst.ListCertificates()
	if len(certs) != 1 || certs[0].Name != "Wild" {
		t.Errorf("certificates: %+v", certs)
	}
	snippets, _ := dst.ListSets(models.KindSnippets)
	extra := snippets[slices.IndexFunc(snippets, func(s models.Set) bool { return s.Name == "extra" })]
	if !extra.ApplyAll || extra.BadgeText != "X" || extra.BadgeDotColor != "red" {
		t.Errorf("snippet: %+v", extra)
	}
	plugins, _ := dst.ListPlugins()
	if p := plugins[pluginKey]; !p.Enabled || p.Settings["a"] != "b" {
		t.Errorf("plugin: %+v", p)
	}

	proxies, _ := dst.ListProxyHosts()
	if len(proxies) != 1 || proxies[0].Domains != "app.example.com" {
		t.Fatalf("proxy hosts: %+v", proxies)
	}
	p := proxies[0]
	headers, _ := dst.ListSets(models.KindHeaderSets)
	if p.CertificateID != certs[0].ID || !slices.Equal(p.AccessRuleIDs, []int64{rules[0].ID}) ||
		!slices.Equal(p.HeaderSetIDs, []int64{headers[0].ID}) || !slices.Equal(p.ExcludedSnippetIDs, []int64{extra.ID}) ||
		!slices.Equal(p.Plugins, []string{pluginKey}) || p.SessionHours != 8 || p.SessionRemember != models.RememberOff ||
		p.Badge.BadgeIcon != "star" || p.Badge.BadgeDotColor != "yellow" || p.Badge.BadgeText != "Fav" {
		t.Errorf("links: %+v", p.HostLinks)
	}
	files, _ := dst.ListFileHosts()
	if len(files) != 1 || files[0].Template != "gallery" || files[0].SortBy != "name" {
		t.Errorf("file hosts: %+v", files)
	}
	redirects, _ := dst.ListRedirectHosts()
	if len(redirects) != 1 {
		t.Errorf("redirects: %+v", redirects)
	}
}

func TestMergeKeepsOtherItems(t *testing.T) {
	src := newStore(t)
	seed(t, src)
	b := roundTrip(t, src)

	dst := newStore(t)
	me := models.User{Email: "admin@example.com", PasswordHash: "my-hash", IsAdmin: true}
	must(t, dst.SaveUser(&me))
	must(t, dst.SaveProxyHost(&models.ProxyHost{Domains: "keep.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "x:1"}))
	must(t, dst.SaveProxyHost(&models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "old:1"}))

	must(t, dst.InTx(func(tx *models.Store) error {
		_, err := export.Apply(tx, b, caddy.ImportMerge, me.ID)
		return err
	}))
	proxies, _ := dst.ListProxyHosts()
	if len(proxies) != 2 {
		t.Fatalf("proxy hosts: %+v", proxies)
	}
	for _, p := range proxies {
		if p.Domains == "app.example.com" && p.Destination != "10.0.0.1:80" {
			t.Errorf("existing host not updated: %+v", p)
		}
	}
	if u, _ := dst.GetUser(me.ID); u.PasswordHash != "my-hash" || !u.IsAdmin || u.Name != "Admin" {
		t.Errorf("current user: %+v", u)
	}
	// Merging the same bundle twice changes nothing.
	must(t, dst.InTx(func(tx *models.Store) error {
		_, err := export.Apply(tx, b, caddy.ImportMerge, me.ID)
		return err
	}))
	if again, _ := dst.ListProxyHosts(); len(again) != 2 {
		t.Errorf("second merge: %+v", again)
	}
}

func TestUnknownReferencesWarn(t *testing.T) {
	b := export.Bundle{
		Version: export.Version,
		Plugins: []export.Plugin{{Key: "no-such-plugin", Enabled: true}},
		ProxyHosts: []export.ProxyHost{{Domains: "a.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "x:1",
			Links: export.Links{Snippets: []string{"missing"}, Certificate: "nope"}}},
	}
	dst := newStore(t)
	me := models.User{Email: "me@example.com", PasswordHash: "h", IsAdmin: true}
	must(t, dst.SaveUser(&me))
	var stats export.Stats
	must(t, dst.InTx(func(tx *models.Store) error {
		var err error
		stats, err = export.Apply(tx, b, caddy.ImportMerge, me.ID)
		return err
	}))
	if len(stats.Warnings) != 3 || stats.ProxyHosts != 1 {
		t.Errorf("stats: %+v", stats)
	}
}

// Exports of older versions hold can_login, which no longer has a meaning.
func TestImportIgnoresCanLogin(t *testing.T) {
	b, err := export.Parse(strings.NewReader(`{"version":1,"users":[{"email":"bob@example.com","password_hash":"h","can_login":true}]}`))
	must(t, err)
	dst := newStore(t)
	me := models.User{Email: "me@example.com", PasswordHash: "h", IsAdmin: true}
	must(t, dst.SaveUser(&me))
	must(t, dst.InTx(func(tx *models.Store) error {
		_, err := export.Apply(tx, b, caddy.ImportMerge, me.ID)
		return err
	}))
	if u, err := dst.GetUserByEmail("bob@example.com"); err != nil || u.IsAdmin {
		t.Errorf("imported user: %+v %v", u, err)
	}
}

// Before version 2 a DNS plugin always applied to all hosts.
func TestImportDNSPluginScope(t *testing.T) {
	for version, want := range map[string]bool{"1": true, "2": false} {
		b, err := export.Parse(strings.NewReader(`{"version":` + version + `,"plugins":[{"key":"transip","enabled":true},{"key":"crowdsec","enabled":true}]}`))
		must(t, err)
		dst := newStore(t)
		me := models.User{Email: "me@example.com", PasswordHash: "h", IsAdmin: true}
		must(t, dst.SaveUser(&me))
		must(t, dst.InTx(func(tx *models.Store) error {
			_, err := export.Apply(tx, b, caddy.ImportMerge, me.ID)
			return err
		}))
		ps, err := dst.ListPlugins()
		must(t, err)
		if ps["transip"].ApplyAll != want || ps["crowdsec"].ApplyAll {
			t.Errorf("version %s: %+v", version, ps)
		}
	}
}

func TestReplaceNeedsAdmin(t *testing.T) {
	b := export.Bundle{Version: export.Version, Users: []export.User{{Email: "x@example.com", PasswordHash: "h"}}}
	dst := newStore(t)
	must(t, dst.SaveUser(&models.User{Email: "admin@example.com", PasswordHash: "h", IsAdmin: true}))
	err := dst.InTx(func(tx *models.Store) error {
		_, err := export.Apply(tx, b, caddy.ImportReplace, 0)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "administrator") {
		t.Fatalf("got %v", err)
	}
	if n, _ := dst.CountAdmins(); n != 1 {
		t.Error("failed import was not rolled back")
	}
}

func TestParseRejects(t *testing.T) {
	for name, raw := range map[string]string{
		"not json":      `{`,
		"no version":    `{"proxy_hosts":[]}`,
		"newer version": `{"version":99}`,
		"duplicate set": `{"version":1,"header_sets":[{"name":"a","body":""}],"snippets":[{"name":"a","body":""}]}`,
		"bad set name":  `{"version":1,"snippets":[{"name":"a b","body":""}]}`,
		"bad folder":    `{"version":1,"file_hosts":[{"domains":"f.example.com","scheme":"auto","folder":"../etc"}]}`,
		"no user email": `{"version":1,"users":[{"password_hash":"h"}]}`,
		"no cert key":   `{"version":3,"certificates":[{"name":"c","cert_pem":"x"}]}`,
		"bad auth mode": `{"version":1,"access_rules":[{"name":"r","auth_mode":"magic","satisfy":"all"}]}`,
		"duplicate host": `{"version":1,"proxy_hosts":[{"domains":"a.example.com,b.example.com","scheme":"auto","upstream_scheme":"http","destination":"x:1"},
			{"domains":"b.example.com a.example.com","scheme":"auto","upstream_scheme":"http","destination":"x:2"}]}`,
		"bad separator type":    `{"version":1,"separators":[{"host_type":"stream","position":1,"label":"x"}]}`,
		"empty separator label": `{"version":1,"separators":[{"host_type":"proxy","position":1,"label":" "}]}`,
	} {
		if _, err := export.Parse(strings.NewReader(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
