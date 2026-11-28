package caddy

import (
	"fmt"
	"strconv"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

type PluginField struct {
	Key         string
	Type        string // text, password, number, select
	Options     []string
	Default     string
	Placeholder string
	// Toggle shows the fixed Default with a checkbox in front, stored as
	// <key>_enabled ("on"/"off"); a field without a stored state is on.
	Toggle bool
}

// PluginDef describes a known Caddy plugin and the Caddyfile it produces.
// Plugins must be compiled into Caddy (xcaddy); CPM only generates config.
// The UI texts are messages plugin.<key>.description, plugin.<key>.setup and
// plugin.<key>.field.<field>.label / .help.
type PluginDef struct {
	Key          string
	Name         string
	Module       string
	ExtraModules []string
	Fields       []PluginField
	PerHost      bool
	Homepage     string // optioneel; standaard afgeleid van Module
	// DNS returns the provider arguments (`cloudflare <token>`) for DNS plugins.
	// Only one DNS plugin can be enabled; it is used for acme_dns.
	DNS    func(d PluginDef, p models.Plugin, gs models.Settings) (string, error)
	Global func(d PluginDef, p models.Plugin, in Input) ([]string, error)
	Site   func(d PluginDef, p models.Plugin, siteKey string, domains []string) []string
}

// Modules lists every Go module the plugin needs in the Caddy build.
func (d PluginDef) Modules() []string {
	return append([]string{d.Module}, d.ExtraModules...)
}

// XcaddyCommand is the build command for this single plugin.
func (d PluginDef) XcaddyCommand() string {
	return "xcaddy build --with " + strings.Join(d.Modules(), " --with ")
}

// nativeGoSetup installs the latest Go toolchain on a Linux host before running xcaddy.
const nativeGoSetup = `cd /tmp && \
GOVER=$(curl -s 'https://go.dev/VERSION?m=text' | head -1) && \
[ -n "$GOVER" ] && \
echo "$GOVER" && \
curl -LO "https://go.dev/dl/${GOVER}.linux-amd64.tar.gz" && \
rm -rf /usr/local/go && \
tar -C /usr/local -xzf "${GOVER}.linux-amd64.tar.gz" && \
export PATH=$PATH:/usr/local/go/bin:$HOME/go/bin && \
echo 'export PATH=$PATH:/usr/local/go/bin:$HOME/go/bin' >> ~/.bashrc && \
go version && \
cd ~ && \
`

// nativeInstall swaps the freshly built binary in for the packaged Caddy.
const nativeInstall = ` && \
[ -f /root/caddy ] && \
systemctl stop caddy && \
dpkg-divert --divert /usr/bin/caddy.default --rename /usr/bin/caddy && \
mv /root/caddy /usr/bin/caddy.custom && \
chmod +x /usr/bin/caddy.custom && \
update-alternatives --install /usr/bin/caddy caddy /usr/bin/caddy.default 10 && \
update-alternatives --install /usr/bin/caddy caddy /usr/bin/caddy.custom 50 && \
systemctl start caddy && \
caddy list-modules`

// NativeRestoreScript undoes nativeInstall and puts the packaged Caddy back.
// dpkg-divert --rename refuses to overwrite, so the alternatives link must be gone first.
const NativeRestoreScript = `[ -f /usr/bin/caddy.default ] && \
systemctl stop caddy && \
(update-alternatives --remove-all caddy || true) && \
rm -f /usr/bin/caddy && \
dpkg-divert --rename --remove /usr/bin/caddy && \
rm -f /usr/bin/caddy.custom && \
systemctl start caddy && \
caddy version`

// NativeBuildScript wraps an xcaddy command with the Go installation and
// binary swap needed when Caddy runs directly on the host instead of in Docker.
func NativeBuildScript(xcaddyCmd string) string {
	return nativeGoSetup + xcaddyCmd + nativeInstall
}

// DeveloperURL links to the plugin's repository.
func (d PluginDef) DeveloperURL() string {
	if d.Homepage != "" {
		return d.Homepage
	}
	parts := strings.Split(d.Module, "/")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return "https://" + strings.Join(parts, "/")
}

func (d PluginDef) Value(p models.Plugin, key string) string {
	if v := strings.TrimSpace(p.Settings[key]); v != "" {
		return v
	}
	for _, f := range d.Fields {
		if f.Key == key {
			return f.Default
		}
	}
	return ""
}

// FieldOn reports whether the checkbox of a Toggle field is ticked.
func FieldOn(p models.Plugin, key string) bool {
	return p.Settings[key+"_enabled"] != "off"
}

// dnsPlugins indexes the DNS plugins; filled in init to avoid an initialization cycle.
var dnsPlugins = map[string]PluginDef{}

// spamhausLists returns the URLs of the ticked Spamhaus DROP lists.
func spamhausLists(def PluginDef, p models.Plugin) []string {
	var out []string
	for _, f := range def.Fields {
		if f.Toggle && FieldOn(p, f.Key) {
			out = append(out, f.Default)
		}
	}
	return out
}

// words splits a list separated by spaces or commas.
func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == ';' })
}

var Plugins = []PluginDef{
	{
		Key:    "cloudflare",
		Name:   "Cloudflare DNS",
		Module: "github.com/caddy-dns/cloudflare",
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			token := strings.TrimSpace(gs.CloudflareAPIToken)
			if token == "" {
				return "", i18n.Errorf("plugin.err.cloudflare_token")
			}
			return "cloudflare " + quote(token), nil
		},
	},
	{
		Key:    "transip",
		Name:   "TransIP DNS",
		Module: "github.com/caddy-dns/transip",
		Fields: []PluginField{
			{Key: "login", Type: "text"},
			{Key: "private_key", Type: "text", Placeholder: "/etc/caddy/transip.key"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			login, key := def.Value(p, "login"), def.Value(p, "private_key")
			if login == "" || key == "" {
				return "", i18n.Errorf("plugin.err.transip")
			}
			return "transip " + quote(login) + " " + quote(key), nil
		},
	},
	{
		Key:    "hetzner",
		Name:   "Hetzner DNS",
		Module: "github.com/caddy-dns/hetzner/v2",
		Fields: []PluginField{
			{Key: "api_token", Type: "password"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			token := def.Value(p, "api_token")
			if token == "" {
				return "", i18n.Errorf("plugin.err.hetzner_token")
			}
			return "hetzner " + quote(token), nil
		},
	},
	{
		Key:    "duckdns",
		Name:   "DuckDNS",
		Module: "github.com/caddy-dns/duckdns",
		Fields: []PluginField{
			{Key: "api_token", Type: "password"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			token := def.Value(p, "api_token")
			if token == "" {
				return "", i18n.Errorf("plugin.err.duckdns_token")
			}
			return "duckdns " + quote(token), nil
		},
	},
	{
		Key:    "dynamic_dns",
		Name:   "Dynamic DNS",
		Module: "github.com/mholt/caddy-dynamicdns",
		Fields: []PluginField{
			{Key: "provider", Type: "select", Default: "cloudflare"},
			{Key: "domains", Type: "text", Placeholder: "example.com @ www; example.net home"},
			{Key: "check_interval", Type: "text", Default: "30m"},
			{Key: "versions", Type: "select", Options: []string{"ipv4 ipv6", "ipv4", "ipv6"}, Default: "ipv4 ipv6"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			provKey := def.Value(p, "provider")
			prov, ok := dnsPlugins[provKey]
			if !ok {
				return nil, i18n.Errorf("plugin.err.dyndns_provider", strconv.Quote(provKey))
			}
			provArgs, err := prov.DNS(prov, in.Plugins[provKey], in.Settings)
			if err != nil {
				return nil, i18n.Errorf("plugin.err.dyndns_via", prov.Name, err)
			}
			var zones []string
			for _, z := range strings.Split(def.Value(p, "domains"), ";") {
				if f := words(z); len(f) > 0 {
					if len(f) == 1 {
						f = append(f, "@")
					}
					zones = append(zones, "\t\t"+strings.Join(f, " "))
				}
			}
			if len(zones) == 0 {
				return nil, i18n.Errorf("plugin.err.dyndns_domains")
			}
			return []string{fmt.Sprintf("dynamic_dns {\n\tprovider %s\n\tdomains {\n%s\n\t}\n\tcheck_interval %s\n\tversions %s\n}",
				provArgs, strings.Join(zones, "\n"), def.Value(p, "check_interval"), def.Value(p, "versions"))}, nil
		},
	},
	{
		Key:    "cloudflare_ip",
		Name:   "Cloudflare trusted proxies",
		Module: "github.com/WeidiDeng/caddy-cloudflare-ip",
		Fields: []PluginField{
			{Key: "interval", Type: "text", Default: "12h"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			return []string{fmt.Sprintf("servers {\n\ttrusted_proxies cloudflare {\n\t\tinterval %s\n\t}\n}", def.Value(p, "interval"))}, nil
		},
	},
	{
		Key:     "crowdsec",
		Name:    "CrowdSec bouncer",
		Module:  "github.com/hslatman/caddy-crowdsec-bouncer/http",
		PerHost: true,
		Fields: []PluginField{
			{Key: "api_url", Type: "text", Default: "http://127.0.0.1:8080"},
			{Key: "api_key", Type: "password"},
			{Key: "ticker_interval", Type: "text", Default: "15s"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			key := def.Value(p, "api_key")
			if key == "" {
				return nil, i18n.Errorf("plugin.err.crowdsec_key")
			}
			return []string{
				"order crowdsec first",
				fmt.Sprintf("crowdsec {\n\tapi_url %s\n\tapi_key %s\n\tticker_interval %s\n}",
					quote(def.Value(p, "api_url")), quote(key), def.Value(p, "ticker_interval")),
			}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{"crowdsec"}
		},
	},
	{
		Key:     "rate_limit",
		Name:    "Rate limit",
		Module:  "github.com/mholt/caddy-ratelimit",
		PerHost: true,
		Fields: []PluginField{
			{Key: "events", Type: "number", Default: "100"},
			{Key: "window", Type: "text", Default: "1m"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			return []string{"order rate_limit before basic_auth"}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{fmt.Sprintf("rate_limit {\n\tzone cpm_%s {\n\t\tkey {remote_host}\n\t\tevents %s\n\t\twindow %s\n\t}\n}",
				siteKey, def.Value(p, "events"), def.Value(p, "window"))}
		},
	},
	{
		Key:      "geoip",
		Name:     "GeoIP (MaxMind)",
		Module:   "github.com/porech/caddy-maxmind-geolocation",
		PerHost:  true,
		Homepage: "https://github.com/porech/caddy-maxmind-geolocation",
		Fields: []PluginField{
			{Key: "db_path", Type: "text", Default: "/usr/share/GeoIP/GeoLite2-Country.mmdb"},
			{Key: "allow_countries", Type: "text", Placeholder: "NL BE"},
			{Key: "deny_countries", Type: "text", Placeholder: "RU CN"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			if def.Value(p, "allow_countries") == "" && def.Value(p, "deny_countries") == "" {
				return nil, i18n.Errorf("plugin.err.geoip_countries")
			}
			return nil, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			rules := []string{"\t\t\tdb_path " + quote(def.Value(p, "db_path"))}
			for _, k := range []string{"allow_countries", "deny_countries"} {
				if c := words(strings.ToUpper(def.Value(p, k))); len(c) > 0 {
					rules = append(rules, "\t\t\t"+k+" "+strings.Join(c, " "))
				}
			}
			return []string{
				fmt.Sprintf("@cpm_geo_blocked {\n\tnot {\n\t\tmaxmind_geolocation {\n%s\n\t\t}\n\t}\n}", strings.Join(rules, "\n")),
				"respond @cpm_geo_blocked 403",
			}
		},
	},
	{
		Key:          "cache",
		Name:         "Cache",
		Module:       "github.com/caddyserver/cache-handler",
		ExtraModules: []string{"github.com/darkweak/storages/otter/caddy"},
		PerHost:      true,
		Fields: []PluginField{
			{Key: "ttl", Type: "text", Default: "120s"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			return []string{fmt.Sprintf("cache {\n\tttl %s\n\totter\n}", def.Value(p, "ttl"))}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{"cache"}
		},
	},
	{
		Key:      "defender",
		Name:     "Caddy Defender",
		Module:   "pkg.jsn.cam/caddy-defender",
		PerHost:  true,
		Homepage: "https://github.com/JasonLovesDoggo/caddy-defender",
		Fields: []PluginField{
			{Key: "responder", Type: "select", Options: []string{"block", "garbage", "drop", "tarpit"}, Default: "block"},
			{Key: "ranges", Type: "text", Default: "aws azurepubliccloud deepseek gcloud githubcopilot openai"},
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{fmt.Sprintf("defender %s {\n\tranges %s\n}", def.Value(p, "responder"), strings.Join(words(def.Value(p, "ranges")), " "))}
		},
	},
	{
		Key:     "spamhaus",
		Name:    "Spamhaus DROP",
		Module:  "github.com/aaronfrancis635/caddy-spamhaus",
		PerHost: true,
		Fields: []PluginField{
			{Key: "drop_v4", Type: "text", Toggle: true, Default: "https://www.spamhaus.org/drop/drop_v4.json"},
			{Key: "drop_v6", Type: "text", Toggle: true, Default: "https://www.spamhaus.org/drop/drop_v6.json"},
			{Key: "refresh_interval", Type: "text", Default: "24h"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			if len(spamhausLists(def, p)) == 0 {
				return nil, i18n.Errorf("plugin.err.spamhaus_lists")
			}
			return nil, nil
		},
		// The matcher takes a single URL, so every list gets its own named matcher.
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			var out []string
			for i, u := range spamhausLists(def, p) {
				name := fmt.Sprintf("@cpm_spamhaus_%d", i+1)
				out = append(out,
					fmt.Sprintf("%s {\n\tspamhaus_drop %s {\n\t\trefresh_interval %s\n\t}\n}", name, quote(u), def.Value(p, "refresh_interval")),
					"abort "+name)
			}
			return out
		},
	},
	{
		Key:     "plausible",
		Name:    "Plausible Analytics",
		Module:  "github.com/muety/caddy-plausible-plugin",
		PerHost: true,
		Fields: []PluginField{
			{Key: "base_url", Type: "text", Default: "https://plausible.io"},
			{Key: "domain_name", Type: "text", Placeholder: "example.com"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			return []string{"order plausible before reverse_proxy"}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			domain := def.Value(p, "domain_name")
			if domain == "" && len(domains) > 0 {
				domain = strings.TrimPrefix(bareDomain(domains[0]), "*.")
			}
			return []string{fmt.Sprintf("plausible {\n\tdomain_name %s\n\tbase_url %s\n}",
				quote(domain), quote(strings.TrimRight(def.Value(p, "base_url"), "/")))}
		},
	},
	{
		Key:     "umami",
		Name:    "Umami Analytics",
		Module:  "github.com/jonaharagon/caddy-umami",
		PerHost: true,
		Fields: []PluginField{
			{Key: "event_endpoint", Type: "text", Placeholder: "https://umami.example.com/api/send"},
			{Key: "website_uuid", Type: "text"},
			{Key: "websites", Type: "text", Placeholder: "example.com <uuid>; shop.example.com <uuid>"},
			{Key: "trusted_ip_header", Type: "text", Placeholder: "CF-Connecting-IP"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			if def.Value(p, "event_endpoint") == "" {
				return nil, i18n.Errorf("plugin.err.umami_endpoint")
			}
			var hosts [][]string
			for _, h := range in.ProxyHosts {
				if h.Enabled && h.UsesPlugin(def.Key, p.ApplyAll) {
					hosts = append(hosts, h.DomainList())
				}
			}
			for _, h := range in.RedirectHosts {
				if h.Enabled && h.UsesPlugin(def.Key, p.ApplyAll) {
					hosts = append(hosts, h.DomainList())
				}
			}
			for _, h := range in.FileHosts {
				if h.Enabled && h.UsesPlugin(def.Key, p.ApplyAll) {
					hosts = append(hosts, h.DomainList())
				}
			}
			for _, domains := range hosts {
				if umamiWebsite(def, p, domains) == "" {
					return nil, i18n.Errorf("plugin.err.umami_website", strings.Join(domains, ", "))
				}
			}
			return []string{"order umami before reverse_proxy"}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			endpoint := strings.TrimRight(def.Value(p, "event_endpoint"), "/")
			if !strings.HasSuffix(endpoint, "/api/send") {
				endpoint += "/api/send"
			}
			lines := []string{"\tevent_endpoint " + quote(endpoint), "\twebsite_uuid " + quote(umamiWebsite(def, p, domains))}
			if v := def.Value(p, "trusted_ip_header"); v != "" {
				lines = append(lines, "\ttrusted_ip_header "+quote(v))
			}
			return []string{"umami {\n" + strings.Join(lines, "\n") + "\n}"}
		},
	},
}

// bareDomain strips the port from a site domain.
func bareDomain(d string) string {
	host, _, _ := strings.Cut(d, ":")
	return strings.ToLower(host)
}

// umamiWebsite picks the website UUID for a host: the first entry in the
// websites list matching one of its domains, otherwise the default UUID.
func umamiWebsite(def PluginDef, p models.Plugin, domains []string) string {
	for _, entry := range strings.Split(def.Value(p, "websites"), ";") {
		f := words(entry)
		if len(f) != 2 {
			continue
		}
		for _, d := range domains {
			if strings.EqualFold(f[0], bareDomain(d)) {
				return f[1]
			}
		}
	}
	return def.Value(p, "website_uuid")
}

func init() {
	var keys []string
	for _, d := range Plugins {
		if d.DNS != nil {
			dnsPlugins[d.Key] = d
			keys = append(keys, d.Key)
		}
	}
	for i := range Plugins {
		for j := range Plugins[i].Fields {
			if f := &Plugins[i].Fields[j]; f.Key == "provider" && f.Options == nil {
				f.Options = keys
			}
		}
	}
}

func PluginByKey(key string) (PluginDef, bool) {
	for _, d := range Plugins {
		if d.Key == key {
			return d, true
		}
	}
	return PluginDef{}, false
}

// quote wraps a value in double quotes when it contains Caddyfile-significant characters.
func quote(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\"{}#") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}
