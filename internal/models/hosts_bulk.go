package models

import "slices"

// LinkChange adds or removes header sets, snippets, plugins and access rules
// on many hosts at once. The All fields list the apply-to-all items: those are
// never linked, so adding one drops its exclusion and removing one excludes it.
type LinkChange struct {
	Add           bool
	HeaderSetIDs  []int64
	SnippetIDs    []int64
	Plugins       []string
	AccessRuleIDs []int64

	AllHeaderSetIDs  []int64
	AllSnippetIDs    []int64
	AllPlugins       []string
	AllAccessRuleIDs []int64

	// ExclusivePlugins are plugins of which a host uses at most one: adding one
	// replaces the others.
	ExclusivePlugins []string
}

// Empty reports whether the change touches nothing.
func (c LinkChange) Empty() bool {
	return len(c.HeaderSetIDs) == 0 && len(c.SnippetIDs) == 0 && len(c.Plugins) == 0 && len(c.AccessRuleIDs) == 0
}

// Apply changes the links of one host.
func (l *HostLinks) Apply(c LinkChange) {
	l.HeaderSetIDs, l.ExcludedHeaderSetIDs = changeLinks(l.HeaderSetIDs, l.ExcludedHeaderSetIDs, c.HeaderSetIDs, c.AllHeaderSetIDs, c.Add)
	l.SnippetIDs, l.ExcludedSnippetIDs = changeLinks(l.SnippetIDs, l.ExcludedSnippetIDs, c.SnippetIDs, c.AllSnippetIDs, c.Add)
	exclusive := func(k string) bool { return slices.Contains(c.ExclusivePlugins, k) }
	if c.Add && slices.ContainsFunc(c.Plugins, exclusive) {
		l.Plugins = slices.DeleteFunc(slices.Clone(l.Plugins), exclusive)
	}
	l.Plugins, l.ExcludedPlugins = changeLinks(l.Plugins, l.ExcludedPlugins, c.Plugins, c.AllPlugins, c.Add)
	l.AccessRuleIDs, l.ExcludedAccessRuleIDs = changeLinks(l.AccessRuleIDs, l.ExcludedAccessRuleIDs, c.AccessRuleIDs, c.AllAccessRuleIDs, c.Add)
}

func changeLinks[T comparable](linked, excluded, items, all []T, add bool) ([]T, []T) {
	for _, v := range items {
		applyAll := slices.Contains(all, v)
		switch {
		case add && applyAll:
			excluded = without(excluded, v)
		case add:
			if !slices.Contains(linked, v) {
				linked = append(linked, v)
			}
		case applyAll:
			if !slices.Contains(excluded, v) {
				excluded = append(excluded, v)
			}
		default:
			linked = without(linked, v)
		}
	}
	return linked, excluded
}

func without[T comparable](list []T, v T) []T {
	return slices.DeleteFunc(slices.Clone(list), func(x T) bool { return x == v })
}

// GetHost returns the domains, state and links of a host of any type.
func (s *Store) GetHost(hostType string, id int64) (HostRef, HostLinks, error) {
	ref := HostRef{Type: hostType, ID: id}
	var links HostLinks
	var err error
	switch hostType {
	case HostProxy:
		var h ProxyHost
		h, err = s.GetProxyHost(id)
		ref.Domains, ref.Enabled, links = h.Domains, h.Enabled, h.HostLinks
	case HostRedirect:
		var h RedirectHost
		h, err = s.GetRedirectHost(id)
		ref.Domains, ref.Enabled, links = h.Domains, h.Enabled, h.HostLinks
	case HostFile:
		var h FileHost
		h, err = s.GetFileHost(id)
		ref.Domains, ref.Enabled, links = h.Domains, h.Enabled, h.HostLinks
	default:
		err = ErrNotFound
	}
	return ref, links, err
}

// SetHostEnabled switches a host of any type on or off.
func (s *Store) SetHostEnabled(hostType string, id int64, enabled bool) error {
	switch hostType {
	case HostProxy:
		return s.SetProxyHostEnabled(id, enabled)
	case HostRedirect:
		return s.SetRedirectHostEnabled(id, enabled)
	case HostFile:
		return s.SetFileHostEnabled(id, enabled)
	}
	return ErrNotFound
}

// SetHostLinks replaces the links of a host, leaving its other fields alone.
func (s *Store) SetHostLinks(hostType string, id int64, l HostLinks) error {
	return s.saveLinks(hostType, id, l)
}
