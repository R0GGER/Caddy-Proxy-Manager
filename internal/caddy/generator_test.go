package caddy

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

var update = flag.Bool("update", false, "update golden files")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".caddyfile")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s mismatch\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func baseInput() Input {
	return Input{
		Settings: models.Settings{AdminListen: "0.0.0.0:2019", ACMEEmail: "me@example.com",
			ErrorPage404: "<h1>Niet gevonden</h1>", ErrorPage503: "<style>\n\tp { margin: 0 }\n</style>\n\n<p>{host} is uit</p>"},
		HeaderSets: []models.Set{
			{ID: 1, Name: "sec_headers", Body: "header {\n\tX-Frame-Options \"SAMEORIGIN\"\n\t-Server\n}"},
			{ID: 2, Name: "cors", Body: "header Access-Control-Allow-Origin *"},
		},
		Snippets: []models.Set{
			{ID: 1, Name: "compression", Body: "encode zstd gzip"},
			{ID: 2, Name: "logging", Body: "log", ApplyAll: true},
		},
		Plugins: map[string]models.Plugin{},
	}
}

func TestGenerateHosts(t *testing.T) {
	in := baseInput()
	in.Settings.GlobalExtra = "servers {\n\ttrusted_proxies static private_ranges\n}"
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "app.example.com, www.app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "192.168.1.213:3003", Enabled: true,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{1}, SnippetIDs: []int64{1}}},
		{ID: 2, Domains: "secure.example.com", Scheme: "https", UpstreamScheme: "https_insecure", Destination: "10.0.0.5:8443", Enabled: true,
			ExtraConfig: "basic_auth {\n\tadmin $2a$14$hash\n}"},
		{ID: 3, Domains: "plain.lan", Scheme: "http", UpstreamScheme: "https", Destination: "10.0.0.6:443", Enabled: true,
			HostLinks: models.HostLinks{SnippetIDs: []int64{2}}},
		{ID: 4, Domains: "disabled.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.7:80", Enabled: false},
	}
	in.RedirectHosts = []models.RedirectHost{
		{ID: 1, Domains: "old.example.com", Scheme: "auto", ForwardScheme: "https", Target: "new.example.com/", StatusCode: 301, PreservePath: true, Enabled: true},
		{ID: 2, Domains: "temp.example.com", Scheme: "auto", ForwardScheme: "auto", Target: "other.example.com", StatusCode: 302, Enabled: true,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{2}}},
		{ID: 3, Domains: "down.example.com", Scheme: "auto", StatusCode: 503, Enabled: true},
		{ID: 4, Domains: "full.example.com", Scheme: "https", Target: "http://legacy.lan:8080", StatusCode: 308, Enabled: true},
		{ID: 5, Domains: "paused.example.com", Scheme: "https", StatusCode: 301, Target: "x.example.com", Enabled: false,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{1}}},
		{ID: 6, Domains: "App.example.com", Scheme: "auto", Target: "x.example.com", StatusCode: 301, Enabled: false},
	}

	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "hosts", got)
}

func TestGenerateFileHosts(t *testing.T) {
	in := baseInput()
	in.FileHosts = []models.FileHost{
		{ID: 1, Domains: "files.example.com", Scheme: "auto", Folder: "files.example.com", Browse: true, Enabled: true,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{2}}},
		{ID: 2, Domains: "static.example.com", Scheme: "https", Folder: "site", Enabled: true},
		{ID: 3, Domains: "off.example.com", Scheme: "auto", Folder: "off", Browse: true, Enabled: false},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"files.example.com {\n\timport logging\n\timport cors\n\troot * /file_server/files.example.com\n" +
			"\theader >Content-Security-Policy \"default-src 'none';\" \"default-src 'none'; connect-src 'self';\"\n" +
			"\thandle_path /.cpm/* {\n\t\troot * /file_server/.cpm-assets\n\t\tfile_server\n\t}\n" +
			"\tfile_server {\n\t\tbrowse /file_server/.cpm-assets/listing.html\n\t}\n}\n",
		"https://static.example.com {\n\timport logging\n\troot * /file_server/site\n\tfile_server\n}\n",
		"off.example.com {\n\timport " + DisabledSnippet + "\n}\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing block:\n%s\n--- got ---\n%s", want, got)
		}
	}

	in.Settings.FileServerRoot = `D:\Web Files\`
	got, _ = Generate(in)
	if !strings.Contains(got, "\troot * \"D:/Web Files/site\"\n") {
		t.Errorf("custom root not used or not quoted:\n%s", got)
	}
}

const (
	listing = "/file_server/.cpm-assets/listing.html"
	assets  = "header >Content-Security-Policy \"default-src 'none';\" \"default-src 'none'; connect-src 'self';\"\n" +
		"handle_path /.cpm/* {\n\troot * /file_server/.cpm-assets\n\tfile_server\n}\n"
)

func TestFileServerOptions(t *testing.T) {
	st := models.Settings{}
	h := models.FileHost{Folder: "f", Browse: true, FileHostOptions: models.FileHostOptions{
		Hide: ".git\n*.env", IndexFiles: "index.html home.html", DisableCanonicalURIs: true, RevealSymlinks: true,
		SortBy: "time", SortOrder: "desc", FileLimit: 5000, Layout: "grid", PageLimit: 100,
	}}
	want := "root * /file_server/f\n" + assets +
		"@cpm_browse_defaults {\n\tpath */\n\texpression {query} == \"\"\n}\n" +
		"rewrite @cpm_browse_defaults ?layout=grid&limit=100\n" +
		"file_server {\n\thide .git *.env\n\tindex index.html home.html\n\tdisable_canonical_uris\n" +
		"\tbrowse /file_server/.cpm-assets/listing.html {\n\t\treveal_symlinks\n\t\tsort time desc\n\t\tfile_limit 5000\n\t}\n}"
	if got := strings.Join(fileServer(st, h), "\n"); got != want {
		t.Errorf("all options:\n%s\n--- want ---\n%s", got, want)
	}

	// Browse off: the listing options and defaults are left out.
	h.Browse = false
	want = "root * /file_server/f\n" +
		"file_server {\n\thide .git *.env\n\tindex index.html home.html\n\tdisable_canonical_uris\n}"
	if got := strings.Join(fileServer(st, h), "\n"); got != want {
		t.Errorf("browse off:\n%s\n--- want ---\n%s", got, want)
	}

	// Only general options with browse on: a browse line with just the template.
	h = models.FileHost{Folder: "f", Browse: true, FileHostOptions: models.FileHostOptions{Hide: "secret"}}
	if got := strings.Join(fileServer(st, h), "\n"); got != "root * /file_server/f\n"+assets+"file_server {\n\thide secret\n\tbrowse "+listing+"\n}" {
		t.Errorf("hide only:\n%s", got)
	}

	// A sort order without a field sorts by name.
	h.FileHostOptions = models.FileHostOptions{SortOrder: "desc"}
	if got := strings.Join(fileServer(st, h), "\n"); got != "root * /file_server/f\n"+assets+"file_server {\n\tbrowse "+listing+" {\n\t\tsort name desc\n\t}\n}" {
		t.Errorf("order only:\n%s", got)
	}

	// Only listing defaults: the template still needs the block form.
	h.FileHostOptions = models.FileHostOptions{Layout: "list"}
	got := fileServer(st, h)
	if got[len(got)-1] != "file_server {\n\tbrowse "+listing+"\n}" || !strings.Contains(strings.Join(got, "\n"), "rewrite @cpm_browse_defaults ?layout=list") {
		t.Errorf("layout only:\n%s", strings.Join(got, "\n"))
	}
}

func TestFileServerTemplates(t *testing.T) {
	st := models.Settings{}
	h := models.FileHost{Folder: "photos", Browse: true, FileHostOptions: models.FileHostOptions{Template: "gallery"}}
	want := "root * /file_server/photos\n" +
		"header Vary Accept\n" + assets +
		"@cpm_template {\n\theader Accept *text/html*\n\tpath */\n\tnot file {path}index.html {path}index.txt\n}\n" +
		"handle @cpm_template {\n\troot * /file_server/.cpm-assets\n\trewrite * /gallery.html\n\tfile_server\n}\n" +
		"handle {\n\tfile_server {\n\t\tbrowse " + listing + "\n\t}\n}"
	if got := strings.Join(fileServer(st, h), "\n"); got != want {
		t.Errorf("gallery:\n%s\n--- want ---\n%s", got, want)
	}

	// A template that no longer exists falls back to Caddy's listing.
	h.Template = "video"
	if got := strings.Join(fileServer(st, h), "\n"); got != "root * /file_server/photos\n"+assets+"file_server {\n\tbrowse "+listing+"\n}" {
		t.Errorf("unknown template:\n%s", got)
	}

	// The wiki also renders .md pages; configured index files replace the
	// defaults; browse defaults stay outside the fallback handle.
	h.FileHostOptions = models.FileHostOptions{Template: "wiki", IndexFiles: "home.html", Layout: "list", Hide: "secret"}
	got := strings.Join(fileServer(st, h), "\n")
	for _, want := range []string{
		"\tpath */ *.md *.markdown\n\tnot file {path}home.html\n}",
		"rewrite * /wiki.html",
		"rewrite @cpm_browse_defaults ?layout=list\nhandle {\n\tfile_server {\n\t\thide secret\n\t\tindex home.html\n\t\tbrowse " + listing + "\n\t}\n}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("wiki: missing\n%s\n--- got ---\n%s", want, got)
		}
	}

	// Templates need the JSON listing, so browse off ignores them.
	h = models.FileHost{Folder: "f", FileHostOptions: models.FileHostOptions{Template: "gallery"}}
	if got := strings.Join(fileServer(st, h), "\n"); got != "root * /file_server/f\nfile_server" {
		t.Errorf("browse off:\n%s", got)
	}

	// A root with spaces is quoted in the asset paths too.
	st.FileServerRoot = `D:\Web Files`
	h = models.FileHost{Folder: "f", Browse: true, FileHostOptions: models.FileHostOptions{Template: "wiki"}}
	if got := strings.Join(fileServer(st, h), "\n"); !strings.Contains(got, "\troot * \"D:/Web Files/.cpm-assets\"\n") {
		t.Errorf("quoted root:\n%s", got)
	}
}

func TestGeneratePlugins(t *testing.T) {
	in := baseInput()
	in.Settings.CloudflareAPIToken = "cf-token"
	in.Plugins = map[string]models.Plugin{
		"cloudflare": {Key: "cloudflare", Enabled: true, ApplyAll: true},
		"crowdsec":   {Key: "crowdsec", Enabled: true, Settings: map[string]string{"api_key": "secret key"}},
		"rate_limit": {Key: "rate_limit", Enabled: true, Settings: map[string]string{"events": "20", "window": "10s"}},
	}
	in.ProxyHosts = []models.ProxyHost{
		{ID: 7, Domains: "*.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true,
			HostLinks: models.HostLinks{Plugins: []string{"crowdsec", "rate_limit"}}},
	}
	in.RedirectHosts = []models.RedirectHost{
		{ID: 2, Domains: "r.example.com", Scheme: "auto", ForwardScheme: "https", Target: "example.com", StatusCode: 301, Enabled: true,
			HostLinks: models.HostLinks{Plugins: []string{"crowdsec"}}},
	}

	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "plugins", got)

	// Per-host toggles are ignored when the plugin is disabled globally.
	in.Plugins["crowdsec"] = models.Plugin{Key: "crowdsec", Enabled: false}
	got, err = Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "crowdsec") {
		t.Errorf("disabled plugin rendered:\n%s", got)
	}
}

func TestGeneratePluginApplyAll(t *testing.T) {
	in := baseInput()
	in.Plugins = map[string]models.Plugin{
		"crowdsec": {Key: "crowdsec", Enabled: true, ApplyAll: true, Settings: map[string]string{"api_key": "k"}},
	}
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "a.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true},
	}
	in.RedirectHosts = []models.RedirectHost{
		{ID: 2, Domains: "b.example.com", Scheme: "auto", ForwardScheme: "https", Target: "example.com", StatusCode: 301, Enabled: true},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "a.example.com") || !strings.Contains(got, "b.example.com") {
		t.Fatalf("hosts missing:\n%s", got)
	}
	if strings.Count(got, "\tcrowdsec\n") < 2 {
		t.Errorf("ApplyAll should put crowdsec on every host:\n%s", got)
	}

	in.RedirectHosts[0].ExcludedPlugins = []string{"crowdsec"}
	got, err = Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "\tcrowdsec\n") != 1 {
		t.Errorf("excluded host should not get crowdsec:\n%s", got)
	}
}

func TestGenerateApplyAllExclusion(t *testing.T) {
	in := baseInput()
	in.HeaderSets[0].ApplyAll = true
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "a.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true},
		{ID: 2, Domains: "b.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true,
			HostLinks: models.HostLinks{HeaderSetIDs: []int64{1}, ExcludedHeaderSetIDs: []int64{1}, ExcludedSnippetIDs: []int64{2}}},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"a.example.com {\n\timport sec_headers\n\timport logging\n\treverse_proxy app:80\n}\n",
		"b.example.com {\n\treverse_proxy app:80\n}\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing block:\n%s\n--- got ---\n%s", want, got)
		}
	}
}

func TestGenerateDryRun(t *testing.T) {
	in := baseInput()
	in.Settings.CloudflareAPIToken = "cf-token"
	in.Plugins = map[string]models.Plugin{"cloudflare": {Key: "cloudflare", Enabled: true, ApplyAll: true}}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "local_certs") || !strings.Contains(got, "acme_dns cloudflare") {
		t.Fatalf("dry-run off:\n%s", got)
	}

	in.Settings.DryRun = true
	got, err = Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "\tlocal_certs\n") || strings.Contains(got, "acme_dns") {
		t.Errorf("dry-run on:\n%s", got)
	}

	parsed, err := ParseCaddyfile(got)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Global == nil || !parsed.Global.DryRun || strings.Contains(parsed.Global.GlobalExtra, "local_certs") {
		t.Errorf("import of local_certs: %+v", parsed.Global)
	}
}

func TestGenerateExtraPlugins(t *testing.T) {
	in := baseInput()
	in.Plugins = map[string]models.Plugin{
		"duckdns":       {Key: "duckdns", Enabled: true, ApplyAll: true, Settings: map[string]string{"api_token": "dt"}},
		"dynamic_dns":   {Key: "dynamic_dns", Enabled: true, Settings: map[string]string{"provider": "duckdns", "domains": "me.duckdns.org; example.com @ www"}},
		"cloudflare_ip": {Key: "cloudflare_ip", Enabled: true},
		"geoip":         {Key: "geoip", Enabled: true, Settings: map[string]string{"db_path": "/geo/country.mmdb", "allow_countries": "nl, be"}},
		"cache":         {Key: "cache", Enabled: true},
		"defender":      {Key: "defender", Enabled: true},
		"spamhaus":      {Key: "spamhaus", Enabled: true},
	}
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "a.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true,
			HostLinks: models.HostLinks{Plugins: []string{"geoip", "cache", "defender", "spamhaus"}}},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"acme_dns duckdns dt",
		"provider duckdns dt",
		"\t\t\tme.duckdns.org @\n\t\t\texample.com @ www\n",
		"trusted_proxies cloudflare {",
		"trusted_proxies_strict",
		"cache {\n\t\tttl 120s\n\t\totter\n\t}",
		"db_path /geo/country.mmdb",
		"allow_countries NL BE",
		"respond @cpm_geo_blocked 403",
		"defender block {\n\t\tranges aws azurepubliccloud deepseek gcloud githubcopilot openai\n\t}",
		"@cpm_spamhaus_1 {\n\t\tspamhaus_drop https://www.spamhaus.org/drop/drop_v4.json {\n\t\t\trefresh_interval 24h\n\t\t}\n\t}",
		"abort @cpm_spamhaus_1",
		"spamhaus_drop https://www.spamhaus.org/drop/drop_v6.json {",
		"abort @cpm_spamhaus_2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	in.Plugins["spamhaus"] = models.Plugin{Key: "spamhaus", Enabled: true, Settings: map[string]string{"drop_v4_enabled": "off"}}
	got, err = Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "drop_v4.json") || !strings.Contains(got, "@cpm_spamhaus_1 {\n\t\tspamhaus_drop https://www.spamhaus.org/drop/drop_v6.json") {
		t.Errorf("expected only the IPv6 list in:\n%s", got)
	}
	in.Plugins["spamhaus"] = models.Plugin{Key: "spamhaus", Enabled: true, Settings: map[string]string{"drop_v4_enabled": "off", "drop_v6_enabled": "off"}}
	if _, err := Generate(in); err == nil {
		t.Error("expected an error when no Spamhaus list is ticked")
	}
	delete(in.Plugins, "spamhaus")

	in.Plugins["hetzner"] = models.Plugin{Key: "hetzner", Enabled: true, ApplyAll: true, Settings: map[string]string{"api_token": "h"}}
	if _, err := Generate(in); err == nil || !strings.Contains(err.Error(), "two DNS plugins") {
		t.Errorf("expected two DNS plugins error, got %v", err)
	}
}

func TestGenerateNewPlugins(t *testing.T) {
	in := baseInput()
	in.Plugins = map[string]models.Plugin{
		"ovh": {Key: "ovh", Enabled: true, ApplyAll: true, Settings: map[string]string{
			"application_key": "ak", "application_secret": "as", "consumer_key": "ck"}},
		"dynamic_dns": {Key: "dynamic_dns", Enabled: true, Settings: map[string]string{"provider": "ovh", "domains": "example.com"}},
		"coraza":      {Key: "coraza", Enabled: true, Settings: map[string]string{"rule_engine": "DetectionOnly"}},
		"fail2ban":    {Key: "fail2ban", Enabled: true},
		"webdav":      {Key: "webdav", Enabled: true, Settings: map[string]string{"root": "/srv/dav/{host}", "prefix": "/dav/"}},
	}
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "a.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true,
			HostLinks: models.HostLinks{Plugins: []string{"coraza", "fail2ban", "webdav"}}},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"acme_dns ovh {\n\t\tendpoint ovh-eu\n\t\tapplication_key ak\n\t\tapplication_secret as\n\t\tconsumer_key ck\n\t}",
		"provider ovh {\n\t\t\tendpoint ovh-eu",
		"order coraza_waf first",
		"coraza_waf {\n\t\tload_owasp_crs\n\t\tdirectives `\n\t\t\tInclude @coraza.conf-recommended\n\t\t\tInclude @crs-setup.conf.example\n\t\t\tInclude @owasp_crs/*.conf\n\t\t\tSecRuleEngine DetectionOnly\n\t\t`\n\t}",
		"@cpm_fail2ban {\n\t\tfail2ban /file_server/.cpm-plugins/fail2ban/banned-ips\n\t}",
		"abort @cpm_fail2ban",
		"route /dav/* {\n\t\twebdav {\n\t\t\troot \"/srv/dav/{host}\"\n\t\t\tprefix /dav\n\t\t}\n\t}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	in.Plugins["coraza"] = models.Plugin{Key: "coraza", Enabled: true, Settings: map[string]string{"owasp_crs_enabled": "off"}}
	if got, err = Generate(in); err != nil || strings.Contains(got, "@owasp_crs") || !strings.Contains(got, "SecRuleEngine On") {
		t.Errorf("CRS off (err %v):\n%s", err, got)
	}

	in.Plugins["ovh"] = models.Plugin{Key: "ovh", Enabled: true}
	if _, err := Generate(in); err == nil {
		t.Error("expected an error for OVH without keys")
	}
	in.Plugins = map[string]models.Plugin{
		"route53": {Key: "route53", Enabled: true, Settings: map[string]string{"access_key_id": "AKI"}},
	}
	if _, err := Generate(in); err == nil {
		t.Error("expected an error for Route 53 with only an access key ID")
	}
	in.Plugins["route53"] = models.Plugin{Key: "route53", Enabled: true, ApplyAll: true}
	if got, err := Generate(in); err != nil || !strings.Contains(got, "acme_dns route53\n") {
		t.Errorf("Route 53 with instance role (err %v):\n%s", err, got)
	}
}

func TestResolvePluginPaths(t *testing.T) {
	root := t.TempDir()
	st := models.Settings{FileServerRoot: filepath.ToSlash(root)}
	dir := st.PluginDir("coraza")
	plugins := map[string]models.Plugin{
		"geoip":   {Key: "geoip", Enabled: true, Settings: map[string]string{"db_path": "GeoLite2-Country.mmdb", "db_path_source": "folder"}},
		"transip": {Key: "transip", Enabled: true, Settings: map[string]string{"private_key": "/etc/caddy/transip.key"}},
		"webdav":  {Key: "webdav", Enabled: true},
		"coraza":  {Key: "coraza", Enabled: true},
	}
	got, err := resolvePluginPaths(plugins, st)
	if err != nil {
		t.Fatal(err)
	}
	if v := got["geoip"].Settings["db_path"]; v != st.PluginDir("geoip")+"/GeoLite2-Country.mmdb" {
		t.Errorf("geoip folder path: %q", v)
	}
	if v := got["transip"].Settings["private_key"]; v != "/etc/caddy/transip.key" {
		t.Errorf("stored value without source must stay custom: %q", v)
	}
	if v := got["webdav"].Settings["root"]; v != st.PluginDir("webdav") {
		t.Errorf("webdav root: %q", v)
	}
	if v := got["coraza"].Settings["include"]; v != "" {
		t.Errorf("empty coraza folder must not be included: %q", v)
	}
	if plugins["geoip"].Settings["db_path"] != "GeoLite2-Country.mmdb" || plugins["webdav"].Settings != nil {
		t.Error("input plugins were modified")
	}

	if err := os.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(filepath.FromSlash(dir), "rules.conf"), []byte("#"), 0o644)
	got, _ = resolvePluginPaths(plugins, st)
	if v := got["coraza"].Settings["include"]; v != dir+"/*.conf" {
		t.Errorf("coraza include: %q", v)
	}

	plugins["geoip"] = models.Plugin{Key: "geoip", Enabled: true, Settings: map[string]string{"db_path_source": "folder"}}
	if _, err := resolvePluginPaths(plugins, st); err == nil || !strings.Contains(strings.ReplaceAll(err.Error(), "_", " "), "no file") {
		t.Errorf("expected no_file error, got %v", err)
	}
	plugins["geoip"] = models.Plugin{Key: "geoip", Enabled: true, Settings: map[string]string{"db_path": "/x.mmdb", "db_path_source": "custom"}}
	if got, _ := resolvePluginPaths(plugins, st); got["geoip"].Settings["db_path"] != "/x.mmdb" {
		t.Errorf("custom path changed: %q", got["geoip"].Settings["db_path"])
	}
}

func TestGenerateAnalyticsPlugins(t *testing.T) {
	in := baseInput()
	in.Plugins = map[string]models.Plugin{
		"plausible": {Key: "plausible", Enabled: true},
		"umami": {Key: "umami", Enabled: true, Settings: map[string]string{
			"event_endpoint": "https://umami.example.net/", "website_uuid": "default-id",
			"websites": "b.example.com b-id", "trusted_ip_header": "CF-Connecting-IP",
			"client_ip_header": "X-Real-IP"}},
	}
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "a.example.com:8443", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true,
			HostLinks: models.HostLinks{Plugins: []string{"plausible", "umami"}}},
		{ID: 2, Domains: "www.example.org, B.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true,
			HostLinks: models.HostLinks{Plugins: []string{"umami"}}},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"order plausible before reverse_proxy",
		"order umami before reverse_proxy",
		"plausible {\n\t\tdomain_name a.example.com\n\t\tbase_url https://plausible.io\n\t}",
		"@cpm_umami {\n\t\tmethod GET\n\t\theader Accept *text/html*\n\t}",
		"umami @cpm_umami {\n\t\tevent_endpoint https://umami.example.net/api/send\n\t\twebsite_uuid default-id\n\t\ttrusted_ip_header CF-Connecting-IP\n\t\tclient_ip_header X-Real-IP\n\t\tdevice_detection\n\t}",
		"website_uuid b-id",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	in.Plugins["umami"].Settings["website_uuid"] = ""
	if _, err := Generate(in); err == nil || !strings.Contains(err.Error(), "a.example.com:8443") {
		t.Errorf("expected missing website ID error, got %v", err)
	}

	in.Plugins["umami"].Settings["website_uuid"] = "default-id"
	in.Plugins["umami"].Settings["websites"] = JoinList("b.example.com b-id\r\nwww.example.org www-id")
	in.ProxyHosts = append(in.ProxyHosts, models.ProxyHost{
		ID: 3, Domains: "www.example.org", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true,
		HostLinks: models.HostLinks{Plugins: []string{"umami"}},
	})
	got, err = Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"website_uuid b-id", "website_uuid www-id"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in websites list:\n%s", want, got)
		}
	}
	if got := ListLines("b.example.com b-id; www.example.org www-id"); got != "b.example.com b-id\nwww.example.org www-id" {
		t.Errorf("ListLines = %q", got)
	}

	in.Plugins["umami"].Settings["device_detection"] = "off"
	got, err = Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "device_detection") {
		t.Errorf("device_detection should be omitted when switched off:\n%s", got)
	}
}

func TestGenerateErrors(t *testing.T) {
	in := baseInput()
	in.Plugins = map[string]models.Plugin{"cloudflare": {Key: "cloudflare", Enabled: true, ApplyAll: true}}
	if _, err := Generate(in); err == nil || !strings.Contains(err.Error(), "Cloudflare") {
		t.Errorf("expected missing token error, got %v", err)
	}

	in = baseInput()
	in.Snippets = append(in.Snippets, models.Set{ID: 9, Name: "cors", Body: "x"})
	if _, err := Generate(in); err == nil {
		t.Error("expected duplicate name error")
	}

	in = baseInput()
	in.Snippets = append(in.Snippets, models.Set{ID: 9, Name: "cpm_disabled", Body: "x"})
	if _, err := Generate(in); err == nil || !strings.Contains(err.Error(), "is reserved") {
		t.Errorf("expected reserved name error, got %v", err)
	}

	in = baseInput()
	in.Settings.ErrorPage503 = "<p>CPM_HTML</p>"
	if _, err := Generate(in); err == nil || !strings.Contains(err.Error(), "CPM_HTML") {
		t.Errorf("expected heredoc marker error, got %v", err)
	}
}

func TestGenerateDefaultErrorPages(t *testing.T) {
	got, err := Generate(Input{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"(cpm_error_404) {\n\theader Content-Type \"text/html; charset=utf-8\"\n\theader Cache-Control \"no-store\"\n\trespond <<CPM_HTML\n\t\t<!doctype html>\n",
		"<html lang=\"en\">",
		"Page not found",
		"\t\tCPM_HTML 404\n}",
		"(cpm_disabled) {\n\theader Retry-After \"3600\"\n",
		"Temporarily unavailable",
		"{host} is currently unavailable",
		"\t\tCPM_HTML 503\n}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}

	got, err = Generate(Input{Settings: models.Settings{ErrorPageLang: "nl"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<html lang=\"nl\">", "Pagina niet gevonden", "{host} is op dit moment niet bereikbaar"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, l := range i18n.Languages {
		if !IsDefaultErrorPage(503, DefaultErrorPage(503, l.Code)+"\r\n") {
			t.Errorf("%s: built-in 503 page not recognized", l.Code)
		}
	}
	if IsDefaultErrorPage(404, "<p>eigen</p>") {
		t.Error("custom page recognized as built-in")
	}
}

func TestGenerateDefaultSite(t *testing.T) {
	for _, tc := range []struct {
		site models.DefaultSite
		want []string
	}{
		{models.DefaultSite{Mode: "404"}, []string{"(cpm_default_site) {\n\timport cpm_error_404\n}", "http:// {\n\timport cpm_default_site\n}"}},
		{models.DefaultSite{Mode: "abort", HTTPS: true, Domain: "404.example.com"}, []string{"(cpm_default_site) {\n\tabort\n}", "\tfallback_sni 404.example.com\n", "404.example.com {\n\timport cpm_default_site\n}", "https:// {\n\timport cpm_default_site\n}"}},
		{models.DefaultSite{Mode: "redirect", Redirect: "https://example.com/404"}, []string{"\tredir https://example.com/404 302\n"}},
		{models.DefaultSite{Mode: "html", HTML: "<p>Onbekend</p>"}, []string{"\t\t<p>Onbekend</p>\n\t\tCPM_HTML 404\n"}},
	} {
		in := baseInput()
		in.Settings.DefaultSite = tc.site
		got, err := Generate(in)
		if err != nil {
			t.Fatalf("%s: %v", tc.site.Mode, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in:\n%s", tc.site.Mode, want, got)
			}
		}
		if !tc.site.HTTPS && strings.Contains(got, "https:// {") {
			t.Errorf("%s: https catch-all without opt-in", tc.site.Mode)
		}
		if strings.Contains(got, "on_demand") {
			t.Errorf("%s: on-demand TLS in:\n%s", tc.site.Mode, got)
		}
		parsed, err := ParseCaddyfile(got)
		if err != nil {
			t.Fatalf("%s: re-import: %v", tc.site.Mode, err)
		}
		if len(parsed.ProxyHosts)+len(parsed.RedirectHosts) != 0 {
			t.Errorf("%s: catch-all imported as host", tc.site.Mode)
		}
		if parsed.Global != nil && strings.Contains(parsed.Global.GlobalExtra, "fallback_sni") {
			t.Errorf("%s: fallback_sni imported as extra global option", tc.site.Mode)
		}
	}

	// A catch-all domain that is already a host keeps that host's site block.
	in := baseInput()
	in.ProxyHosts = []models.ProxyHost{{ID: 1, Domains: "www.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "app:80", Enabled: true}}
	in.Settings.DefaultSite = models.DefaultSite{Mode: "404", HTTPS: true, Domain: "www.example.com"}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "www.example.com {") != 1 || !strings.Contains(got, "fallback_sni www.example.com") {
		t.Errorf("catch-all domain of an existing host:\n%s", got)
	}

	// A wildcard catch-all domain covers every unknown subdomain.
	in = baseInput()
	in.Settings.DefaultSite = models.DefaultSite{Mode: "404", HTTPS: true, Domain: "*.example.com"}
	got, err = Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "\tfallback_sni *.example.com\n") || !strings.Contains(got, "*.example.com {\n\timport cpm_default_site\n}") {
		t.Errorf("wildcard catch-all domain:\n%s", got)
	}

	// Without a catch-all domain HTTPS is not caught.
	in = baseInput()
	in.Settings.DefaultSite = models.DefaultSite{Mode: "404", HTTPS: true}
	got, _ = Generate(in)
	if strings.Contains(got, "https:// {") || strings.Contains(got, "fallback_sni") {
		t.Errorf("https catch-all without domain:\n%s", got)
	}

	in = baseInput()
	got, _ = Generate(in)
	if strings.Contains(got, "cpm_default_site") {
		t.Errorf("catch-all rendered without a mode:\n%s", got)
	}
	in.Settings.DefaultSite = models.DefaultSite{Mode: "redirect", Redirect: "example.com"}
	if _, err := Generate(in); err == nil {
		t.Error("expected invalid redirect error")
	}
}

func accessInput() Input {
	in := baseInput()
	in.Settings.AccessAddress = "127.0.0.1:8080"
	in.AccessRules = []models.AccessRule{
		{ID: 1, Name: "Office only", AuthMode: models.AuthNone, Satisfy: models.SatisfyAll, AllowIPs: "private_ranges\n203.0.113.0/24"},
		{ID: 2, Name: "Team", AuthMode: models.AuthUser, Satisfy: models.SatisfyAll},
		{ID: 3, Name: "Team or office", AuthMode: models.AuthUser, Satisfy: models.SatisfyAny, AllowIPs: "192.168.1.0/24"},
		{ID: 4, Name: "Blacklist", AuthMode: models.AuthNone, Satisfy: models.SatisfyAll, DenyIPs: "198.51.100.7\n2001:db8::/32", ApplyAll: true},
		{ID: 5, Name: "Shared password", AuthMode: models.AuthPassword, Satisfy: models.SatisfyAll, AllowIPs: "10.0.0.0/8"},
	}
	return in
}

func TestGenerateAccessRules(t *testing.T) {
	in := accessInput()
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "office.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true,
			HostLinks: models.HostLinks{AccessRuleIDs: []int64{1}, ExcludedAccessRuleIDs: []int64{4}}},
		{ID: 2, Domains: "team.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: true,
			HostLinks: models.HostLinks{AccessRuleIDs: []int64{2}}, ExtraConfig: "handle /api/* {\n\trespond \"api\"\n}"},
		{ID: 3, Domains: "mixed.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.3:80", Enabled: true,
			HostLinks: models.HostLinks{AccessRuleIDs: []int64{3}}},
		{ID: 4, Domains: "public.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.4:80", Enabled: true},
		{ID: 5, Domains: "off.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.5:80", Enabled: false,
			HostLinks: models.HostLinks{AccessRuleIDs: []int64{2}}},
	}
	in.RedirectHosts = []models.RedirectHost{
		{ID: 1, Domains: "go.example.com", Scheme: "auto", ForwardScheme: "https", Target: "intranet.example.com", StatusCode: 302, Enabled: true,
			HostLinks: models.HostLinks{AccessRuleIDs: []int64{5}}},
	}
	in.FileHosts = []models.FileHost{
		{ID: 1, Domains: "files.example.com", Scheme: "auto", Folder: "docs", Enabled: true,
			HostLinks: models.HostLinks{AccessRuleIDs: []int64{2}}},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "access", got)
	for _, want := range []string{"uri /.cpm-access/verify?rule=2&host=proxy:2", "header_up X-CPM-Host proxy:2", "header_up X-CPM-Host redirect:1", "&host=file:1"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}

	files, err := GenerateFiles(in, "/etc/caddy")
	if err != nil {
		t.Fatal(err)
	}
	var site string
	for _, f := range files {
		if strings.Contains(f.Content, "team.example.com {") {
			site = f.Content
		}
	}
	if i := strings.Index(site, "&(cpm_access_proxy_2) {"); i < 0 || i > strings.Index(site, "team.example.com {") {
		t.Errorf("named route not before its site:\n%s", site)
	}
}

func TestGenerateAccessErrors(t *testing.T) {
	in := accessInput()
	in.ProxyHosts = []models.ProxyHost{{ID: 1, Domains: "two.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true,
		HostLinks: models.HostLinks{AccessRuleIDs: []int64{2, 5}}}}
	if _, err := Generate(in); err == nil || !strings.Contains(err.Error(), "two.example.com") {
		t.Errorf("two login rules: %v", err)
	}

	in.ProxyHosts[0].AccessRuleIDs = []int64{2}
	in.Settings.AccessAddress = ""
	if _, err := Generate(in); err == nil {
		t.Error("login rule without access address accepted")
	}
	in.ProxyHosts[0].AccessRuleIDs = []int64{1}
	if _, err := Generate(in); err != nil {
		t.Errorf("IP-only rule needs no access address: %v", err)
	}
}

func TestGenerateAccessLoginOnly(t *testing.T) {
	in := accessInput()
	in.AccessRules = append(in.AccessRules, models.AccessRule{ID: 6, Name: "Login only", AuthMode: models.AuthPassword,
		Satisfy: models.SatisfyLogin, AllowIPs: "10.0.0.0/8"})
	in.ProxyHosts = []models.ProxyHost{{ID: 1, Domains: "login.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true,
		HostLinks: models.HostLinks{AccessRuleIDs: []int64{6}}}}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "\t\tforward_auth 127.0.0.1:8080 {") || strings.Contains(got, "10.0.0.0/8") {
		t.Errorf("login only must always ask for the login and ignore the allow list:\n%s", got)
	}
}

func TestImportGeneratedConfig(t *testing.T) {
	in := baseInput()
	in.Settings.ErrorPage404 = ""
	in.ProxyHosts = []models.ProxyHost{
		{ID: 1, Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true},
		{ID: 2, Domains: "off.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: false},
	}
	src, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseCaddyfile(src)
	if err != nil {
		t.Fatalf("re-import failed: %v\n%s", err, src)
	}
	if len(parsed.ProxyHosts) != 1 || parsed.ProxyHosts[0].Domains != "app.example.com" {
		t.Errorf("proxies: %+v", parsed.ProxyHosts)
	}
	for _, st := range append(parsed.Snippets, parsed.HeaderSets...) {
		if strings.HasPrefix(st.Name, ReservedPrefix) {
			t.Errorf("reserved snippet imported: %s", st.Name)
		}
	}
	if len(parsed.Snippets) != 2 || len(parsed.HeaderSets) != 2 {
		t.Errorf("sets: %+v / %+v", parsed.Snippets, parsed.HeaderSets)
	}
}

func TestGenerateLogging(t *testing.T) {
	in := Input{Settings: models.Settings{LogAddress: "cpm:9514", LogLevel: "warn"}}
	in.ProxyHosts = []models.ProxyHost{
		{ID: 5, Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true},
		{ID: 6, Domains: "off.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.2:80", Enabled: false},
	}
	in.RedirectHosts = []models.RedirectHost{
		{ID: 3, Domains: "old.example.com", Scheme: "auto", Target: "new.example.com", StatusCode: 301, Enabled: true},
	}
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\tlog cpm_system {\n\t\toutput net cpm:9514 {\n\t\t\tsoft_start\n\t\t}\n\t\tformat json\n\t\tlevel WARN\n\t\texclude http.log.access\n\t}\n",
		"app.example.com {\n\tlog cpm_proxy_5 {\n\t\toutput net cpm:9514 {\n\t\t\tsoft_start\n\t\t}\n\t\tformat json\n\t}\n\treverse_proxy 10.0.0.1:80\n}",
		"old.example.com {\n\tlog cpm_redirect_3 {\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "cpm_proxy_6") {
		t.Errorf("disabled host has an access log:\n%s", got)
	}

	parsed, err := ParseCaddyfile(got)
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if len(parsed.ProxyHosts) != 1 || parsed.ProxyHosts[0].ExtraConfig != "" || len(parsed.RedirectHosts) != 1 {
		t.Errorf("re-import kept log directives: %+v %+v", parsed.ProxyHosts, parsed.RedirectHosts)
	}
	if parsed.Global != nil && parsed.Global.HasExtra {
		t.Errorf("re-import kept the system log: %q", parsed.Global.GlobalExtra)
	}

	in.Settings.LogAddress = ""
	got, _ = Generate(in)
	if strings.Contains(got, "log cpm_") {
		t.Errorf("log directives without an address:\n%s", got)
	}
}

func TestNormalizeSetBody(t *testing.T) {
	body, name, desc := NormalizeSetBody("(sec_headers) {\r\n\theader {\r\n\t\t-Server\r\n\t}\r\n}\r\n")
	if name != "sec_headers" || desc != "" || body != "header {\n\t-Server\n}" {
		t.Errorf("got name=%q desc=%q body=%q", name, desc, body)
	}
	body, name, desc = NormalizeSetBody("# DSM Mobile\r\n(dsm_force_desktop) {\r\n\t@dsm_mobile {\r\n\t\tpath /\r\n\t}\r\n\trewrite @dsm_mobile ?{query}&forceDesktop=desktop\r\n}")
	if name != "dsm_force_desktop" || desc != "DSM Mobile" || body != "@dsm_mobile {\n\tpath /\n}\nrewrite @dsm_mobile ?{query}&forceDesktop=desktop" {
		t.Errorf("got name=%q desc=%q body=%q", name, desc, body)
	}
	body, name, desc = NormalizeSetBody("  encode zstd gzip \n")
	if name != "" || desc != "" || body != "encode zstd gzip" {
		t.Errorf("got name=%q desc=%q body=%q", name, desc, body)
	}
	body, name, _ = NormalizeSetBody("(block_ai_bots) {\n\t{\n\t\t@ai_bots header_regexp User-Agent (?i)(GPTBot)\n\t\trespond @ai_bots 403\n\t}\n}")
	if name != "block_ai_bots" || body != "@ai_bots header_regexp User-Agent (?i)(GPTBot)\nrespond @ai_bots 403" {
		t.Errorf("got name=%q body=%q", name, body)
	}
	for _, keep := range []string{"{host}", "{\n\ta\n}\n{\n\tb\n}", "header {\n\t-Server\n}", "# compressie\nencode zstd gzip", "@m path /\nrespond @m 403"} {
		if body, _, desc := NormalizeSetBody(keep); body != keep || desc != "" {
			t.Errorf("%q changed to %q", keep, body)
		}
	}
}

func TestGenerateDNSPerHost(t *testing.T) {
	in := baseInput()
	in.Settings.CloudflareAPIToken = "cf-token"
	in.Plugins = map[string]models.Plugin{
		"cloudflare": {Key: "cloudflare", Enabled: true, ApplyAll: true},
		"transip":    {Key: "transip", Enabled: true, Settings: map[string]string{"login": "me", "private_key": "/etc/caddy/transip.key"}},
		"ovh": {Key: "ovh", Enabled: true, Settings: map[string]string{
			"application_key": "ak", "application_secret": "as", "consumer_key": "ck"}},
	}
	own := models.HostLinks{Plugins: []string{"transip"}}
	host := func(id int64, domain, scheme string, links models.HostLinks) models.ProxyHost {
		return models.ProxyHost{ID: id, Domains: domain, Scheme: scheme, UpstreamScheme: "http", Destination: "app:80", Enabled: true, HostLinks: links}
	}
	in.ProxyHosts = []models.ProxyHost{
		host(1, "a.example.com", "auto", models.HostLinks{}),
		host(2, "*.example.nl", "auto", own),
		host(3, "plain.example.nl", "http", own),
		host(4, "c.example.org", "auto", models.HostLinks{Plugins: []string{"ovh"}}),
	}
	off := host(5, "off.example.nl", "auto", own)
	off.Enabled = false
	in.ProxyHosts = append(in.ProxyHosts, off)
	got, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	const transip = "\ttls {\n\t\tdns transip me /etc/caddy/transip.key\n\t}\n"
	for _, want := range []string{
		"\tacme_dns cloudflare cf-token\n",
		"*.example.nl {\n" + transip,
		"off.example.nl {\n" + transip,
		"\ttls {\n\t\tdns ovh {\n\t\t\tendpoint ovh-eu\n\t\t\tapplication_key ak\n\t\t\tapplication_secret as\n\t\t\tconsumer_key ck\n\t\t}\n\t}\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "acme_dns") != 1 || strings.Count(got, "\ttls {") != 3 {
		t.Errorf("DNS provider on the wrong hosts:\n%s", got)
	}

	in.Settings.DryRun = true
	if got, err := Generate(in); err != nil || strings.Contains(got, "\ttls {") {
		t.Errorf("dry-run (err %v):\n%s", err, got)
	}
	in.Settings.DryRun = false

	in.ProxyHosts[0].Plugins = []string{"transip", "ovh"}
	if _, err := Generate(in); err == nil || !strings.Contains(err.Error(), "two DNS providers") {
		t.Errorf("expected two DNS providers error, got %v", err)
	}
	in.ProxyHosts[0].Plugins = nil

	// A custom certificate replaces the DNS provider.
	in.Settings.ConfigMode, in.Settings.CaddyConfigDir = models.ConfigModeFile, "/etc/caddy"
	in.Certificates = []models.Certificate{{ID: 7}}
	in.ProxyHosts[1].CertificateID = 7
	if got, err := Generate(in); err != nil || strings.Contains(got, "*.example.nl {\n"+transip) {
		t.Errorf("custom certificate (err %v):\n%s", err, got)
	}
}
