package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// bulkIDs parses the selected host IDs, without duplicates.
func bulkIDs(values []string) []int64 {
	var ids []int64
	for _, v := range values {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// bulkHosts returns the selected hosts that still exist.
func bulkHosts(st *models.Store, kind string, ids []int64) ([]models.HostRef, []models.HostLinks, error) {
	var refs []models.HostRef
	var links []models.HostLinks
	for _, id := range ids {
		ref, l, err := st.GetHost(kind, id)
		if errors.Is(err, models.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		refs = append(refs, ref)
		links = append(links, l)
	}
	return refs, links, nil
}

func hostDomains(refs []models.HostRef) string {
	var out []string
	for _, h := range refs {
		out = append(out, h.Domains)
	}
	return strings.Join(out, "; ")
}

// kindLabel is the plural name of a host type, e.g. "Proxy Hosts".
func (s *Server) kindLabel(r *http.Request, kind string) string {
	return s.T(r, "nav."+kind+"_hosts")
}

// bulkItem is one header set, snippet or plugin in the bulk links form.
type bulkItem struct {
	Value, Name, Description string
	ApplyAll                 bool
	// Used counts the selected hosts on which the item is active.
	Used int
}

type bulkLinksData struct {
	Kind       string
	IDs        []int64
	Total      int
	HeaderSets []bulkItem
	Snippets   []bulkItem
	Plugins     []bulkItem
	AccessRules []bulkItem
	Add         bool
	Error      string
}

// bulkGroup is one tab of the bulk links form; Name is the form field.
type bulkGroup struct {
	Name  string
	Items []bulkItem
	Total int
}

func (d bulkLinksData) Group(name string, items []bulkItem) bulkGroup {
	return bulkGroup{Name: name, Items: items, Total: d.Total}
}

func (s *Server) bulkLinksData(kind string, ids []int64) (bulkLinksData, error) {
	d := bulkLinksData{Kind: kind, IDs: ids, Add: true}
	fd, err := s.hostFormData(kind, false)
	if err != nil {
		return d, err
	}
	_, links, err := bulkHosts(s.store, kind, ids)
	if err != nil {
		return d, err
	}
	d.Total = len(links)
	count := func(uses func(models.HostLinks) bool) int {
		n := 0
		for _, l := range links {
			if uses(l) {
				n++
			}
		}
		return n
	}
	for _, st := range fd.HeaderSets {
		d.HeaderSets = append(d.HeaderSets, bulkItem{Value: strconv.FormatInt(st.ID, 10), Name: st.Name, Description: st.Description,
			ApplyAll: st.ApplyAll, Used: count(func(l models.HostLinks) bool { return l.UsesHeaderSet(st) })})
	}
	for _, st := range fd.Snippets {
		d.Snippets = append(d.Snippets, bulkItem{Value: strconv.FormatInt(st.ID, 10), Name: st.Name, Description: st.Description,
			ApplyAll: st.ApplyAll, Used: count(func(l models.HostLinks) bool { return l.UsesSnippet(st) })})
	}
	for _, p := range slices.Concat(fd.Plugins, fd.DNSPlugins) {
		d.Plugins = append(d.Plugins, bulkItem{Value: p.Key, Name: p.Name,
			ApplyAll: p.ApplyAll, Used: count(func(l models.HostLinks) bool { return l.UsesPlugin(p.Key, p.ApplyAll) })})
	}
	for _, ar := range fd.AccessRules {
		d.AccessRules = append(d.AccessRules, bulkItem{Value: strconv.FormatInt(ar.ID, 10), Name: ar.Name, Description: ar.Description,
			ApplyAll: ar.ApplyAll, Used: count(func(l models.HostLinks) bool { return l.UsesAccessRule(ar) })})
	}
	return d, nil
}

func (s *Server) hostBulkLinksForm(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, err := s.bulkLinksData(kind, bulkIDs(r.URL.Query()["ids"]))
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		s.fragment(w, r, http.StatusOK, "bulk_links_form", d)
	}
}

// hostBulk runs an action on all selected hosts of one type in a single
// change, so Caddy is validated and reloaded once.
func (s *Server) hostBulk(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		action := r.PostFormValue("action")
		ids := bulkIDs(r.PostForm["ids"])
		back := "/hosts/" + kind
		if action != "enable" && action != "disable" {
			http.Error(w, "unknown action", http.StatusBadRequest)
			return
		}
		refs, _, err := bulkHosts(s.store, kind, ids)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if len(refs) == 0 {
			setFlash(w, "warning", s.T(r, "bulk.err.none"))
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		enable := action == "enable"
		state := map[bool]string{true: "enabled", false: "disabled"}[enable]
		label := s.kindLabel(r, kind)
		warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.bulk_"+state, label, hostDomains(refs)), func(tx *models.Store) error {
			for _, h := range refs {
				if err := tx.SetHostEnabled(kind, h.ID, enable); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			setFlash(w, "danger", s.errText(r, err))
		} else {
			s.flashResult(w, r, s.T(r, "flash.bulk_"+state, len(refs), label), warning)
			s.health.Kick()
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

// parseLinkChange reads the bulk links form. Only items that can be linked
// to this host type are kept; the apply-to-all ones come from the database.
func (s *Server) parseLinkChange(r *http.Request, kind string) (models.LinkChange, error) {
	c := models.LinkChange{Add: r.PostFormValue("mode") != "remove", ExclusivePlugins: caddy.DNSKeys()}
	fd, err := s.hostFormData(kind, false)
	if err != nil {
		return c, err
	}
	headers, snippets := formIDs(r, "header_sets"), formIDs(r, "snippets")
	for _, st := range fd.HeaderSets {
		if slices.Contains(headers, st.ID) {
			c.HeaderSetIDs = append(c.HeaderSetIDs, st.ID)
		}
		if st.ApplyAll {
			c.AllHeaderSetIDs = append(c.AllHeaderSetIDs, st.ID)
		}
	}
	for _, st := range fd.Snippets {
		if slices.Contains(snippets, st.ID) {
			c.SnippetIDs = append(c.SnippetIDs, st.ID)
		}
		if st.ApplyAll {
			c.AllSnippetIDs = append(c.AllSnippetIDs, st.ID)
		}
	}
	for _, p := range slices.Concat(fd.Plugins, fd.DNSPlugins) {
		if slices.Contains(r.PostForm["plugins"], p.Key) {
			c.Plugins = append(c.Plugins, p.Key)
		}
		if p.ApplyAll {
			c.AllPlugins = append(c.AllPlugins, p.Key)
		}
	}
	rules := formIDs(r, "access_rules")
	for _, ar := range fd.AccessRules {
		if slices.Contains(rules, ar.ID) {
			c.AccessRuleIDs = append(c.AccessRuleIDs, ar.ID)
		}
		if ar.ApplyAll {
			c.AllAccessRuleIDs = append(c.AllAccessRuleIDs, ar.ID)
		}
	}
	return c, nil
}

// hostBulkLinks applies or removes header sets, snippets and plugins on all
// selected hosts of one type in a single change.
func (s *Server) hostBulkLinks(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.saveBulkLinks(w, r, kind)
	}
}

func (s *Server) saveBulkLinks(w http.ResponseWriter, r *http.Request, kind string) {
	c, err := s.parseLinkChange(r, kind)
	ids := bulkIDs(r.PostForm["ids"])
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	refs, _, err := bulkHosts(s.store, kind, ids)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	switch {
	case len(refs) == 0:
		err = i18n.Errorf("bulk.err.none")
	case c.Empty():
		err = i18n.Errorf("bulk.err.no_items")
	}
	var warning error
	if err == nil {
		mode := map[bool]string{true: "added", false: "removed"}[c.Add]
		label := s.kindLabel(r, kind)
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.bulk_links_"+mode, label, hostDomains(refs)), func(tx *models.Store) error {
			for _, h := range refs {
				_, l, err := tx.GetHost(kind, h.ID)
				if err != nil {
					return err
				}
				l.Apply(c)
				if err := tx.SetHostLinks(kind, h.ID, l); err != nil {
					return err
				}
			}
			return nil
		})
		if err == nil {
			s.flashResult(w, r, s.T(r, "flash.bulk_links_"+mode, len(refs), label), warning)
			ajaxRedirect(w, "/hosts/"+kind)
			return
		}
	}
	d, derr := s.bulkLinksData(kind, ids)
	if derr != nil {
		s.serverError(w, r, derr)
		return
	}
	d.Add, d.Error = c.Add, s.errText(r, err)
	s.fragment(w, r, http.StatusUnprocessableEntity, "bulk_links_form", d)
}
