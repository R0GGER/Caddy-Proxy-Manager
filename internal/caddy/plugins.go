package caddy

import (
	"fmt"
	"strconv"
	"strings"

	"cpm/internal/geoip"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

type PluginField struct {
	Key         string
	Type        string // text, textarea, password, number, select, checkbox
	Options     []string
	Default     string
	Placeholder string
	// Toggle shows the fixed Default with a checkbox in front, stored as
	// <key>_enabled ("on"/"off"); a field without a stored state is on.
	Toggle bool
	// Setting stores the field in this global setting instead of the plugin
	// settings, so it stays in sync with the same field elsewhere in the UI.
	Setting string
	// Path makes the field a path that can point into the plugin's upload folder:
	// "file" picks an uploaded file; any other value is a fixed name below the folder.
	Path string
}

// Plugin categories; the UI shows them in the order of Categories.
const (
	CategoryAnalytics = "analytics"
	CategoryDDNS      = "ddns"
	CategoryDNS       = "dns"
	CategorySecurity  = "security"
	CategoryUtilities = "utilities"
)

var Categories = []string{CategoryAnalytics, CategoryDDNS, CategoryDNS, CategorySecurity, CategoryUtilities}

// PluginDef describes a known Caddy plugin and the Caddyfile it produces.
// Plugins must be compiled into Caddy (xcaddy); CPM only generates config.
// The UI texts are messages plugin.<key>.description, plugin.<key>.setup and
// plugin.<key>.field.<field>.label / .help.
type PluginDef struct {
	Key          string
	Name         string
	Category     string
	Module       string
	ExtraModules []string
	Fields       []PluginField
	PerHost      bool
	Homepage     string // optioneel; standaard afgeleid van Module
	// DNS returns the provider arguments (`cloudflare <token>`) for DNS plugins.
	// The one that applies to all hosts is used for acme_dns, the others only
	// for the tls directive of the hosts that choose them.
	DNS    func(d PluginDef, p models.Plugin, gs models.Settings) (string, error)
	Global func(d PluginDef, p models.Plugin, in Input) ([]string, error)
	Site   func(d PluginDef, p models.Plugin, siteKey string, domains []string) []string
}

// IsDNS reports whether the plugin is a DNS provider for certificates.
func (d PluginDef) IsDNS() bool { return d.DNS != nil }

// DNSKeys lists the keys of the DNS plugins; a host uses at most one of them.
func DNSKeys() []string {
	var keys []string
	for _, d := range Plugins {
		if d.IsDNS() {
			keys = append(keys, d.Key)
		}
	}
	return keys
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

// PublicSetting reports whether a stored setting is known not to be a secret;
// a key the plugin does not define counts as one.
func (d PluginDef) PublicSetting(key string) bool {
	for _, f := range d.Fields {
		if key == f.Key || key == f.Key+"_enabled" || key == f.Key+"_source" {
			return f.Type != "password"
		}
	}
	return false
}

// needsSecret reports whether a secret of the plugin may be empty. A secret in
// the global settings always counts: the plugin itself checks that one.
func (d PluginDef) needsSecret(p models.Plugin) bool {
	for _, f := range d.Fields {
		if f.Type == "password" && (f.Setting != "" || d.Value(p, f.Key) == "") {
			return true
		}
	}
	return false
}

// MissingSecret returns why an enabled plugin cannot work because it, or the
// DNS provider it uses, has no secret; nil when it can.
func MissingSecret(in Input, key string) error {
	def, ok := PluginByKey(key)
	p := in.Plugins[key]
	if !ok || !p.Enabled {
		return nil
	}
	provider := def.Value(p, "provider")
	if !def.needsSecret(p) && !dnsPlugins[provider].needsSecret(in.Plugins[provider]) {
		return nil
	}
	if def.DNS != nil {
		if _, err := def.DNS(def, p, in.Settings); err != nil {
			return err
		}
	}
	if def.Global != nil {
		if _, err := def.Global(def, p, in); err != nil {
			return err
		}
	}
	return nil
}

// FieldOn reports whether the checkbox of a Toggle field is ticked.
func FieldOn(p models.Plugin, key string) bool {
	return p.Settings[key+"_enabled"] != "off"
}

// CheckboxOn reports whether a checkbox field is ticked. A missing value
// follows Default: "on" means the box starts ticked.
func CheckboxOn(p models.Plugin, f PluginField) bool {
	switch p.Settings[f.Key] {
	case "on":
		return true
	case "off":
		return false
	default:
		return f.Default == "on"
	}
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

// dnsBlock renders a DNS provider with its non-empty settings as subdirectives.
func dnsBlock(name string, def PluginDef, p models.Plugin, keys ...string) string {
	var lines []string
	for _, k := range keys {
		if v := def.Value(p, k); v != "" {
			lines = append(lines, "\t"+k+" "+quote(v))
		}
	}
	if len(lines) == 0 {
		return name
	}
	return name + " {\n" + strings.Join(lines, "\n") + "\n}"
}

var Plugins = []PluginDef{
	// Analytics
	{
		Key:      "plausible",
		Name:     "Plausible Analytics",
		Category: CategoryAnalytics,
		Module:   "github.com/muety/caddy-plausible-plugin",
		PerHost:  true,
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
		Key:      "umami",
		Name:     "Umami Analytics",
		Category: CategoryAnalytics,
		Module:   "github.com/jonaharagon/caddy-umami",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "event_endpoint", Type: "text", Placeholder: "http://172.17.0.1:3000"},
			{Key: "website_uuid", Type: "text"},
			{Key: "websites", Type: "textarea", Placeholder: "example.com <uuid>\nshop.example.com <uuid>"},
			{Key: "trusted_ip_header", Type: "text", Placeholder: "CF-Connecting-IP"},
			{Key: "client_ip_header", Type: "text", Placeholder: "X-Real-IP"},
			{Key: "device_detection", Type: "checkbox", Default: "on"},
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
			if v := def.Value(p, "client_ip_header"); v != "" {
				lines = append(lines, "\tclient_ip_header "+quote(v))
			}
			for _, f := range def.Fields {
				if f.Key == "device_detection" && CheckboxOn(p, f) {
					lines = append(lines, "\tdevice_detection")
				}
			}
			// The plugin counts every path without a file extension, so API
			// polls and health checks would become page views. Only browser
			// navigations ask for HTML.
			return []string{
				"@cpm_umami {\n\tmethod GET\n\theader Accept *text/html*\n}",
				"umami @cpm_umami {\n" + strings.Join(lines, "\n") + "\n}",
			}
		},
	},

	// DDNS
	{
		Key:      "dynamic_dns",
		Name:     "Dynamic DNS",
		Category: CategoryDDNS,
		Module:   "github.com/mholt/caddy-dynamicdns",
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
			// The provider can be a DNS plugin that is itself switched off.
			if err := checkPluginValues(prov, in.Plugins[provKey]); err != nil {
				return nil, err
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
					zones = append(zones, "\t\t"+quoteWords(f))
				}
			}
			if len(zones) == 0 {
				return nil, i18n.Errorf("plugin.err.dyndns_domains")
			}
			provArgs = strings.ReplaceAll(provArgs, "\n", "\n\t")
			return []string{fmt.Sprintf("dynamic_dns {\n\tprovider %s\n\tdomains {\n%s\n\t}\n\tcheck_interval %s\n\tversions %s\n}",
				provArgs, strings.Join(zones, "\n"), quote(def.Value(p, "check_interval")), quoteWords(words(def.Value(p, "versions"))))}, nil
		},
	},

	// DNS
	{
		Key:      "cloudflare",
		Name:     "Cloudflare DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/cloudflare",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "api_token", Type: "password", Setting: models.KeyCloudflareAPIToken},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			token := strings.TrimSpace(gs.CloudflareAPIToken)
			if token == "" {
				return "", i18n.Errorf("plugin.err.cloudflare_token")
			}
			if err := checkValue("api_token", token); err != nil {
				return "", err
			}
			return "cloudflare " + quote(token), nil
		},
	},
	{
		Key:      "duckdns",
		Name:     "DuckDNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/duckdns",
		PerHost:  true,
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
		Key:      "digitalocean",
		Name:     "DigitalOcean DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/digitalocean",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "api_token", Type: "password"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			token := def.Value(p, "api_token")
			if token == "" {
				return "", i18n.Errorf("plugin.err.digitalocean_token")
			}
			return "digitalocean " + quote(token), nil
		},
	},
	{
		Key:      "hetzner",
		Name:     "Hetzner DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/hetzner/v2",
		PerHost:  true,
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
		Key:      "ovh",
		Name:     "OVH DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/ovh",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "endpoint", Type: "select", Options: []string{"ovh-eu", "ovh-ca", "ovh-us", "kimsufi-eu", "kimsufi-ca", "soyoustart-eu", "soyoustart-ca"}, Default: "ovh-eu"},
			{Key: "application_key", Type: "text"},
			{Key: "application_secret", Type: "password"},
			{Key: "consumer_key", Type: "password"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			keys := []string{"endpoint", "application_key", "application_secret", "consumer_key"}
			for _, k := range keys {
				if def.Value(p, k) == "" {
					return "", i18n.Errorf("plugin.err.ovh")
				}
			}
			return dnsBlock("ovh", def, p, keys...), nil
		},
	},
	{
		Key:      "godaddy",
		Name:     "GoDaddy DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/godaddy",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "api_key", Type: "text"},
			{Key: "api_secret", Type: "password"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			key, secret := def.Value(p, "api_key"), def.Value(p, "api_secret")
			if key == "" || secret == "" {
				return "", i18n.Errorf("plugin.err.godaddy")
			}
			return "godaddy " + quote(key+":"+secret), nil
		},
	},
	{
		Key:      "googleclouddns",
		Name:     "Google Cloud DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/googleclouddns",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "gcp_project", Type: "text"},
			{Key: "gcp_application_default", Type: "text", Placeholder: "/etc/caddy/gcp-service-account.json", Path: PathFile},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			if def.Value(p, "gcp_project") == "" {
				return "", i18n.Errorf("plugin.err.googleclouddns")
			}
			return dnsBlock("googleclouddns", def, p, "gcp_project", "gcp_application_default"), nil
		},
	},
	{
		Key:      "namecheap",
		Name:     "Namecheap DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/namecheap",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "user", Type: "text"},
			{Key: "api_key", Type: "password"},
			{Key: "client_ip", Type: "text", Placeholder: "203.0.113.10"},
			{Key: "api_endpoint", Type: "text", Default: "https://api.namecheap.com/xml.response"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			if def.Value(p, "user") == "" || def.Value(p, "api_key") == "" {
				return "", i18n.Errorf("plugin.err.namecheap")
			}
			return dnsBlock("namecheap", def, p, "api_key", "user", "api_endpoint", "client_ip"), nil
		},
	},
	{
		Key:      "route53",
		Name:     "Amazon Route 53",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/route53",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "access_key_id", Type: "text"},
			{Key: "secret_access_key", Type: "password"},
			{Key: "region", Type: "text", Placeholder: "us-east-1"},
			{Key: "hosted_zone_id", Type: "text"},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			if (def.Value(p, "access_key_id") == "") != (def.Value(p, "secret_access_key") == "") {
				return "", i18n.Errorf("plugin.err.route53")
			}
			return dnsBlock("route53", def, p, "access_key_id", "secret_access_key", "region", "hosted_zone_id"), nil
		},
	},
	{
		Key:      "transip",
		Name:     "TransIP DNS",
		Category: CategoryDNS,
		Module:   "github.com/caddy-dns/transip",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "login", Type: "text"},
			{Key: "private_key", Type: "text", Placeholder: "/etc/caddy/transip.key", Path: PathFile},
		},
		DNS: func(def PluginDef, p models.Plugin, gs models.Settings) (string, error) {
			login, key := def.Value(p, "login"), def.Value(p, "private_key")
			if login == "" || key == "" {
				return "", i18n.Errorf("plugin.err.transip")
			}
			return "transip " + quote(login) + " " + quote(key), nil
		},
	},

	// Security
	{
		Key:      "coraza",
		Name:     "Coraza WAF",
		Category: CategorySecurity,
		Module:   "github.com/corazawaf/coraza-caddy/v2",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "rule_engine", Type: "select", Options: []string{"On", "DetectionOnly"}, Default: "On"},
			{Key: "owasp_crs", Type: "text", Toggle: true, Default: "@owasp_crs/*.conf"},
			{Key: "include", Type: "text", Placeholder: "/etc/caddy/coraza/*.conf", Path: "*.conf"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			// The rules go between backticks, which cannot be escaped there.
			for _, k := range []string{"include", "rule_engine"} {
				if strings.Contains(def.Value(p, k), "`") {
					return nil, i18n.Errorf("generator.plugin_error", def.Name, i18n.Errorf("generator.unsafe_value", k))
				}
			}
			return []string{"order coraza_waf first"}, nil
		},
		// The @ paths are embedded in the plugin and only resolve with load_owasp_crs.
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			rules := []string{"Include @coraza.conf-recommended"}
			if FieldOn(p, "owasp_crs") {
				rules = append(rules, "Include @crs-setup.conf.example", "Include @owasp_crs/*.conf")
			}
			if v := def.Value(p, "include"); v != "" {
				rules = append(rules, "Include "+v)
			}
			rules = append(rules, "SecRuleEngine "+def.Value(p, "rule_engine"))
			return []string{"coraza_waf {\n\tload_owasp_crs\n\tdirectives `\n\t\t" + strings.Join(rules, "\n\t\t") + "\n\t`\n}"}
		},
	},
	{
		Key:      "fail2ban",
		Name:     "Fail2ban",
		Category: CategorySecurity,
		Module:   "github.com/Javex/caddy-fail2ban",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "banfile", Type: "text", Default: "/etc/caddy/banned-ips", Path: "banned-ips"},
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{
				fmt.Sprintf("@cpm_fail2ban {\n\tfail2ban %s\n}", quote(def.Value(p, "banfile"))),
				"abort @cpm_fail2ban",
			}
		},
	},
	{
		Key:      "geoip",
		Name:     "GeoIP (MaxMind)",
		Category: CategorySecurity,
		Module:   "github.com/porech/caddy-maxmind-geolocation",
		PerHost:  true,
		Homepage: "https://github.com/porech/caddy-maxmind-geolocation",
		Fields: []PluginField{
			{Key: "account_id", Type: "text", Placeholder: "123456"},
			{Key: "license_key", Type: "password"},
			{Key: "edition", Type: "select", Options: geoip.Editions, Default: geoip.Editions[0]},
			{Key: "db_path", Type: "text", Default: "/usr/share/GeoIP/GeoLite2-Country.mmdb", Path: PathFile},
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
					rules = append(rules, "\t\t\t"+k+" "+quoteWords(c))
				}
			}
			return []string{
				fmt.Sprintf("@cpm_geo_blocked {\n\tnot {\n\t\tmaxmind_geolocation {\n%s\n\t\t}\n\t}\n}", strings.Join(rules, "\n")),
				"respond @cpm_geo_blocked 403",
			}
		},
	},
	{
		Key:      "crowdsec",
		Name:     "CrowdSec bouncer",
		Category: CategorySecurity,
		Module:   "github.com/hslatman/caddy-crowdsec-bouncer/http",
		PerHost:  true,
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
					quote(def.Value(p, "api_url")), quote(key), quote(def.Value(p, "ticker_interval"))),
			}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{"crowdsec"}
		},
	},
	{
		Key:      "rate_limit",
		Name:     "Rate limit",
		Category: CategorySecurity,
		Module:   "github.com/mholt/caddy-ratelimit",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "events", Type: "number", Default: "100"},
			{Key: "window", Type: "text", Default: "1m"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			return []string{"order rate_limit before basic_auth"}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{fmt.Sprintf("rate_limit {\n\tzone cpm_%s {\n\t\tkey {remote_host}\n\t\tevents %s\n\t\twindow %s\n\t}\n}",
				siteKey, quote(def.Value(p, "events")), quote(def.Value(p, "window")))}
		},
	},
	{
		Key:      "defender",
		Name:     "Caddy Defender",
		Category: CategorySecurity,
		Module:   "pkg.jsn.cam/caddy-defender",
		PerHost:  true,
		Homepage: "https://github.com/JasonLovesDoggo/caddy-defender",
		Fields: []PluginField{
			{Key: "responder", Type: "select", Options: []string{"block", "garbage", "drop", "tarpit"}, Default: "block"},
			{Key: "ranges", Type: "text", Default: "aws azurepubliccloud deepseek gcloud githubcopilot openai"},
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{fmt.Sprintf("defender %s {\n\tranges %s\n}", quote(def.Value(p, "responder")), quoteWords(words(def.Value(p, "ranges"))))}
		},
	},
	{
		Key:      "spamhaus",
		Name:     "Spamhaus DROP",
		Category: CategorySecurity,
		Module:   "github.com/aaronfrancis635/caddy-spamhaus",
		PerHost:  true,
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
					fmt.Sprintf("%s {\n\tspamhaus_drop %s {\n\t\trefresh_interval %s\n\t}\n}", name, quote(u), quote(def.Value(p, "refresh_interval"))),
					"abort "+name)
			}
			return out
		},
	},

	// Utilities
	{
		Key:      "cloudflare_ip",
		Name:     "Cloudflare trusted proxies",
		Category: CategoryUtilities,
		Module:   "github.com/WeidiDeng/caddy-cloudflare-ip",
		Fields: []PluginField{
			{Key: "interval", Type: "text", Default: "12h"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			// Cloudflare appends the visitor to the X-Forwarded-For it gets, so
			// only the strict (right to left) reading cannot be spoofed.
			return []string{fmt.Sprintf("servers {\n\ttrusted_proxies cloudflare {\n\t\tinterval %s\n\t}\n\ttrusted_proxies_strict\n}", quote(def.Value(p, "interval")))}, nil
		},
	},
	{
		Key:      "webdav",
		Name:     "WebDAV",
		Category: CategoryUtilities,
		Module:   "github.com/mholt/caddy-webdav",
		PerHost:  true,
		Fields: []PluginField{
			{Key: "root", Type: "text", Default: "/srv/webdav", Path: "."},
			{Key: "prefix", Type: "text", Default: "/webdav"},
		},
		// route keeps webdav ahead of reverse_proxy and file_server without a global order.
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			prefix := strings.TrimRight(def.Value(p, "prefix"), "/")
			if prefix == "" {
				return []string{fmt.Sprintf("route {\n\twebdav {\n\t\troot %s\n\t}\n}", quote(def.Value(p, "root")))}
			}
			if !strings.HasPrefix(prefix, "/") {
				prefix = "/" + prefix
			}
			return []string{fmt.Sprintf("route %s {\n\twebdav {\n\t\troot %s\n\t\tprefix %s\n\t}\n}",
				quote(prefix+"/*"), quote(def.Value(p, "root")), quote(prefix))}
		},
	},
	{
		Key:          "cache",
		Name:         "Cache",
		Category:     CategoryUtilities,
		Module:       "github.com/caddyserver/cache-handler",
		ExtraModules: []string{"github.com/darkweak/storages/otter/caddy"},
		PerHost:      true,
		Fields: []PluginField{
			{Key: "ttl", Type: "text", Default: "120s"},
		},
		Global: func(def PluginDef, p models.Plugin, in Input) ([]string, error) {
			return []string{fmt.Sprintf("cache {\n\tttl %s\n\totter\n}", quote(def.Value(p, "ttl")))}, nil
		},
		Site: func(def PluginDef, p models.Plugin, siteKey string, domains []string) []string {
			return []string{"cache"}
		},
	},
}

// bareDomain strips the port from a site domain.
func bareDomain(d string) string {
	host, _, _ := strings.Cut(d, ":")
	return strings.ToLower(host)
}

// listEntries splits a plugin list on newlines and semicolons.
func listEntries(s string) []string {
	raw := strings.ReplaceAll(s, "\r", "")
	var out []string
	for _, entry := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == '\n' }) {
		if e := strings.TrimSpace(entry); e != "" {
			out = append(out, e)
		}
	}
	return out
}

// JoinList stores a list as one line, with entries separated by "; ".
// Plugin settings cannot keep line breaks, so a multiline box uses this form.
func JoinList(s string) string {
	return strings.Join(listEntries(s), "; ")
}

// ListLines shows a list with one entry per line.
func ListLines(s string) string {
	return strings.Join(listEntries(s), "\n")
}

// umamiWebsite picks the website UUID for a host: the first entry in the
// websites list matching one of its domains, otherwise the default UUID.
// Entries are separated by a newline or a semicolon.
func umamiWebsite(def PluginDef, p models.Plugin, domains []string) string {
	for _, entry := range listEntries(def.Value(p, "websites")) {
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

// checkPluginValues refuses settings of a plugin that do not fit in a Caddyfile.
func checkPluginValues(def PluginDef, p models.Plugin) error {
	for _, f := range def.Fields {
		if err := checkValue(f.Key, strings.TrimSpace(p.Settings[f.Key])); err != nil {
			return i18n.Errorf("generator.plugin_error", def.Name, err)
		}
	}
	return nil
}
