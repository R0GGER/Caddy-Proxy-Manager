package web

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cpm/internal/caddy"
	"cpm/internal/health"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

var (
	domainRe      = regexp.MustCompile(`^((\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*)?(:\d{1,5})?$`)
	destinationRe = regexp.MustCompile(`^[A-Za-z0-9._\-\[\]:]+$`)
	targetRe      = regexp.MustCompile(`^\S+$`)
)

var redirectCodes = []int{301, 302, 303, 307, 308, 403, 404, 410, 503}

type pluginOption struct {
	Key, Name string
	ApplyAll  bool
}

type hostListData struct {
	ProxyHosts    []models.ProxyHost
	RedirectHosts []models.RedirectHost
	FileHosts     []models.FileHost
	// Rows are the hosts of the list in SortMode, with group headings or separators.
	Rows         []listRow
	Kind         string
	SortMode     string
	SortModes    []string
	Settings     models.Settings
	HeaderNames  map[int64]string
	SnippetNames map[int64]string
	AccessNames  map[int64]string
	HeaderSets   []models.Set
	Snippets     []models.Set
	ShowFavicons bool
	Favicons     map[string]string
	// Always holds the header sets, snippets and plugins applied to all hosts.
	Always []hostTag
	// HealthEnabled shows the up/down dots, with Health as their first state.
	HealthEnabled bool
	Health        map[string]health.Pair
}

// healthDot is the up/down dot of one side ("src" or "dst") of a host.
type healthDot struct {
	Key, Side, State string
}

// Dot returns the dot of one side of a host, or nil when checks are off or
// the state is shown as a bar.
func (d hostListData) Dot(hostType string, id int64, side string) *healthDot {
	if !d.HealthEnabled || d.Settings.HealthStyle == models.HealthStyleBar {
		return nil
	}
	dot := &healthDot{Key: health.Key(hostType, id), Side: side, State: health.StateUnknown}
	if p, ok := d.Health[dot.Key]; ok {
		dot.State = p.Dst.State
		if side == "src" {
			dot.State = p.Src.State
		}
	}
	return dot
}

// Bar returns the bar with the combined state of both sides of a host, or nil
// when checks are off or the state is shown as dots.
func (d hostListData) Bar(hostType string, id int64) *healthDot {
	if !d.HealthEnabled || d.Settings.HealthStyle != models.HealthStyleBar {
		return nil
	}
	bar := &healthDot{Key: health.Key(hostType, id), Side: "both", State: health.StateUnknown}
	if p, ok := d.Health[bar.Key]; ok {
		bar.State = combinedState(p.Src.State, p.Dst.State)
	}
	return bar
}

// combinedState is down when a side is down, else up when a side is up.
func combinedState(src, dst string) string {
	switch {
	case src == health.StateDown || dst == health.StateDown:
		return health.StateDown
	case src == health.StateUp || dst == health.StateUp:
		return health.StateUp
	}
	return health.StateUnknown
}

// hostTag is one header set, snippet or plugin shown on a row of a host list.
type hostTag struct {
	Kind, Name string
	Always     bool
}

// tagKinds is the order of the tag kinds on a row.
var tagKinds = []string{"header", "snippet", "plugin", "access"}

// Tags lists the tags active on the host in the order of tagKinds. Within a
// kind, the apply-to-all tags the host does not exclude come first.
func (d hostListData) Tags(l models.HostLinks) []hostTag {
	excluded := map[hostTag]bool{}
	for _, id := range l.ExcludedHeaderSetIDs {
		excluded[hostTag{Kind: "header", Name: d.HeaderNames[id]}] = true
	}
	for _, id := range l.ExcludedSnippetIDs {
		excluded[hostTag{Kind: "snippet", Name: d.SnippetNames[id]}] = true
	}
	for _, k := range l.ExcludedPlugins {
		excluded[hostTag{Kind: "plugin", Name: k}] = true
	}
	for _, id := range l.ExcludedAccessRuleIDs {
		excluded[hostTag{Kind: "access", Name: d.AccessNames[id]}] = true
	}
	var out []hostTag
	seen := map[hostTag]bool{}
	for _, tg := range d.Always {
		key := hostTag{Kind: tg.Kind, Name: tg.Name}
		if !excluded[key] {
			seen[key] = true
			out = append(out, tg)
		}
	}
	add := func(kind, name string) {
		if tg := (hostTag{Kind: kind, Name: name}); name != "" && !seen[tg] && !excluded[tg] {
			seen[tg] = true
			out = append(out, tg)
		}
	}
	for _, id := range l.HeaderSetIDs {
		add("header", d.HeaderNames[id])
	}
	for _, id := range l.SnippetIDs {
		add("snippet", d.SnippetNames[id])
	}
	for _, k := range l.Plugins {
		add("plugin", k)
	}
	for _, id := range l.AccessRuleIDs {
		add("access", d.AccessNames[id])
	}
	slices.SortStableFunc(out, func(a, b hostTag) int {
		return slices.Index(tagKinds, a.Kind) - slices.Index(tagKinds, b.Kind)
	})
	return out
}

// Badges lists the badge of the host itself, followed by those of the
// header sets and snippets that are active on it.
func (d hostListData) Badges(l models.HostLinks) []models.Badge {
	var out []models.Badge
	if l.Badge.HasBadge() {
		out = append(out, l.Badge)
	}
	for _, st := range d.HeaderSets {
		if st.HasBadge() && l.UsesHeaderSet(st) {
			out = append(out, st.Badge)
		}
	}
	for _, st := range d.Snippets {
		if st.HasBadge() && l.UsesSnippet(st) {
			out = append(out, st.Badge)
		}
	}
	return out
}

// faviconField is one row of the custom favicon fields in a host form.
type faviconField struct {
	Domain, URL string
}

type hostFormData struct {
	Kind          string
	Proxy         models.ProxyHost
	Redirect      models.RedirectHost
	File          models.FileHost
	Settings      models.Settings
	IsNew         bool
	HeaderSets    []models.Set
	Snippets      []models.Set
	Plugins       []pluginOption
	RedirectCodes []int
	ShowFavicons  bool
	Favicons      []faviconField
	Certificates  []models.Certificate
	AccessRules   []models.AccessRule
	Error         string
	// DNSPlugins are the DNS providers a host can choose; DNSDefault is the
	// name of the one that applies to all hosts.
	DNSPlugins []pluginOption
	DNSDefault string
}

// Links returns the links of the host being edited.
func (d hostFormData) Links() models.HostLinks {
	switch d.Kind {
	case models.HostRedirect:
		return d.Redirect.HostLinks
	case models.HostFile:
		return d.File.HostLinks
	}
	return d.Proxy.HostLinks
}

func (s *Server) hostListData() (hostListData, error) {
	d := hostListData{HeaderNames: map[int64]string{}, SnippetNames: map[int64]string{}, AccessNames: map[int64]string{}}
	headers, err := s.store.ListSets(models.KindHeaderSets)
	if err != nil {
		return d, err
	}
	d.HeaderSets = headers
	for _, st := range headers {
		d.HeaderNames[st.ID] = st.Name
		if st.ApplyAll {
			d.Always = append(d.Always, hostTag{Kind: "header", Name: st.Name, Always: true})
		}
	}
	snippets, err := s.store.ListSets(models.KindSnippets)
	if err != nil {
		return d, err
	}
	d.Snippets = snippets
	for _, st := range snippets {
		d.SnippetNames[st.ID] = st.Name
		if st.ApplyAll {
			d.Always = append(d.Always, hostTag{Kind: "snippet", Name: st.Name, Always: true})
		}
	}
	plugins, err := s.store.ListPlugins()
	if err != nil {
		return d, err
	}
	for _, def := range caddy.Plugins {
		// The default DNS provider is not listed: a host can have its own.
		if p := plugins[def.Key]; def.PerHost && !def.IsDNS() && p.Enabled && p.ApplyAll {
			d.Always = append(d.Always, hostTag{Kind: "plugin", Name: def.Key, Always: true})
		}
	}
	rules, err := s.store.ListAccessRules()
	if err != nil {
		return d, err
	}
	for _, ar := range rules {
		d.AccessNames[ar.ID] = ar.Name
		if ar.ApplyAll {
			d.Always = append(d.Always, hostTag{Kind: "access", Name: ar.Name, Always: true})
		}
	}
	if d.Settings, err = s.store.GetSettings(); err != nil {
		return d, err
	}
	if d.HealthEnabled = !d.Settings.HealthDisabled; d.HealthEnabled {
		d.Health = s.health.Snapshot()
	}
	if d.ShowFavicons = !d.Settings.FaviconsDisabled; !d.ShowFavicons {
		return d, nil
	}
	d.Favicons, err = s.store.AllFaviconURLs()
	return d, err
}

func (s *Server) faviconsEnabled() (bool, error) {
	st, err := s.store.GetSettings()
	return !st.FaviconsDisabled, err
}

// faviconDomains returns the domains that carry a favicon: a host shows one
// icon, that of its first domain.
func faviconDomains(domains []string) []string {
	if len(domains) > 1 {
		return domains[:1]
	}
	return domains
}

// parseFavicons reads the custom favicon URLs from the form, keyed by domain.
// Only the favicon domain of the host is kept; a missing or empty URL means automatic.
// A nil map means the form had no favicon fields (favicons are disabled).
func parseFavicons(r *http.Request, domains []string) (map[string]string, error) {
	if r.PostFormValue("favicon_fields") == "" {
		return nil, nil
	}
	names, urls := r.PostForm["favicon_domain"], r.PostForm["favicon_url"]
	posted := map[string]string{}
	for i, d := range names {
		if i < len(urls) {
			posted[strings.ToLower(strings.TrimSpace(d))] = strings.TrimSpace(urls[i])
		}
	}
	out := map[string]string{}
	var err error
	for _, d := range faviconDomains(domains) {
		u := posted[d]
		if u != "" && !strings.Contains(u, "://") && faviconNameRe.MatchString(u) {
			u = faviconAPIBase + strings.ToLower(u)
		}
		out[d] = u
		if u != "" && !validFaviconURL(u) && err == nil {
			err = i18n.Errorf("hosts.err.invalid_favicon", strconv.Quote(u))
		}
	}
	return out, err
}

func (s *Server) hostFaviconFields(domains []string) ([]faviconField, error) {
	urls, err := s.store.FaviconURLs(faviconDomains(domains))
	if err != nil {
		return nil, err
	}
	return faviconFields(domains, urls), nil
}

func faviconFields(domains []string, urls map[string]string) []faviconField {
	var out []faviconField
	for _, d := range faviconDomains(domains) {
		out = append(out, faviconField{Domain: d, URL: urls[d]})
	}
	return out
}

// saveFavicons stores the custom favicon of a host and drops those of its
// other domains and of domains that are no longer part of it. With nil urls
// only the latter happens.
func saveFavicons(tx *models.Store, oldDomains, domains []string, urls map[string]string) error {
	var removed []string
	for _, d := range oldDomains {
		if !slices.Contains(domains, d) {
			removed = append(removed, d)
		}
	}
	if err := tx.DeleteFaviconURLs(removed); err != nil || urls == nil {
		return err
	}
	for _, d := range domains {
		if err := tx.SetFaviconURL(d, urls[d]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) hostFormData(kind string, isNew bool) (hostFormData, error) {
	d := hostFormData{Kind: kind, IsNew: isNew, RedirectCodes: redirectCodes}
	var err error
	if d.Settings, err = s.store.GetSettings(); err != nil {
		return d, err
	}
	d.ShowFavicons = !d.Settings.FaviconsDisabled
	if d.HeaderSets, err = s.store.ListSets(models.KindHeaderSets); err != nil {
		return d, err
	}
	if d.Snippets, err = s.store.ListSets(models.KindSnippets); err != nil {
		return d, err
	}
	if d.Certificates, err = s.store.ListCertificates(); err != nil {
		return d, err
	}
	if d.AccessRules, err = s.store.ListAccessRules(); err != nil {
		return d, err
	}
	plugins, err := s.store.ListPlugins()
	if err != nil {
		return d, err
	}
	for _, def := range caddy.Plugins {
		p := plugins[def.Key]
		switch {
		case !def.PerHost || !p.Enabled:
		case !def.IsDNS():
			d.Plugins = append(d.Plugins, pluginOption{Key: def.Key, Name: def.Name, ApplyAll: p.ApplyAll})
		case p.ApplyAll:
			d.DNSDefault = def.Name
		default:
			d.DNSPlugins = append(d.DNSPlugins, pluginOption{Key: def.Key, Name: def.Name})
		}
	}
	return d, nil
}

// parseLinks reads the switches of the host tabs. The "<name>_all" fields list
// the apply-to-all items shown: those are never linked, and switching one off
// excludes it for this host.
func parseLinks(r *http.Request) models.HostLinks {
	var l models.HostLinks
	l.HeaderSetIDs, l.ExcludedHeaderSetIDs = splitApplyAll(formIDs(r, "header_sets"), formIDs(r, "header_sets_all"))
	l.SnippetIDs, l.ExcludedSnippetIDs = splitApplyAll(formIDs(r, "snippets"), formIDs(r, "snippets_all"))
	var plugins, all []string
	for _, k := range r.PostForm["plugins"] {
		if _, ok := caddy.PluginByKey(k); ok {
			plugins = append(plugins, k)
		}
	}
	for _, k := range r.PostForm["plugins_all"] {
		if _, ok := caddy.PluginByKey(k); ok {
			all = append(all, k)
		}
	}
	l.Plugins, l.ExcludedPlugins = splitApplyAll(plugins, all)
	l.AccessRuleIDs, l.ExcludedAccessRuleIDs = splitApplyAll(formIDs(r, "access_rules"), formIDs(r, "access_rules_all"))
	if id, err := strconv.ParseInt(r.PostFormValue("certificate_id"), 10, 64); err == nil && id > 0 {
		l.CertificateID = id
	}
	if h, _ := strconv.Atoi(r.PostFormValue("session_hours")); models.ValidSessionHours(h) {
		l.SessionHours = h
	}
	l.SessionRemember = oneOf(r.PostFormValue("session_remember"), "", models.RememberOn, models.RememberOff)
	l.Badge = parseBadge(r)
	return l
}

// checkHostCert verifies that the custom certificate of a host exists and is
// valid for all of its domains.
func checkHostCert(tx *models.Store, l models.HostLinks, domains []string) error {
	if l.CertificateID == 0 {
		return nil
	}
	c, err := tx.GetCertificate(l.CertificateID)
	if err != nil {
		return i18n.Errorf("hosts.err.cert_missing")
	}
	for _, d := range domains {
		if !caddy.CoversDomain(c.DomainList(), d) {
			return i18n.Errorf("hosts.err.cert_domain", c.Name, strconv.Quote(d))
		}
	}
	return nil
}

// splitApplyAll returns the checked items that are not apply-to-all, and the
// apply-to-all items that are not checked.
func splitApplyAll[T comparable](checked, all []T) (linked, excluded []T) {
	for _, v := range checked {
		if !slices.Contains(all, v) {
			linked = append(linked, v)
		}
	}
	for _, v := range all {
		if !slices.Contains(checked, v) {
			excluded = append(excluded, v)
		}
	}
	return linked, excluded
}

func parseDomains(raw string) (string, error) {
	domains := models.SplitList(raw)
	if len(domains) == 0 {
		return "", i18n.Errorf("hosts.err.no_domain")
	}
	for _, d := range domains {
		if d == "" || !domainRe.MatchString(d) {
			return "", i18n.Errorf("hosts.err.invalid_domain", strconv.Quote(d))
		}
	}
	return strings.Join(domains, ", "), nil
}

// ---- proxy hosts ----

func (s *Server) proxyList(w http.ResponseWriter, r *http.Request) {
	d, err := s.hostListData()
	if err == nil {
		d.ProxyHosts, err = s.store.ListProxyHosts()
	}
	if err == nil {
		err = s.setRows(r, &d, models.HostProxy)
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, http.StatusOK, "proxy_list", s.T(r, "nav.proxy_hosts"), "proxy", d)
}

func (s *Server) proxyForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.hostFormData(models.HostProxy, id == 0)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if id == 0 {
		d.Proxy = models.ProxyHost{Scheme: "auto", UpstreamScheme: "http", Enabled: true}
	} else if d.Proxy, err = s.store.GetProxyHost(id); err != nil {
		http.NotFound(w, r)
		return
	}
	if d.Favicons, err = s.hostFaviconFields(d.Proxy.DomainList()); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.fragment(w, r, http.StatusOK, "proxy_form", d)
}

func parseProxyForm(r *http.Request, h *models.ProxyHost) error {
	h.Scheme = oneOf(r.PostFormValue("scheme"), "auto", "auto", "http", "https")
	h.UpstreamScheme = oneOf(r.PostFormValue("upstream_scheme"), "http", "http", "https", "https_insecure")
	h.Enabled = r.PostFormValue("enabled") == "on"
	h.ExtraConfig = strings.TrimSpace(strings.ReplaceAll(r.PostFormValue("extra_config"), "\r\n", "\n"))
	h.HostLinks = parseLinks(r)

	dest := strings.TrimSpace(r.PostFormValue("destination"))
	switch {
	case strings.HasPrefix(dest, "https://"):
		dest = strings.TrimPrefix(dest, "https://")
		if h.UpstreamScheme == "http" {
			h.UpstreamScheme = "https"
		}
	case strings.HasPrefix(dest, "http://"):
		dest = strings.TrimPrefix(dest, "http://")
	}
	h.Destination = strings.TrimRight(dest, "/")

	var err error
	h.Domains, err = parseDomains(r.PostFormValue("domains"))
	if err != nil {
		h.Domains = r.PostFormValue("domains")
		return err
	}
	if h.Destination == "" || !destinationRe.MatchString(h.Destination) {
		return i18n.Errorf("hosts.err.proxy_destination")
	}
	return validateBadge(h.Badge)
}

func (s *Server) proxySave(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := models.ProxyHost{ID: id}
	err := parseProxyForm(r, &h)
	favs, ferr := parseFavicons(r, h.DomainList())
	if err == nil {
		err = ferr
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.proxy_saved", h.Domains), func(tx *models.Store) error {
			var old []string
			if id > 0 {
				cur, err := tx.GetProxyHost(id)
				if err != nil {
					return err
				}
				old = cur.DomainList()
			}
			if err := checkHostCert(tx, h.HostLinks, h.DomainList()); err != nil {
				return err
			}
			if err := tx.SaveProxyHost(&h); err != nil {
				return err
			}
			return saveFavicons(tx, old, h.DomainList(), favs)
		})
	}
	if err != nil {
		d, derr := s.hostFormData(models.HostProxy, id == 0)
		if derr != nil {
			s.serverError(w, r, derr)
			return
		}
		d.Proxy, d.Error = h, s.errText(r, err)
		d.Favicons = faviconFields(h.DomainList(), favs)
		s.fragment(w, r, http.StatusUnprocessableEntity, "proxy_form", d)
		return
	}
	s.health.Kick()
	s.flashResult(w, r, s.T(r, "flash.proxy_saved", h.Domains), warning)
	ajaxRedirect(w, "/hosts/proxy")
}

func (s *Server) proxyToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	h, err := s.store.GetProxyHost(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	state := map[bool]string{true: "enabled", false: "disabled"}[!h.Enabled]
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.proxy_"+state, h.Domains), func(tx *models.Store) error {
		return tx.SetProxyHostEnabled(id, !h.Enabled)
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.proxy_"+state, h.Domains), warning)
		s.health.Kick()
	}
	http.Redirect(w, r, localPath(r.PostFormValue("back"), "/hosts/proxy"), http.StatusSeeOther)
}

func (s *Server) proxyDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	h, err := s.store.GetProxyHost(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.proxy_deleted", h.Domains), func(tx *models.Store) error {
		if err := tx.DeleteProxyHost(id); err != nil {
			return err
		}
		return tx.DeleteFaviconURLs(h.DomainList())
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.proxy_deleted", h.Domains), warning)
	}
	http.Redirect(w, r, "/hosts/proxy", http.StatusSeeOther)
}

// ---- redirect hosts ----

func (s *Server) redirectList(w http.ResponseWriter, r *http.Request) {
	d, err := s.hostListData()
	if err == nil {
		d.RedirectHosts, err = s.store.ListRedirectHosts()
	}
	if err == nil {
		err = s.setRows(r, &d, models.HostRedirect)
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, http.StatusOK, "redirect_list", s.T(r, "nav.redirect_hosts"), "redirect", d)
}

func (s *Server) redirectForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.hostFormData(models.HostRedirect, id == 0)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if id == 0 {
		d.Redirect = models.RedirectHost{Scheme: "auto", ForwardScheme: "auto", StatusCode: 301, PreservePath: true, Enabled: true}
	} else if d.Redirect, err = s.store.GetRedirectHost(id); err != nil {
		http.NotFound(w, r)
		return
	}
	if d.Favicons, err = s.hostFaviconFields(d.Redirect.DomainList()); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.fragment(w, r, http.StatusOK, "redirect_form", d)
}

func parseRedirectForm(r *http.Request, h *models.RedirectHost) error {
	h.Scheme = oneOf(r.PostFormValue("scheme"), "auto", "auto", "http", "https")
	h.ForwardScheme = oneOf(r.PostFormValue("forward_scheme"), "auto", "auto", "http", "https")
	h.Target = strings.TrimSpace(r.PostFormValue("target"))
	h.PreservePath = r.PostFormValue("preserve_path") == "on"
	h.Enabled = r.PostFormValue("enabled") == "on"
	h.HostLinks = parseLinks(r)
	h.StatusCode, _ = strconv.Atoi(r.PostFormValue("status_code"))

	var err error
	h.Domains, err = parseDomains(r.PostFormValue("domains"))
	if err != nil {
		h.Domains = r.PostFormValue("domains")
		return err
	}
	validCode := false
	for _, c := range redirectCodes {
		validCode = validCode || c == h.StatusCode
	}
	if !validCode {
		return i18n.Errorf("hosts.err.status_code")
	}
	if h.StatusCode >= 300 && h.StatusCode < 400 && (h.Target == "" || !targetRe.MatchString(h.Target)) {
		return i18n.Errorf("hosts.err.redirect_destination")
	}
	return validateBadge(h.Badge)
}

func (s *Server) redirectSave(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := models.RedirectHost{ID: id}
	err := parseRedirectForm(r, &h)
	favs, ferr := parseFavicons(r, h.DomainList())
	if err == nil {
		err = ferr
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.redirect_saved", h.Domains), func(tx *models.Store) error {
			var old []string
			if id > 0 {
				cur, err := tx.GetRedirectHost(id)
				if err != nil {
					return err
				}
				old = cur.DomainList()
			}
			if err := checkHostCert(tx, h.HostLinks, h.DomainList()); err != nil {
				return err
			}
			if err := tx.SaveRedirectHost(&h); err != nil {
				return err
			}
			return saveFavicons(tx, old, h.DomainList(), favs)
		})
	}
	if err != nil {
		d, derr := s.hostFormData(models.HostRedirect, id == 0)
		if derr != nil {
			s.serverError(w, r, derr)
			return
		}
		d.Redirect, d.Error = h, s.errText(r, err)
		d.Favicons = faviconFields(h.DomainList(), favs)
		s.fragment(w, r, http.StatusUnprocessableEntity, "redirect_form", d)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.redirect_saved", h.Domains), warning)
	ajaxRedirect(w, "/hosts/redirect")
}

func (s *Server) redirectToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	h, err := s.store.GetRedirectHost(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	state := map[bool]string{true: "enabled", false: "disabled"}[!h.Enabled]
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.redirect_"+state, h.Domains), func(tx *models.Store) error {
		return tx.SetRedirectHostEnabled(id, !h.Enabled)
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.redirect_"+state, h.Domains), warning)
	}
	http.Redirect(w, r, localPath(r.PostFormValue("back"), "/hosts/redirect"), http.StatusSeeOther)
}

func (s *Server) redirectDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	h, err := s.store.GetRedirectHost(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.redirect_deleted", h.Domains), func(tx *models.Store) error {
		if err := tx.DeleteRedirectHost(id); err != nil {
			return err
		}
		return tx.DeleteFaviconURLs(h.DomainList())
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.redirect_deleted", h.Domains), warning)
	}
	http.Redirect(w, r, "/hosts/redirect", http.StatusSeeOther)
}

// ---- file hosts ----

// defaultFolder is the folder of a file host whose folder field is empty.
func defaultFolder(domains []string) string {
	if len(domains) == 0 {
		return ""
	}
	return strings.NewReplacer("*", "wildcard", ":", "_").Replace(strings.ToLower(domains[0]))
}

// ensureFolder creates the folder of a file host when the file server root is
// also reachable from CPM; a root CPM cannot see is left to the user.
func ensureFolder(st models.Settings, folder string) error {
	root := filepath.FromSlash(st.FileRoot() + "/")
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil
	}
	return os.MkdirAll(filepath.Join(root, filepath.FromSlash(folder)), 0o755)
}

func (s *Server) fileList(w http.ResponseWriter, r *http.Request) {
	d, err := s.hostListData()
	if err == nil {
		d.FileHosts, err = s.store.ListFileHosts()
	}
	if err == nil {
		err = s.setRows(r, &d, models.HostFile)
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, http.StatusOK, "file_list", s.T(r, "nav.file_hosts"), "file", d)
}

func (s *Server) fileForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.hostFormData(models.HostFile, id == 0)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if id == 0 {
		d.File = models.FileHost{Scheme: "auto", Browse: true, Enabled: true}
	} else if d.File, err = s.store.GetFileHost(id); err != nil {
		http.NotFound(w, r)
		return
	}
	if d.Favicons, err = s.hostFaviconFields(d.File.DomainList()); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.fragment(w, r, http.StatusOK, "file_form", d)
}

func parseFileForm(r *http.Request, h *models.FileHost) error {
	h.Scheme = oneOf(r.PostFormValue("scheme"), "auto", "auto", "http", "https")
	h.Folder = strings.Trim(strings.TrimSpace(r.PostFormValue("folder")), "/")
	h.Browse = r.PostFormValue("browse") == "on"
	h.Enabled = r.PostFormValue("enabled") == "on"
	h.HostLinks = parseLinks(r)
	optErr := parseFileOptions(r, &h.FileHostOptions)

	var err error
	h.Domains, err = parseDomains(r.PostFormValue("domains"))
	if err != nil {
		h.Domains = r.PostFormValue("domains")
		return err
	}
	if h.Folder == "" {
		h.Folder = defaultFolder(h.DomainList())
	}
	if !models.ValidFolder(h.Folder) {
		return i18n.Errorf("hosts.err.file_folder", strconv.Quote(h.Folder))
	}
	if optErr != nil {
		return optErr
	}
	return validateBadge(h.Badge)
}

// fileNameArgRe is one hide/index entry: a single Caddyfile token that cannot
// open a block, start a comment or contain a placeholder.
var fileNameArgRe = regexp.MustCompile("^[^\\s\"'`{}\\\\#]+$")

const maxFileOptionLimit = 1000000

func parseFileOptions(r *http.Request, o *models.FileHostOptions) error {
	o.Hide = strings.Join(models.FileHostOptions{Hide: r.PostFormValue("hide")}.HideList(), "\n")
	o.IndexFiles = strings.Join(models.FileHostOptions{IndexFiles: r.PostFormValue("index_files")}.IndexList(), " ")
	o.DisableCanonicalURIs = r.PostFormValue("disable_canonical_uris") == "on"
	o.RevealSymlinks = r.PostFormValue("reveal_symlinks") == "on"
	o.SortBy = oneOf(r.PostFormValue("sort_by"), "", "name", "namedirfirst", "size", "time")
	o.SortOrder = oneOf(r.PostFormValue("sort_order"), "", "asc", "desc")
	o.Layout = oneOf(r.PostFormValue("layout"), "", "list", "grid")
	o.Template = strings.TrimSpace(r.PostFormValue("template"))
	if !models.ValidFileTemplate(o.Template) {
		bad := o.Template
		o.Template = ""
		return i18n.Errorf("hosts.err.file_template", strconv.Quote(bad))
	}

	for _, name := range append(o.HideList(), o.IndexList()...) {
		if !fileNameArgRe.MatchString(name) {
			return i18n.Errorf("hosts.err.file_option", strconv.Quote(name))
		}
	}
	var err error
	if o.FileLimit, err = parseFileLimit(r.PostFormValue("file_limit")); err != nil {
		return err
	}
	o.PageLimit, err = parseFileLimit(r.PostFormValue("page_limit"))
	return err
}

func parseFileLimit(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > maxFileOptionLimit {
		return 0, i18n.Errorf("hosts.err.file_limit", strconv.Quote(raw))
	}
	return n, nil
}

func (s *Server) fileSave(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := models.FileHost{ID: id}
	err := parseFileForm(r, &h)
	favs, ferr := parseFavicons(r, h.DomainList())
	if err == nil {
		err = ferr
	}
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.file_saved", h.Domains), func(tx *models.Store) error {
			var old []string
			if id > 0 {
				cur, err := tx.GetFileHost(id)
				if err != nil {
					return err
				}
				old = cur.DomainList()
			}
			if err := checkHostCert(tx, h.HostLinks, h.DomainList()); err != nil {
				return err
			}
			if err := tx.SaveFileHost(&h); err != nil {
				return err
			}
			return saveFavicons(tx, old, h.DomainList(), favs)
		})
	}
	if err != nil {
		d, derr := s.hostFormData(models.HostFile, id == 0)
		if derr != nil {
			s.serverError(w, r, derr)
			return
		}
		d.File, d.Error = h, s.errText(r, err)
		d.Favicons = faviconFields(h.DomainList(), favs)
		s.fragment(w, r, http.StatusUnprocessableEntity, "file_form", d)
		return
	}
	if warning == nil {
		st, serr := s.store.GetSettings()
		if serr == nil {
			serr = ensureFolder(st, h.Folder)
		}
		if serr != nil {
			warning = i18n.Errorf("file.mkdir_failed", st.FilePath(h.Folder), serr)
		}
	}
	s.flashResult(w, r, s.T(r, "flash.file_saved", h.Domains), warning)
	ajaxRedirect(w, "/hosts/file")
}

func (s *Server) fileToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	h, err := s.store.GetFileHost(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	state := map[bool]string{true: "enabled", false: "disabled"}[!h.Enabled]
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.file_"+state, h.Domains), func(tx *models.Store) error {
		return tx.SetFileHostEnabled(id, !h.Enabled)
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.file_"+state, h.Domains), warning)
	}
	http.Redirect(w, r, localPath(r.PostFormValue("back"), "/hosts/file"), http.StatusSeeOther)
}

func (s *Server) fileDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	h, err := s.store.GetFileHost(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.file_deleted", h.Domains), func(tx *models.Store) error {
		if err := tx.DeleteFileHost(id); err != nil {
			return err
		}
		return tx.DeleteFaviconURLs(h.DomainList())
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.file_deleted", h.Domains), warning)
	}
	http.Redirect(w, r, "/hosts/file", http.StatusSeeOther)
}
