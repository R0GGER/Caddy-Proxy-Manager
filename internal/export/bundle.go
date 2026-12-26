// Package export writes the whole CPM configuration to a JSON bundle and
// loads such a bundle back. Entities refer to each other by name (sets, rules,
// groups, certificates), e-mail address (users) or key (plugins), never by
// database ID, so a bundle can be imported into another installation.
package export

import (
	"slices"

	"cpm/internal/models"
)

// Version is the bundle format written by Build; Parse rejects newer ones.
// Since version 2 apply_all also counts for DNS plugins; before that they
// always applied to all hosts. Version 3 added secrets_omitted; an older CPM
// would clear the secrets of its installation with such a bundle.
const Version = 3

// Bundle is the exported configuration. Unless SecretsOmitted is set, it holds
// secrets: password hashes, private keys and API tokens.
type Bundle struct {
	Version    int   `json:"version"`
	ExportedAt int64 `json:"exported_at"`
	// SecretsOmitted marks a bundle without secrets. An empty secret then means
	// "not in the file", so the import keeps the one of the installation.
	SecretsOmitted bool `json:"secrets_omitted,omitempty"`
	// Settings holds the global settings by key; nil leaves the settings of
	// the installation alone on import.
	Settings      map[string]string `json:"settings,omitempty"`
	HeaderSets    []Set             `json:"header_sets"`
	Snippets      []Set             `json:"snippets"`
	Plugins       []Plugin          `json:"plugins"`
	Certificates  []Certificate     `json:"certificates"`
	Users         []User            `json:"users"`
	Groups        []Group           `json:"groups"`
	AccessRules   []AccessRule      `json:"access_rules"`
	ProxyHosts    []ProxyHost       `json:"proxy_hosts"`
	RedirectHosts []RedirectHost    `json:"redirect_hosts"`
	FileHosts     []FileHost        `json:"file_hosts"`
	// Separators are the separators of the custom order of the host lists.
	Separators []Separator `json:"separators,omitempty"`
	// Caddyfile is the config generated at export time, for reference only;
	// it is generated again after an import.
	Caddyfile string `json:"caddyfile,omitempty"`
}

// SettingKeys are the settings a bundle carries. How this installation
// reaches Caddy (admin URL, storage mode and directories) and the apply state
// are left out, so an import never cuts the connection to Caddy.
var SettingKeys = []string{
	models.KeyAdminListen,
	models.KeyACMEEmail,
	models.KeyDryRun,
	models.KeyCloudflareAPIToken,
	models.KeyGlobalExtra,
	models.KeyErrorPage404,
	models.KeyErrorPage503,
	models.KeyErrorPageLang,
	models.KeyDefaultSite,
	models.KeyDefaultRedirect,
	models.KeyDefaultHTML,
	models.KeyDefaultHTTPS,
	models.KeyDefaultDomain,
	models.KeyLogAddress,
	models.KeyAccessAddress,
	models.KeyLogLevel,
	models.KeyFaviconsDisabled,
	models.KeyHelpDisabled,
	models.KeyFileServerRoot,
	models.KeyHealthDisabled,
	models.KeyHealthInterval,
	models.KeyHealthStyle,
	models.KeyPrimaryColor,
	models.KeyLogoColor,
	models.KeyLoginMaxClient,
	models.KeyLoginMaxAccount,
	models.KeyLoginWindow,
	models.KeyLoginExempt,
	models.KeyTurnstileEnabled,
	models.KeyTurnstileSiteKey,
	models.KeyTurnstileSecretKey,
	models.KeyAccessSession,
	models.KeyAccessRemember,
	models.KeyMailHost,
	models.KeyMailPort,
	models.KeyMailSecurity,
	models.KeyMailUsername,
	models.KeyMailPassword,
	models.KeyMailFrom,
	models.KeyMailFromName,
	models.KeyMailBaseURL,
	models.KeyPasswordChangeAllowed,
	models.KeyPasswordResetEnabled,
	models.KeyPasswordMinLength,
	models.KeyPasswordComplex,
}

func settingKey(k string) bool { return slices.Contains(SettingKeys, k) }

// Set is a header set or a snippet.
type Set struct {
	Name             string `json:"name"`
	Description      string `json:"description,omitempty"`
	Body             string `json:"body"`
	ApplyAll         bool   `json:"apply_all,omitempty"`
	Badge
}

// Badge is models.Badge; a set carries its fields inline, a host in Links.
type Badge struct {
	BadgeType        string `json:"badge_type,omitempty"`
	BadgeText        string `json:"badge_text,omitempty"`
	BadgeBG          string `json:"badge_bg,omitempty"`
	BadgeFG          string `json:"badge_fg,omitempty"`
	BadgeStyle       string `json:"badge_style,omitempty"`
	BadgeDotColor    string `json:"badge_dot_color,omitempty"`
	BadgeDotAnimated bool   `json:"badge_dot_animated,omitempty"`
	BadgeIcon        string `json:"badge_icon,omitempty"`
	BadgeLight       bool   `json:"badge_light,omitempty"`
}

func toBadge(b models.Badge) Badge { return Badge(b) }

// model returns the badge, without an icon name that cannot be a Tabler icon.
func (b Badge) model() models.Badge {
	m := models.Badge(b).Normalize()
	if m.BadgeIcon != "" && !models.ValidBadgeIcon(m.BadgeIcon) {
		m.BadgeIcon = ""
	}
	return m
}

type Plugin struct {
	Key      string            `json:"key"`
	Enabled  bool              `json:"enabled"`
	ApplyAll bool              `json:"apply_all,omitempty"`
	Settings map[string]string `json:"settings,omitempty"`
}

type Certificate struct {
	Name      string `json:"name"`
	CertPEM   string `json:"cert_pem"`
	ChainPEM  string `json:"chain_pem,omitempty"`
	KeyPEM    string `json:"key_pem"`
	Domains   string `json:"domains,omitempty"`
	Issuer    string `json:"issuer,omitempty"`
	NotBefore int64  `json:"not_before,omitempty"`
	NotAfter  int64  `json:"not_after,omitempty"`
}

type User struct {
	Email        string `json:"email"`
	Name         string `json:"name,omitempty"`
	PasswordHash string `json:"password_hash"`
	IsAdmin      bool   `json:"is_admin,omitempty"`
	Language     string `json:"language,omitempty"`
	Theme        string `json:"theme,omitempty"`
	HostSort     string `json:"host_sort,omitempty"`
}

// Separator is a separator of the custom order of a host list ("proxy",
// "redirect" or "file"); Position is shared with the hosts of that list.
type Separator struct {
	HostType string `json:"host_type"`
	Position int64  `json:"position"`
	Label    string `json:"label"`
	Color    string `json:"color,omitempty"`
}

// Group lists its members by e-mail address.
type Group struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Members     []string `json:"members,omitempty"`
}

// AccessRule lists the users (e-mail) and groups (name) that may log in.
type AccessRule struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	AuthMode     string   `json:"auth_mode"`
	PasswordHash string   `json:"password_hash,omitempty"`
	Satisfy      string   `json:"satisfy"`
	AllowIPs     string   `json:"allow_ips,omitempty"`
	DenyIPs      string   `json:"deny_ips,omitempty"`
	ApplyAll     bool     `json:"apply_all,omitempty"`
	Users        []string `json:"users,omitempty"`
	Groups       []string `json:"groups,omitempty"`
}

// Links are models.HostLinks by name: sets and access rules by name, plugins
// by key and the certificate by name ("" means ACME).
type Links struct {
	HeaderSets          []string `json:"header_sets,omitempty"`
	Snippets            []string `json:"snippets,omitempty"`
	Plugins             []string `json:"plugins,omitempty"`
	ExcludedHeaderSets  []string `json:"excluded_header_sets,omitempty"`
	ExcludedSnippets    []string `json:"excluded_snippets,omitempty"`
	ExcludedPlugins     []string `json:"excluded_plugins,omitempty"`
	Certificate         string   `json:"certificate,omitempty"`
	AccessRules         []string `json:"access_rules,omitempty"`
	ExcludedAccessRules []string `json:"excluded_access_rules,omitempty"`
	SessionHours        int      `json:"session_hours,omitempty"`
	SessionRemember     string   `json:"session_remember,omitempty"`
	Badge               *Badge   `json:"badge,omitempty"`
}

type ProxyHost struct {
	Domains        string `json:"domains"`
	Scheme         string `json:"scheme"`
	UpstreamScheme string `json:"upstream_scheme"`
	Destination    string `json:"destination"`
	Enabled        bool   `json:"enabled"`
	ExtraConfig    string `json:"extra_config,omitempty"`
	// Position is the place in the custom order; 0 (older bundles) appends.
	Position int64 `json:"position,omitempty"`
	Links
}

type RedirectHost struct {
	Domains       string `json:"domains"`
	Scheme        string `json:"scheme"`
	ForwardScheme string `json:"forward_scheme"`
	Target        string `json:"target"`
	StatusCode    int    `json:"status_code"`
	PreservePath  bool   `json:"preserve_path"`
	Enabled       bool   `json:"enabled"`
	Position      int64  `json:"position,omitempty"`
	Links
}

type FileHost struct {
	Domains              string `json:"domains"`
	Scheme               string `json:"scheme"`
	Folder               string `json:"folder"`
	Browse               bool   `json:"browse"`
	Enabled              bool   `json:"enabled"`
	Hide                 string `json:"hide,omitempty"`
	IndexFiles           string `json:"index_files,omitempty"`
	DisableCanonicalURIs bool   `json:"disable_canonical_uris,omitempty"`
	RevealSymlinks       bool   `json:"reveal_symlinks,omitempty"`
	SortBy               string `json:"sort_by,omitempty"`
	SortOrder            string `json:"sort_order,omitempty"`
	FileLimit            int    `json:"file_limit,omitempty"`
	Layout               string `json:"layout,omitempty"`
	PageLimit            int    `json:"page_limit,omitempty"`
	Template             string `json:"template,omitempty"`
	Position             int64  `json:"position,omitempty"`
	Links
}

func (h FileHost) options() models.FileHostOptions {
	return models.FileHostOptions{
		Hide: h.Hide, IndexFiles: h.IndexFiles, DisableCanonicalURIs: h.DisableCanonicalURIs,
		RevealSymlinks: h.RevealSymlinks, SortBy: h.SortBy, SortOrder: h.SortOrder, FileLimit: h.FileLimit,
		Layout: h.Layout, PageLimit: h.PageLimit, Template: h.Template,
	}
}

func toSet(st models.Set) Set {
	return Set{
		Name: st.Name, Description: st.Description, Body: st.Body, ApplyAll: st.ApplyAll, Badge: toBadge(st.Badge),
	}
}

// apply copies the bundle fields onto st, keeping its ID and timestamps.
func (s Set) apply(st *models.Set) {
	st.Name, st.Description, st.Body, st.ApplyAll = s.Name, s.Description, s.Body, s.ApplyAll
	st.Badge = s.Badge.model()
}
