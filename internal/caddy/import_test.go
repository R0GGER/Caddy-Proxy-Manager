package caddy

import (
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/db"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

func TestParseCaddyfileHostsGolden(t *testing.T) {
	in := baseInput()
	in.Settings.GlobalExtra = "servers {\n\ttrusted_proxies static private_ranges\n}"
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "app.example.com, www.app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "192.168.1.213:3003", Enabled: true,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{1}, SnippetIDs: []int64{1}}},
		{ID: 2, Domains: "secure.example.com", Scheme: "https", UpstreamScheme: "https_insecure", Destination: "10.0.0.5:8443", Enabled: true,
			ExtraConfig: "basic_auth {\n\tadmin $2a$14$hash\n}"},
		{ID: 3, Domains: "plain.lan", Scheme: "http", UpstreamScheme: "https", Destination: "10.0.0.6:443", Enabled: true,
			HostLinks: models.HostLinks{SnippetIDs: []int64{2}}},
	}
	in.RedirectHosts = []models.RedirectHost{
		{ID: 1, Domains: "old.example.com", Scheme: "auto", ForwardScheme: "https", Target: "new.example.com/", StatusCode: 301, PreservePath: true, Enabled: true},
		{ID: 2, Domains: "temp.example.com", Scheme: "auto", ForwardScheme: "auto", Target: "other.example.com", StatusCode: 302, Enabled: true,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{2}}},
		{ID: 3, Domains: "down.example.com", Scheme: "auto", StatusCode: 503, Enabled: true},
		{ID: 4, Domains: "full.example.com", Scheme: "https", Target: "http://legacy.lan:8080", StatusCode: 308, Enabled: true},
	}

	src, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseCaddyfile(src)
	if err != nil {
		t.Fatal(err)
	}

	if parsed.Global == nil || parsed.Global.ACMEEmail != "me@example.com" || parsed.Global.AdminListen != "0.0.0.0:2019" {
		t.Fatalf("global: %+v", parsed.Global)
	}
	if !strings.Contains(parsed.Global.GlobalExtra, "trusted_proxies") {
		t.Fatalf("global extra: %q", parsed.Global.GlobalExtra)
	}

	if len(parsed.HeaderSets) != 2 {
		t.Fatalf("headers: %d", len(parsed.HeaderSets))
	}
	byHeader := map[string]models.Set{}
	for _, st := range parsed.HeaderSets {
		byHeader[st.Name] = st
	}
	if !strings.Contains(byHeader["sec_headers"].Body, "X-Frame-Options") {
		t.Fatalf("sec_headers body: %q", byHeader["sec_headers"].Body)
	}

	if len(parsed.Snippets) != 2 {
		t.Fatalf("snippets: %+v", parsed.Snippets)
	}
	bySnip := map[string]models.Set{}
	for _, st := range parsed.Snippets {
		bySnip[st.Name] = st
	}
	if !bySnip["logging"].ApplyAll {
		t.Fatal("logging should be ApplyAll")
	}
	if bySnip["compression"].ApplyAll {
		t.Fatal("compression should not be ApplyAll")
	}

	if len(parsed.ProxyHosts) != 3 {
		t.Fatalf("proxies: %d", len(parsed.ProxyHosts))
	}
	p0 := parsed.ProxyHosts[0]
	if p0.Domains != "app.example.com, www.app.example.com" || p0.Destination != "192.168.1.213:3003" {
		t.Fatalf("proxy0: %+v", p0)
	}
	if !containsAll(p0.ImportNames, "sec_headers", "compression") {
		t.Fatalf("proxy0 imports: %v", p0.ImportNames)
	}
	p1 := parsed.ProxyHosts[1]
	if p1.Scheme != "https" || p1.UpstreamScheme != "https_insecure" || p1.Destination != "10.0.0.5:8443" {
		t.Fatalf("proxy1: %+v", p1)
	}
	if !strings.Contains(p1.ExtraConfig, "basic_auth") {
		t.Fatalf("extra: %q", p1.ExtraConfig)
	}

	if len(parsed.RedirectHosts) != 4 {
		t.Fatalf("redirects: %d", len(parsed.RedirectHosts))
	}
	r0 := parsed.RedirectHosts[0]
	if r0.Target != "new.example.com" || !r0.PreservePath || r0.StatusCode != 301 || r0.ForwardScheme != "https" {
		t.Fatalf("redir0: %+v", r0)
	}
	r1 := parsed.RedirectHosts[1]
	if r1.ForwardScheme != "auto" || r1.Target != "other.example.com" || r1.StatusCode != 302 {
		t.Fatalf("redir1: %+v", r1)
	}
	if !containsAll(r1.ImportNames, "cors") {
		t.Fatalf("redir1 imports: %v", r1.ImportNames)
	}
	r2 := parsed.RedirectHosts[2]
	if r2.StatusCode != 503 {
		t.Fatalf("redir2: %+v", r2)
	}
	r3 := parsed.RedirectHosts[3]
	if r3.Scheme != "https" || r3.StatusCode != 308 {
		t.Fatalf("redir3: %+v", r3)
	}
	if r3.Target != "legacy.lan:8080" && r3.Target != "http://legacy.lan:8080" {
		t.Fatalf("redir3 target: %q", r3.Target)
	}
}

func TestParseSnippetDescription(t *testing.T) {
	src := "# DSM Mobile\n# naar desktopweergave\n(dsm_force_desktop) {\n\trewrite * ?forceDesktop=desktop\n}\n\n# losse notitie\n\n(compression) {\n\tencode zstd gzip\n}\n# Beveiliging\n(sec) {\n\theader -Server\n}"
	parsed, err := ParseCaddyfile(src)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, st := range append(parsed.Snippets, parsed.HeaderSets...) {
		got[st.Name] = st.Description
	}
	want := map[string]string{"dsm_force_desktop": "DSM Mobile naar desktopweergave", "compression": "", "sec": "Beveiliging"}
	for name, d := range want {
		if got[name] != d {
			t.Errorf("%s: description %q, want %q", name, got[name], d)
		}
	}
}

func TestParseCaddyfileErrors(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		want   string
		wantNL string
	}{
		{"empty", "", "empty", "leeg"},
		{"ambiguous", "a.example.com {\n\treverse_proxy 1.2.3.4:80\n\tredir https://x 301\n}", "both reverse_proxy", "zowel"},
		{"neither", "a.example.com {\n\tlog\n}", "no reverse_proxy", "geen reverse_proxy"},
		{"dup snippet", "(a) {\n\tlog\n}\n(a) {\n\theader -Server\n}", "duplicate", "dubbele"},
		{"multi site redir", "a.example.com {\n\tredir https://x 301\n\tredir https://y 302\n}", "multiple redir", "meerdere redir"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseCaddyfile(tc.src)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.want) {
				t.Fatalf("got %v, want containing %q", err, tc.want)
			}
			if nl := i18n.Localize("nl", err); !strings.Contains(strings.ToLower(nl), tc.wantNL) {
				t.Fatalf("Dutch: got %q, want containing %q", nl, tc.wantNL)
			}
		})
	}
}

func TestParseProxyWithPathRedirs(t *testing.T) {
	src := `auth.example.com {
	redir /favicon.ico https://cdn.example.com/favicon.ico 302
	redir /favicon.svg https://cdn.example.com/favicon.png 302
	redir /apple-touch-icon.png https://cdn.example.com/favicon.png 302
	reverse_proxy 192.168.1.211:3000
}

other.example.com {
	reverse_proxy 10.0.0.1:80
}
`
	parsed, err := ParseCaddyfile(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.ProxyHosts) != 2 || len(parsed.RedirectHosts) != 0 {
		t.Fatalf("want 2 proxies 0 redirects, got %d / %d", len(parsed.ProxyHosts), len(parsed.RedirectHosts))
	}
	var p *ParsedProxy
	for i := range parsed.ProxyHosts {
		if parsed.ProxyHosts[i].Domains == "auth.example.com" {
			p = &parsed.ProxyHosts[i]
			break
		}
	}
	if p == nil || p.Destination != "192.168.1.211:3000" {
		t.Fatalf("proxy: %+v", p)
	}
	for _, want := range []string{
		"redir /favicon.ico https://cdn.example.com/favicon.ico 302",
		"redir /favicon.svg https://cdn.example.com/favicon.png 302",
		"redir /apple-touch-icon.png https://cdn.example.com/favicon.png 302",
	} {
		if !strings.Contains(p.ExtraConfig, want) {
			t.Fatalf("extra missing %q in %q", want, p.ExtraConfig)
		}
	}
}

func TestRedirHasMatcher(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"redir https://example.com", false},
		{"redir https://example.com 301", false},
		{"redir https://example.com permanent", false},
		{"redir /about-us /about", true},
		{"redir /favicon.ico https://cdn.example.com/f.ico 302", true},
		{"redir @old https://example.com 301", true},
	}
	for _, tc := range cases {
		got := redirHasMatcher(directiveTokens(tc.line))
		if got != tc.want {
			t.Fatalf("%q: got %v want %v", tc.line, got, tc.want)
		}
	}
}

func TestApplyImportReplaceAndMerge(t *testing.T) {
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "cpm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	store := models.NewStore(sqlDB)

	src := `{
	admin 0.0.0.0:2019
	email import@example.com
}

(sec_headers) {
	header {
		X-Test "1"
	}
}

(compression) {
	encode zstd gzip
}

app.example.com {
	import sec_headers
	import compression
	reverse_proxy 10.0.0.1:3000
}

old.example.com {
	redir https://new.example.com{uri} 301
}
`
	parsed, err := ParseCaddyfile(src)
	if err != nil {
		t.Fatal(err)
	}

	var stats ImportStats
	err = store.InTx(func(tx *models.Store) error {
		var e error
		stats, e = ApplyImport(tx, parsed, ImportReplace)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Proxies != 1 || stats.Redirects != 1 || stats.Headers != 1 || stats.Snippets != 1 {
		t.Fatalf("stats: %+v", stats)
	}

	headers, _ := store.ListSets(models.KindHeaderSets)
	snippets, _ := store.ListSets(models.KindSnippets)
	proxies, _ := store.ListProxyHosts()
	redirects, _ := store.ListRedirectHosts()
	st, _ := store.GetSettings()
	if len(headers) != 1 || headers[0].Name != "sec_headers" || !strings.Contains(headers[0].Body, "X-Test") {
		t.Fatalf("headers after replace: %+v", headers)
	}
	if len(snippets) != 1 || snippets[0].Name != "compression" {
		t.Fatalf("snippets: %+v", snippets)
	}
	if len(proxies) != 1 || proxies[0].Destination != "10.0.0.1:3000" {
		t.Fatalf("proxies: %+v", proxies)
	}
	if len(redirects) != 1 || redirects[0].Domains != "old.example.com" {
		t.Fatalf("redirects: %+v", redirects)
	}
	if st.ACMEEmail != "import@example.com" {
		t.Fatalf("email: %q", st.ACMEEmail)
	}

	// Merge updates destination for same domains and adds a new host.
	mergeSrc := `app.example.com {
	reverse_proxy 10.0.0.2:4000
}

extra.example.com {
	reverse_proxy 10.0.0.3:80
}
`
	parsed, err = ParseCaddyfile(mergeSrc)
	if err != nil {
		t.Fatal(err)
	}
	err = store.InTx(func(tx *models.Store) error {
		_, e := ApplyImport(tx, parsed, ImportMerge)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	proxies, _ = store.ListProxyHosts()
	if len(proxies) != 2 {
		t.Fatalf("want 2 proxies after merge, got %+v", proxies)
	}
	byDom := map[string]models.ProxyHost{}
	for _, h := range proxies {
		byDom[h.Domains] = h
	}
	if byDom["app.example.com"].Destination != "10.0.0.2:4000" {
		t.Fatalf("app not updated: %+v", byDom["app.example.com"])
	}
	if byDom["extra.example.com"].Destination != "10.0.0.3:80" {
		t.Fatalf("extra missing: %+v", byDom)
	}
	// Redirect from replace should still exist.
	redirects, _ = store.ListRedirectHosts()
	if len(redirects) != 1 {
		t.Fatalf("redirect should remain after merge: %+v", redirects)
	}
}

func containsAll(have []string, want ...string) bool {
	set := map[string]bool{}
	for _, h := range have {
		set[h] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}
