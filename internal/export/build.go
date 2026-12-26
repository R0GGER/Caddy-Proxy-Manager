package export

import (
	"time"

	"cpm/internal/models"
)

// Build reads the whole configuration from the store. caddyfile is the
// generated config, stored for reference. Without includeSecrets the bundle
// has no secrets and no caddyfile.
func Build(s *models.Store, caddyfile string, includeSecrets bool) (Bundle, error) {
	b := Bundle{Version: Version, ExportedAt: time.Now().Unix(), Caddyfile: caddyfile, Settings: map[string]string{}}

	kv, err := s.SettingValues()
	if err != nil {
		return b, err
	}
	for _, k := range SettingKeys {
		if v, ok := kv[k]; ok {
			b.Settings[k] = v
		}
	}

	headers, err := s.ListSets(models.KindHeaderSets)
	if err != nil {
		return b, err
	}
	snippets, err := s.ListSets(models.KindSnippets)
	if err != nil {
		return b, err
	}
	headerNames, snippetNames := map[int64]string{}, map[int64]string{}
	b.HeaderSets, b.Snippets = []Set{}, []Set{}
	for _, st := range headers {
		headerNames[st.ID] = st.Name
		b.HeaderSets = append(b.HeaderSets, toSet(st))
	}
	for _, st := range snippets {
		snippetNames[st.ID] = st.Name
		b.Snippets = append(b.Snippets, toSet(st))
	}

	plugins, err := s.ListPlugins()
	if err != nil {
		return b, err
	}
	b.Plugins = []Plugin{}
	for _, p := range plugins {
		b.Plugins = append(b.Plugins, Plugin{Key: p.Key, Enabled: p.Enabled, ApplyAll: p.ApplyAll, Settings: p.Settings})
	}
	sortBy(b.Plugins, func(p Plugin) string { return p.Key })

	certs, err := s.ListCertificates()
	if err != nil {
		return b, err
	}
	certNames := map[int64]string{}
	b.Certificates = []Certificate{}
	for _, c := range certs {
		certNames[c.ID] = c.Name
		b.Certificates = append(b.Certificates, Certificate{
			Name: c.Name, CertPEM: c.CertPEM, ChainPEM: c.ChainPEM, KeyPEM: c.KeyPEM,
			Domains: c.Domains, Issuer: c.Issuer, NotBefore: c.NotBefore, NotAfter: c.NotAfter,
		})
	}

	users, err := s.ListUsers()
	if err != nil {
		return b, err
	}
	emails := map[int64]string{}
	b.Users = []User{}
	for _, u := range users {
		emails[u.ID] = u.Email
		b.Users = append(b.Users, User{
			Email: u.Email, Name: u.Name, PasswordHash: u.PasswordHash, IsAdmin: u.IsAdmin,
			Language: u.Language, Theme: u.Theme, HostSort: u.HostSort,
		})
	}

	groups, err := s.ListGroups()
	if err != nil {
		return b, err
	}
	groupNames := map[int64]string{}
	b.Groups = []Group{}
	for _, g := range groups {
		groupNames[g.ID] = g.Name
		b.Groups = append(b.Groups, Group{Name: g.Name, Description: g.Description, Members: names(g.MemberIDs, emails)})
	}

	rules, err := s.ListAccessRules()
	if err != nil {
		return b, err
	}
	ruleNames := map[int64]string{}
	b.AccessRules = []AccessRule{}
	for _, r := range rules {
		ruleNames[r.ID] = r.Name
		b.AccessRules = append(b.AccessRules, AccessRule{
			Name: r.Name, Description: r.Description, AuthMode: r.AuthMode, PasswordHash: r.PasswordHash,
			Satisfy: r.Satisfy, AllowIPs: r.AllowIPs, DenyIPs: r.DenyIPs,
			ApplyAll: r.ApplyAll, Users: names(r.UserIDs, emails), Groups: names(r.GroupIDs, groupNames),
		})
	}

	links := func(l models.HostLinks) Links {
		var badge *Badge
		if l.Badge.HasBadge() {
			b := toBadge(l.Badge)
			badge = &b
		}
		return Links{
			Badge:               badge,
			HeaderSets:          names(l.HeaderSetIDs, headerNames),
			Snippets:            names(l.SnippetIDs, snippetNames),
			Plugins:             l.Plugins,
			ExcludedHeaderSets:  names(l.ExcludedHeaderSetIDs, headerNames),
			ExcludedSnippets:    names(l.ExcludedSnippetIDs, snippetNames),
			ExcludedPlugins:     l.ExcludedPlugins,
			Certificate:         certNames[l.CertificateID],
			AccessRules:         names(l.AccessRuleIDs, ruleNames),
			ExcludedAccessRules: names(l.ExcludedAccessRuleIDs, ruleNames),
			SessionHours:        l.SessionHours,
			SessionRemember:     l.SessionRemember,
		}
	}

	proxies, err := s.ListProxyHosts()
	if err != nil {
		return b, err
	}
	b.ProxyHosts = []ProxyHost{}
	for _, h := range proxies {
		b.ProxyHosts = append(b.ProxyHosts, ProxyHost{
			Domains: h.Domains, Scheme: h.Scheme, UpstreamScheme: h.UpstreamScheme, Destination: h.Destination,
			Enabled: h.Enabled, ExtraConfig: h.ExtraConfig, Position: h.Position, Links: links(h.HostLinks),
		})
	}

	redirects, err := s.ListRedirectHosts()
	if err != nil {
		return b, err
	}
	b.RedirectHosts = []RedirectHost{}
	for _, h := range redirects {
		b.RedirectHosts = append(b.RedirectHosts, RedirectHost{
			Domains: h.Domains, Scheme: h.Scheme, ForwardScheme: h.ForwardScheme, Target: h.Target,
			StatusCode: h.StatusCode, PreservePath: h.PreservePath, Enabled: h.Enabled, Position: h.Position, Links: links(h.HostLinks),
		})
	}

	files, err := s.ListFileHosts()
	if err != nil {
		return b, err
	}
	b.FileHosts = []FileHost{}
	for _, h := range files {
		o := h.FileHostOptions
		b.FileHosts = append(b.FileHosts, FileHost{
			Domains: h.Domains, Scheme: h.Scheme, Folder: h.Folder, Browse: h.Browse, Enabled: h.Enabled,
			Hide: o.Hide, IndexFiles: o.IndexFiles, DisableCanonicalURIs: o.DisableCanonicalURIs,
			RevealSymlinks: o.RevealSymlinks, SortBy: o.SortBy, SortOrder: o.SortOrder, FileLimit: o.FileLimit,
			Layout: o.Layout, PageLimit: o.PageLimit, Template: o.Template, Position: h.Position, Links: links(h.HostLinks),
		})
	}

	seps, err := s.ListSeparators("")
	if err != nil {
		return b, err
	}
	for _, sep := range seps {
		b.Separators = append(b.Separators, Separator{HostType: sep.HostType, Position: sep.Position, Label: sep.Label, Color: sep.Color})
	}
	if !includeSecrets {
		b.omitSecrets()
	}
	return b, nil
}

// names maps IDs to names, sorted, and drops IDs without a name.
func names(ids []int64, byID map[int64]string) []string {
	var out []string
	for _, id := range ids {
		if n, ok := byID[id]; ok {
			out = append(out, n)
		}
	}
	sortBy(out, func(s string) string { return s })
	return out
}
