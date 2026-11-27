package web

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cpm/internal/caddy"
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
	HeaderNames   map[int64]string
	SnippetNames  map[int64]string
	ShowFavicons  bool
	Favicons      map[string]string
}

// faviconField is one row of the custom favicon fields in a host form.
type faviconField struct {
	Domain, URL string
}

type hostFormData struct {
	Kind          string
	Proxy         models.ProxyHost
	Redirect      models.RedirectHost
	IsNew         bool
	HeaderSets    []models.Set
	Snippets      []models.Set
	Plugins       []pluginOption
	RedirectCodes []int
	ShowFavicons  bool
	Favicons      []faviconField
	Error         string
}

// Links returns the links of the host being edited.
func (d hostFormData) Links() models.HostLinks {
	if d.Kind == models.HostRedirect {
		return d.Redirect.HostLinks
	}
	return d.Proxy.HostLinks
}

func (s *Server) hostListData() (hostListData, error) {
	d := hostListData{HeaderNames: map[int64]string{}, SnippetNames: map[int64]string{}}
	headers, err := s.store.ListSets(models.KindHeaderSets)
	if err != nil {
		return d, err
	}
	for _, st := range headers {
		d.HeaderNames[st.ID] = st.Name
	}
	snippets, err := s.store.ListSets(models.KindSnippets)
	if err != nil {
		return d, err
	}
	for _, st := range snippets {
		d.SnippetNames[st.ID] = st.Name
	}
	if d.ShowFavicons, err = s.faviconsEnabled(); err != nil || !d.ShowFavicons {
		return d, err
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
	if d.ShowFavicons, err = s.faviconsEnabled(); err != nil {
		return d, err
	}
	if d.HeaderSets, err = s.store.ListSets(models.KindHeaderSets); err != nil {
		return d, err
	}
	if d.Snippets, err = s.store.ListSets(models.KindSnippets); err != nil {
		return d, err
	}
	plugins, err := s.store.ListPlugins()
	if err != nil {
		return d, err
	}
	for _, def := range caddy.Plugins {
		if def.PerHost && plugins[def.Key].Enabled {
			d.Plugins = append(d.Plugins, pluginOption{Key: def.Key, Name: def.Name, ApplyAll: plugins[def.Key].ApplyAll})
		}
	}
	return d, nil
}

func parseLinks(r *http.Request) models.HostLinks {
	l := models.HostLinks{
		HeaderSetIDs: formIDs(r, "header_sets"),
		SnippetIDs:   formIDs(r, "snippets"),
	}
	for _, k := range r.PostForm["plugins"] {
		if _, ok := caddy.PluginByKey(k); ok {
			l.Plugins = append(l.Plugins, k)
		}
	}
	return l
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
	return nil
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
	return nil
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
