package export

import (
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// MaxSize is the largest bundle Parse accepts, in bytes.
const MaxSize = 20 << 20

var setNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var (
	authModes     = []string{models.AuthNone, models.AuthUser, models.AuthPassword}
	satisfyModes  = []string{models.SatisfyAll, models.SatisfyAny, models.SatisfyLogin}
	hostSchemes   = []string{"auto", "http", "https"}
	upstreamModes = []string{"http", "https", "https_insecure"}
	hostTypes     = []string{models.HostProxy, models.HostRedirect, models.HostFile}
)

// Parse reads and checks a bundle; nothing is written.
func Parse(r io.Reader) (Bundle, error) {
	var b Bundle
	data, err := io.ReadAll(io.LimitReader(r, MaxSize+1))
	if err != nil {
		return b, err
	}
	if len(data) > MaxSize {
		return b, i18n.Errorf("backup.err_too_large", MaxSize>>20)
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return b, i18n.Errorf("backup.err_json", err)
	}
	if b.Version < 1 {
		return b, i18n.Errorf("backup.err_not_bundle")
	}
	if b.Version > Version {
		return b, i18n.Errorf("backup.err_version", b.Version, Version)
	}
	return b, b.validate()
}

func (b Bundle) validate() error {
	seen := map[string]bool{}
	unique := func(key string) error {
		if seen[key] {
			return i18n.Errorf("backup.err_duplicate", strconv.Quote(key[strings.IndexByte(key, ':')+1:]))
		}
		seen[key] = true
		return nil
	}

	for _, st := range append(slices.Clone(b.HeaderSets), b.Snippets...) {
		if !setNameRe.MatchString(st.Name) {
			return i18n.Errorf("import.invalid_set_name", strconv.Quote(st.Name))
		}
		if err := unique("set:" + st.Name); err != nil {
			return err
		}
	}
	for _, p := range b.Plugins {
		if err := unique("plugin:" + p.Key); err != nil {
			return err
		}
	}
	for _, c := range b.Certificates {
		if strings.TrimSpace(c.Name) == "" || c.CertPEM == "" || (c.KeyPEM == "" && !b.SecretsOmitted) {
			return i18n.Errorf("backup.err_invalid_certificate", strconv.Quote(c.Name))
		}
		if err := unique("cert:" + c.Name); err != nil {
			return err
		}
	}
	for _, u := range b.Users {
		// An invited user has no password yet.
		if strings.TrimSpace(u.Email) == "" {
			return i18n.Errorf("backup.err_invalid_user", strconv.Quote(u.Email))
		}
		if err := unique("user:" + strings.ToLower(u.Email)); err != nil {
			return err
		}
	}
	for _, g := range b.Groups {
		if strings.TrimSpace(g.Name) == "" {
			return i18n.Errorf("backup.err_invalid_group", `""`)
		}
		if err := unique("group:" + strings.ToLower(g.Name)); err != nil {
			return err
		}
	}
	for _, r := range b.AccessRules {
		if strings.TrimSpace(r.Name) == "" || !slices.Contains(authModes, r.AuthMode) || !slices.Contains(satisfyModes, r.Satisfy) {
			return i18n.Errorf("backup.err_invalid_rule", strconv.Quote(r.Name))
		}
		if err := unique("rule:" + strings.ToLower(r.Name)); err != nil {
			return err
		}
	}
	for _, h := range b.ProxyHosts {
		if len(models.SplitList(h.Domains)) == 0 || h.Destination == "" ||
			!slices.Contains(hostSchemes, h.Scheme) || !slices.Contains(upstreamModes, h.UpstreamScheme) {
			return i18n.Errorf("backup.err_invalid_proxy", strconv.Quote(h.Domains))
		}
		if err := unique("proxy:" + caddy.DomainKey(h.Domains)); err != nil {
			return err
		}
	}
	for _, h := range b.RedirectHosts {
		if len(models.SplitList(h.Domains)) == 0 || !slices.Contains(hostSchemes, h.Scheme) || !slices.Contains(hostSchemes, h.ForwardScheme) {
			return i18n.Errorf("backup.err_invalid_redirect", strconv.Quote(h.Domains))
		}
		if err := unique("redirect:" + caddy.DomainKey(h.Domains)); err != nil {
			return err
		}
	}
	for _, h := range b.FileHosts {
		if len(models.SplitList(h.Domains)) == 0 || !slices.Contains(hostSchemes, h.Scheme) ||
			!models.ValidFolder(h.Folder) || !models.ValidFileTemplate(h.Template) {
			return i18n.Errorf("backup.err_invalid_file", strconv.Quote(h.Domains))
		}
		if err := unique("file:" + caddy.DomainKey(h.Domains)); err != nil {
			return err
		}
	}
	for _, sep := range b.Separators {
		if !slices.Contains(hostTypes, sep.HostType) || strings.TrimSpace(sep.Label) == "" {
			return i18n.Errorf("backup.err_invalid_separator", strconv.Quote(sep.Label))
		}
	}
	return nil
}

// Stats counts what Apply wrote.
type Stats struct {
	HeaderSets, Snippets, Plugins, Certificates, Users, Groups, AccessRules int
	ProxyHosts, RedirectHosts, FileHosts                                    int
	// Warnings are references to unknown items that were skipped.
	Warnings []error
	// MissingSecrets are what the administrator still has to fill in after
	// importing a bundle without secrets.
	MissingSecrets []error
}

// SetNames are the header sets and snippets of the bundle, for
// caddy.Applier.Mutate to validate.
func (b Bundle) SetNames() []string {
	var out []string
	for _, st := range append(slices.Clone(b.HeaderSets), b.Snippets...) {
		out = append(out, st.Name)
	}
	return out
}

type applier struct {
	tx      *models.Store
	b       Bundle
	replace bool
	// current is the logged-in user, who is never deleted or demoted.
	current int64
	stats   Stats

	// Name to ID of what exists after each step; users, groups and rules
	// by lower-case name, as the database compares them without case.
	certIDs, userIDs, groupIDs, ruleIDs, headerIDs, snippetIDs map[string]int64
	// positions maps the host type to the bundle position of each saved host by ID.
	positions map[string]map[int64]int64
	// skippedCerts are the certificates left out for lack of a private key.
	skippedCerts map[string]bool
}

// Apply writes the bundle into the store. With merge, items are matched by
// name (hosts by their domains) and updated or added; with replace, items
// missing from the bundle are deleted as well.
func Apply(tx *models.Store, b Bundle, mode caddy.ImportMode, currentUserID int64) (Stats, error) {
	if mode != caddy.ImportMerge && mode != caddy.ImportReplace {
		return Stats{}, i18n.Errorf("import.unknown_mode", strconv.Quote(string(mode)))
	}
	a := &applier{tx: tx, b: b, replace: mode == caddy.ImportReplace, current: currentUserID,
		positions: map[string]map[int64]int64{}, skippedCerts: map[string]bool{}}
	for _, kind := range hostTypes {
		a.positions[kind] = map[int64]int64{}
	}
	for _, step := range []func() error{
		a.settings, a.plugins, a.certificates, a.users, a.groups, a.accessRules, a.sets,
		a.proxyHosts, a.redirectHosts, a.fileHosts, a.order, a.disablePlugins,
	} {
		if err := step(); err != nil {
			return a.stats, err
		}
	}
	return a.stats, nil
}

func (a *applier) warn(key string, args ...any) {
	a.stats.Warnings = append(a.stats.Warnings, i18n.Errorf(key, args...))
}

// resolve maps names to IDs; unknown names are skipped with a warning.
func (a *applier) resolve(names []string, ids map[string]int64, fold bool, owner string) []int64 {
	var out []int64
	for _, n := range names {
		k := n
		if fold {
			k = strings.ToLower(n)
		}
		if id, ok := ids[k]; ok {
			out = append(out, id)
		} else {
			a.warn("backup.warn_reference", owner, strconv.Quote(n))
		}
	}
	return out
}

func (a *applier) settings() error {
	if a.b.Settings == nil {
		return nil
	}
	keys := make([]string, 0, len(a.b.Settings))
	for k := range a.b.Settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !settingKey(k) {
			a.warn("backup.warn_setting", k)
		}
	}
	if err := a.keepSettings(); err != nil {
		return err
	}
	for _, k := range SettingKeys {
		v, ok := a.b.Settings[k]
		if !ok && !a.replace {
			continue
		}
		if err := a.tx.SetSetting(k, v); err != nil {
			return err
		}
	}
	return a.missingSettings()
}

func (a *applier) plugins() error {
	existing, err := a.tx.ListPlugins()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, p := range a.b.Plugins {
		def, ok := caddy.PluginByKey(p.Key)
		if !ok {
			a.warn("backup.warn_plugin", p.Key)
			continue
		}
		settings := p.Settings
		if settings == nil {
			settings = map[string]string{}
		}
		if a.b.SecretsOmitted {
			for k, v := range existing[p.Key].Settings {
				if !def.PublicSetting(k) {
					settings[k] = a.keepSecret(settings[k], v)
				}
			}
		}
		applyAll := p.ApplyAll || (a.b.Version < 2 && def.IsDNS())
		if err := a.tx.SavePlugin(models.Plugin{Key: p.Key, Enabled: p.Enabled, ApplyAll: applyAll, Settings: settings}); err != nil {
			return err
		}
		seen[p.Key] = true
		a.stats.Plugins++
	}
	if a.replace {
		for key := range existing {
			if !seen[key] {
				if err := a.tx.SavePlugin(models.Plugin{Key: key, ApplyAll: slices.Contains(caddy.DNSKeys(), key), Settings: map[string]string{}}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (a *applier) pluginKeys(keys []string, owner string) []string {
	var out []string
	for _, k := range keys {
		if _, ok := caddy.PluginByKey(k); ok {
			out = append(out, k)
		} else {
			a.warn("backup.warn_reference", owner, strconv.Quote(k))
		}
	}
	return out
}

func (a *applier) certificates() error {
	existing, err := a.tx.ListCertificates()
	if err != nil {
		return err
	}
	byName := map[string]models.Certificate{}
	for _, c := range existing {
		if _, dup := byName[c.Name]; !dup {
			byName[c.Name] = c
		}
	}
	keep := map[int64]bool{}
	for _, c := range a.b.Certificates {
		cur := byName[c.Name]
		if c.KeyPEM == "" {
			// Without its key only a certificate that is already here is of
			// use; it stays as it is, so certificate and key keep matching.
			if cur.ID != 0 {
				keep[cur.ID] = true
			} else {
				a.skippedCerts[c.Name] = true
				a.missing("backup.secret_certificate", strconv.Quote(c.Name))
			}
			continue
		}
		cur.Name, cur.CertPEM, cur.ChainPEM, cur.KeyPEM = c.Name, c.CertPEM, c.ChainPEM, c.KeyPEM
		cur.Domains, cur.Issuer, cur.NotBefore, cur.NotAfter = c.Domains, c.Issuer, c.NotBefore, c.NotAfter
		if err := a.tx.SaveCertificate(&cur); err != nil {
			return err
		}
		keep[cur.ID] = true
		a.stats.Certificates++
	}
	if a.replace {
		for _, c := range existing {
			if !keep[c.ID] {
				if err := a.tx.DeleteCertificate(c.ID); err != nil {
					return err
				}
			}
		}
	}
	certs, err := a.tx.ListCertificates()
	if err != nil {
		return err
	}
	a.certIDs = map[string]int64{}
	for _, c := range certs {
		if _, dup := a.certIDs[c.Name]; !dup {
			a.certIDs[c.Name] = c.ID
		}
	}
	return nil
}

// What an import does to an administrator account, for AdminChange.Kind.
const (
	AdminNew      = "new"      // a new account
	AdminPromoted = "promoted" // an existing user becomes administrator
	AdminPassword = "password" // an existing administrator gets another password
)

// AdminChange is an account that an import gives access to CPM, or whose
// access it changes.
type AdminChange struct {
	Email, Name string
	Kind        string
}

// AdminChanges lists what Apply would do to administrator accounts, in either
// mode; nothing is written. It matches users like applier.users.
func AdminChanges(s *models.Store, b Bundle, currentUserID int64) ([]AdminChange, error) {
	existing, err := s.ListUsers()
	if err != nil {
		return nil, err
	}
	byEmail := map[string]models.User{}
	for _, u := range existing {
		byEmail[strings.ToLower(u.Email)] = u
	}
	var out []AdminChange
	for _, u := range b.Users {
		cur := byEmail[strings.ToLower(u.Email)]
		if !u.IsAdmin || (cur.ID != 0 && cur.ID == currentUserID) {
			continue
		}
		c := AdminChange{Email: strings.TrimSpace(u.Email), Name: u.Name}
		switch {
		case cur.ID == 0:
			c.Kind = AdminNew
		case !cur.IsAdmin:
			c.Kind = AdminPromoted
		case u.PasswordHash != cur.PasswordHash && !(b.SecretsOmitted && u.PasswordHash == ""):
			c.Kind = AdminPassword
		default:
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

func (a *applier) users() error {
	existing, err := a.tx.ListUsers()
	if err != nil {
		return err
	}
	byEmail := map[string]models.User{}
	for _, u := range existing {
		byEmail[strings.ToLower(u.Email)] = u
	}
	keep := map[int64]bool{a.current: true}
	noPassword := 0
	for _, u := range a.b.Users {
		cur := byEmail[strings.ToLower(u.Email)]
		if cur.ID != 0 && cur.ID == a.current {
			// The logged-in user keeps the password and admin role.
			cur.Name, cur.Language, cur.Theme = u.Name, u.Language, u.Theme
		} else {
			cur.Email, cur.Name, cur.PasswordHash = strings.TrimSpace(u.Email), u.Name, a.keepSecret(u.PasswordHash, cur.PasswordHash)
			cur.IsAdmin, cur.Language, cur.Theme = u.IsAdmin, u.Language, u.Theme
		}
		if a.b.SecretsOmitted && cur.ID == 0 && cur.PasswordHash == "" {
			noPassword++
		}
		if err := a.tx.SaveUser(&cur); err != nil {
			return err
		}
		if u.HostSort != "" || a.replace {
			if err := a.tx.SetUserHostSort(cur.ID, u.HostSort); err != nil {
				return err
			}
		}
		keep[cur.ID] = true
		a.stats.Users++
	}
	if noPassword > 0 {
		a.missing("backup.secret_users", noPassword)
	}
	if a.replace {
		for _, u := range existing {
			if !keep[u.ID] {
				if err := a.tx.DeleteUser(u.ID); err != nil {
					return err
				}
			}
		}
	}
	if n, err := a.tx.CountAdmins(); err != nil {
		return err
	} else if n == 0 {
		return i18n.Errorf("backup.err_no_admin")
	}
	users, err := a.tx.ListUsers()
	if err != nil {
		return err
	}
	a.userIDs = map[string]int64{}
	for _, u := range users {
		a.userIDs[strings.ToLower(u.Email)] = u.ID
	}
	return nil
}

func (a *applier) groups() error {
	existing, err := a.tx.ListGroups()
	if err != nil {
		return err
	}
	byName := map[string]models.Group{}
	for _, g := range existing {
		byName[strings.ToLower(g.Name)] = g
	}
	keep := map[int64]bool{}
	for _, g := range a.b.Groups {
		cur := byName[strings.ToLower(g.Name)]
		cur.Name, cur.Description = g.Name, g.Description
		cur.MemberIDs = a.resolve(g.Members, a.userIDs, true, g.Name)
		if err := a.tx.SaveGroup(&cur); err != nil {
			return err
		}
		keep[cur.ID] = true
		a.stats.Groups++
	}
	if a.replace {
		for _, g := range existing {
			if !keep[g.ID] {
				if err := a.tx.DeleteGroup(g.ID); err != nil {
					return err
				}
			}
		}
	}
	groups, err := a.tx.ListGroups()
	if err != nil {
		return err
	}
	a.groupIDs = map[string]int64{}
	for _, g := range groups {
		a.groupIDs[strings.ToLower(g.Name)] = g.ID
	}
	return nil
}

func (a *applier) accessRules() error {
	existing, err := a.tx.ListAccessRules()
	if err != nil {
		return err
	}
	byName := map[string]models.AccessRule{}
	for _, r := range existing {
		byName[strings.ToLower(r.Name)] = r
	}
	keep := map[int64]bool{}
	for _, r := range a.b.AccessRules {
		cur := byName[strings.ToLower(r.Name)]
		cur.Name, cur.Description, cur.AuthMode, cur.PasswordHash = r.Name, r.Description, r.AuthMode, a.keepSecret(r.PasswordHash, cur.PasswordHash)
		if a.b.SecretsOmitted && cur.AuthMode == models.AuthPassword && cur.PasswordHash == "" {
			a.missing("backup.secret_rule", strconv.Quote(r.Name))
		}
		cur.Satisfy, cur.AllowIPs, cur.DenyIPs = r.Satisfy, r.AllowIPs, r.DenyIPs
		cur.ApplyAll = r.ApplyAll
		cur.UserIDs = a.resolve(r.Users, a.userIDs, true, r.Name)
		cur.GroupIDs = a.resolve(r.Groups, a.groupIDs, true, r.Name)
		if err := a.tx.SaveAccessRule(&cur); err != nil {
			return err
		}
		keep[cur.ID] = true
		a.stats.AccessRules++
	}
	if a.replace {
		for _, r := range existing {
			if !keep[r.ID] {
				if err := a.tx.DeleteAccessRule(r.ID); err != nil {
					return err
				}
			}
		}
	}
	rules, err := a.tx.ListAccessRules()
	if err != nil {
		return err
	}
	a.ruleIDs = map[string]int64{}
	for _, r := range rules {
		a.ruleIDs[strings.ToLower(r.Name)] = r.ID
	}
	return nil
}

func (a *applier) sets() error {
	kinds := []struct {
		kind  models.SetKind
		sets  []Set
		count *int
	}{
		{models.KindHeaderSets, a.b.HeaderSets, &a.stats.HeaderSets},
		{models.KindSnippets, a.b.Snippets, &a.stats.Snippets},
	}
	// Delete first: a name may move from header set to snippet or back.
	if a.replace {
		for _, k := range kinds {
			existing, err := a.tx.ListSets(k.kind)
			if err != nil {
				return err
			}
			for _, st := range existing {
				if !slices.ContainsFunc(k.sets, func(s Set) bool { return s.Name == st.Name }) {
					if err := a.tx.DeleteSet(k.kind, st.ID); err != nil {
						return err
					}
				}
			}
		}
	}
	ids := map[models.SetKind]map[string]int64{}
	for _, k := range kinds {
		existing, err := a.tx.ListSets(k.kind)
		if err != nil {
			return err
		}
		byName := map[string]models.Set{}
		for _, st := range existing {
			byName[st.Name] = st
		}
		for _, s := range k.sets {
			cur := byName[s.Name]
			if taken, err := a.tx.SetNameTaken(s.Name, k.kind, cur.ID); err != nil {
				return err
			} else if taken {
				return i18n.Errorf("sets.name_taken", strconv.Quote(s.Name))
			}
			s.apply(&cur)
			if err := a.tx.SaveSet(k.kind, &cur); err != nil {
				return err
			}
			byName[s.Name] = cur
			*k.count++
		}
		ids[k.kind] = map[string]int64{}
		for name, st := range byName {
			ids[k.kind][name] = st.ID
		}
	}
	a.headerIDs, a.snippetIDs = ids[models.KindHeaderSets], ids[models.KindSnippets]
	return nil
}

func (a *applier) links(l Links, owner string) models.HostLinks {
	out := models.HostLinks{
		HeaderSetIDs:          a.resolve(l.HeaderSets, a.headerIDs, false, owner),
		SnippetIDs:            a.resolve(l.Snippets, a.snippetIDs, false, owner),
		Plugins:               a.pluginKeys(l.Plugins, owner),
		ExcludedHeaderSetIDs:  a.resolve(l.ExcludedHeaderSets, a.headerIDs, false, owner),
		ExcludedSnippetIDs:    a.resolve(l.ExcludedSnippets, a.snippetIDs, false, owner),
		ExcludedPlugins:       a.pluginKeys(l.ExcludedPlugins, owner),
		AccessRuleIDs:         a.resolve(l.AccessRules, a.ruleIDs, true, owner),
		ExcludedAccessRuleIDs: a.resolve(l.ExcludedAccessRules, a.ruleIDs, true, owner),
		SessionHours:          l.SessionHours,
		SessionRemember:       l.SessionRemember,
	}
	if l.Badge != nil {
		out.Badge = l.Badge.model()
	}
	if l.Certificate != "" && !a.skippedCerts[l.Certificate] {
		if ids := a.resolve([]string{l.Certificate}, a.certIDs, false, owner); len(ids) > 0 {
			out.CertificateID = ids[0]
		}
	}
	return out
}

func (a *applier) proxyHosts() error {
	existing, err := a.tx.ListProxyHosts()
	if err != nil {
		return err
	}
	byKey := map[string]models.ProxyHost{}
	for _, h := range existing {
		byKey[caddy.DomainKey(h.Domains)] = h
	}
	keep := map[int64]bool{}
	for _, h := range a.b.ProxyHosts {
		cur := byKey[caddy.DomainKey(h.Domains)]
		cur.Domains, cur.Scheme, cur.UpstreamScheme, cur.Destination = h.Domains, h.Scheme, h.UpstreamScheme, h.Destination
		cur.Enabled, cur.ExtraConfig = h.Enabled, h.ExtraConfig
		cur.HostLinks = a.links(h.Links, h.Domains)
		if err := a.tx.SaveProxyHost(&cur); err != nil {
			return err
		}
		a.positions[models.HostProxy][cur.ID] = h.Position
		keep[cur.ID] = true
		a.stats.ProxyHosts++
	}
	if a.replace {
		for _, h := range existing {
			if !keep[h.ID] {
				if err := a.tx.DeleteProxyHost(h.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (a *applier) redirectHosts() error {
	existing, err := a.tx.ListRedirectHosts()
	if err != nil {
		return err
	}
	byKey := map[string]models.RedirectHost{}
	for _, h := range existing {
		byKey[caddy.DomainKey(h.Domains)] = h
	}
	keep := map[int64]bool{}
	for _, h := range a.b.RedirectHosts {
		cur := byKey[caddy.DomainKey(h.Domains)]
		cur.Domains, cur.Scheme, cur.ForwardScheme, cur.Target = h.Domains, h.Scheme, h.ForwardScheme, h.Target
		cur.StatusCode, cur.PreservePath, cur.Enabled = h.StatusCode, h.PreservePath, h.Enabled
		cur.HostLinks = a.links(h.Links, h.Domains)
		if err := a.tx.SaveRedirectHost(&cur); err != nil {
			return err
		}
		a.positions[models.HostRedirect][cur.ID] = h.Position
		keep[cur.ID] = true
		a.stats.RedirectHosts++
	}
	if a.replace {
		for _, h := range existing {
			if !keep[h.ID] {
				if err := a.tx.DeleteRedirectHost(h.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (a *applier) fileHosts() error {
	existing, err := a.tx.ListFileHosts()
	if err != nil {
		return err
	}
	byKey := map[string]models.FileHost{}
	for _, h := range existing {
		byKey[caddy.DomainKey(h.Domains)] = h
	}
	keep := map[int64]bool{}
	for _, h := range a.b.FileHosts {
		cur := byKey[caddy.DomainKey(h.Domains)]
		cur.Domains, cur.Scheme, cur.Folder, cur.Browse, cur.Enabled = h.Domains, h.Scheme, h.Folder, h.Browse, h.Enabled
		cur.FileHostOptions = h.options()
		cur.HostLinks = a.links(h.Links, h.Domains)
		if err := a.tx.SaveFileHost(&cur); err != nil {
			return err
		}
		a.positions[models.HostFile][cur.ID] = h.Position
		keep[cur.ID] = true
		a.stats.FileHosts++
	}
	if a.replace {
		for _, h := range existing {
			if !keep[h.ID] {
				if err := a.tx.DeleteFileHost(h.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// order applies the custom order of the host lists. Hosts take their bundle
// position when it has one; with replace the separators of the bundle replace
// all others, with merge they replace those with the same label.
func (a *applier) order() error {
	for _, kind := range hostTypes {
		for id, pos := range a.positions[kind] {
			if pos > 0 {
				if err := a.tx.SetHostPosition(kind, id, pos); err != nil {
					return err
				}
			}
		}
		existing, err := a.tx.ListSeparators(kind)
		if err != nil {
			return err
		}
		var incoming []Separator
		for _, sep := range a.b.Separators {
			if sep.HostType == kind {
				incoming = append(incoming, sep)
			}
		}
		for _, cur := range existing {
			if a.replace || slices.ContainsFunc(incoming, func(s Separator) bool { return s.Label == cur.Label }) {
				if err := a.tx.DeleteSeparator(cur.ID); err != nil {
					return err
				}
			}
		}
		for _, sep := range incoming {
			if err := a.tx.SaveSeparator(&models.Separator{HostType: kind, Position: sep.Position, Label: sep.Label, Color: sep.Color}); err != nil {
				return err
			}
		}
		if err := a.tx.NormalizeOrder(kind); err != nil {
			return err
		}
	}
	return nil
}

func sortBy[T any](s []T, key func(T) string) {
	slices.SortFunc(s, func(x, y T) int { return strings.Compare(key(x), key(y)) })
}
