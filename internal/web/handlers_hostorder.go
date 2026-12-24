package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"cpm/internal/auth"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// listSep is a row between the hosts of a list: a separator of the custom
// order (ID > 0) or the heading of an automatic group.
type listSep struct {
	ID    int64
	Label string
	// LabelKey is translated instead of Label for built-in group names.
	LabelKey string
	Color    string
	// Count is the number of hosts in an automatic group.
	Count int
}

// listRow is one row of a host list: a separator or exactly one host.
type listRow struct {
	Sep      *listSep
	Proxy    *models.ProxyHost
	Redirect *models.RedirectHost
	File     *models.FileHost
}

type orderItem struct {
	row     listRow
	domains string
	pos     int64
	browse  bool
}

// hostSortModes parses the sort modes of a user; unknown lists and modes are dropped.
func hostSortModes(raw string) map[string]string {
	modes := map[string]string{}
	_ = json.Unmarshal([]byte(raw), &modes)
	for kind, mode := range modes {
		if !slices.Contains(models.SortModes(kind), mode) {
			delete(modes, kind)
		}
	}
	return modes
}

// hostSortMode is the sort mode the logged-in user chose for a host list.
func (s *Server) hostSortMode(r *http.Request, kind string) string {
	if u := auth.UserFrom(r.Context()); u != nil {
		if fresh, err := s.store.GetUser(u.ID); err == nil {
			if mode, ok := hostSortModes(fresh.HostSort)[kind]; ok {
				return mode
			}
		}
	}
	return models.SortModes(kind)[0]
}

// setRows fills the rows of the host list of kind in the sort mode of the user.
func (s *Server) setRows(r *http.Request, d *hostListData, kind string) error {
	d.Kind = kind
	d.SortModes = models.SortModes(kind)
	d.SortMode = s.hostSortMode(r, kind)
	var items []orderItem
	switch kind {
	case models.HostProxy:
		for i := range d.ProxyHosts {
			h := &d.ProxyHosts[i]
			items = append(items, orderItem{row: listRow{Proxy: h}, domains: h.Domains, pos: h.Position})
		}
	case models.HostRedirect:
		for i := range d.RedirectHosts {
			h := &d.RedirectHosts[i]
			items = append(items, orderItem{row: listRow{Redirect: h}, domains: h.Domains, pos: h.Position})
		}
	case models.HostFile:
		for i := range d.FileHosts {
			h := &d.FileHosts[i]
			items = append(items, orderItem{row: listRow{File: h}, domains: h.Domains, pos: h.Position, browse: h.Browse})
		}
	}
	var seps []models.Separator
	if d.SortMode == models.SortManual {
		var err error
		if seps, err = s.store.ListSeparators(kind); err != nil {
			return err
		}
	}
	d.Rows = buildRows(d.SortMode, items, seps)
	return nil
}

// buildRows orders the hosts for a sort mode and adds the group headings or
// separators. items are in alphabetical order.
func buildRows(mode string, items []orderItem, seps []models.Separator) []listRow {
	var out []listRow
	switch mode {
	case models.SortDomain:
		type keyed struct {
			orderItem
			base, sub string
		}
		list := make([]keyed, len(items))
		for i, it := range items {
			first := ""
			if domains := models.SplitList(it.domains); len(domains) > 0 {
				first = domains[0]
			}
			base := models.BaseDomain(first)
			list[i] = keyed{orderItem: it, base: base, sub: models.SubdomainKey(first, base)}
		}
		slices.SortStableFunc(list, func(a, b keyed) int {
			if (a.base == "") != (b.base == "") {
				if a.base == "" {
					return 1
				}
				return -1
			}
			if c := strings.Compare(a.base, b.base); c != 0 {
				return c
			}
			return strings.Compare(a.sub, b.sub)
		})
		var head *listSep
		for i, it := range list {
			if i == 0 || it.base != list[i-1].base {
				head = &listSep{Label: it.base}
				if it.base == "" {
					head.LabelKey = "sort.group_other"
				}
				out = append(out, listRow{Sep: head})
			}
			head.Count++
			out = append(out, it.row)
		}
	case models.SortType:
		for _, browse := range []bool{true, false} {
			head := &listSep{LabelKey: "sort.group_no_browse"}
			if browse {
				head.LabelKey = "sort.group_browse"
			}
			for _, it := range items {
				if it.browse != browse {
					continue
				}
				if head.Count == 0 {
					out = append(out, listRow{Sep: head})
				}
				head.Count++
				out = append(out, it.row)
			}
		}
	case models.SortManual:
		list := slices.Clone(items)
		slices.SortStableFunc(list, func(a, b orderItem) int {
			switch {
			case a.pos < b.pos:
				return -1
			case a.pos > b.pos:
				return 1
			}
			return 0
		})
		i := 0
		for _, sep := range seps {
			for i < len(list) && list[i].pos < sep.Position {
				out = append(out, list[i].row)
				i++
			}
			out = append(out, listRow{Sep: &listSep{ID: sep.ID, Label: sep.Label, Color: sep.Color}})
		}
		for ; i < len(list); i++ {
			out = append(out, list[i].row)
		}
	default:
		for _, it := range items {
			out = append(out, it.row)
		}
	}
	return out
}

// hostSortSave stores the sort mode of a host list for the logged-in user.
func (s *Server) hostSortSave(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		back := "/hosts/" + kind
		mode := r.PostFormValue("mode")
		u, err := s.store.GetUser(currentUserID(r))
		if err != nil || !slices.Contains(models.SortModes(kind), mode) {
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		modes := hostSortModes(u.HostSort)
		modes[kind] = mode
		raw, _ := json.Marshal(modes)
		if err := s.store.SetUserHostSort(u.ID, string(raw)); err != nil {
			s.serverError(w, r, err)
			return
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

// hostOrderSave stores the custom order of a host list; the order does not
// change the Caddyfile, so Caddy is not reloaded.
func (s *Server) hostOrderSave(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		tokens := r.PostForm["order"]
		if err := s.store.InTx(func(tx *models.Store) error { return tx.SaveOrder(kind, tokens) }); err != nil {
			s.serverError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type separatorFormData struct {
	Kind      string
	Separator models.Separator
	IsNew     bool
	Colors    []models.ColorPreset
	Error     string
}

// separatorParam returns the separator of the {id} path value of a list;
// "new" yields an empty separator.
func (s *Server) separatorParam(r *http.Request, kind string) (models.Separator, bool) {
	id, ok := idParam(r)
	if !ok {
		return models.Separator{}, false
	}
	if id == 0 {
		return models.Separator{HostType: kind, Color: models.SeparatorColors[0].Hex}, true
	}
	sep, err := s.store.GetSeparator(id)
	return sep, err == nil && sep.HostType == kind
}

func (s *Server) separatorForm(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sep, ok := s.separatorParam(r, kind)
		if !ok {
			http.NotFound(w, r)
			return
		}
		s.fragment(w, r, http.StatusOK, "separator_form",
			separatorFormData{Kind: kind, Separator: sep, IsNew: sep.ID == 0, Colors: models.SeparatorColors})
	}
}

func (s *Server) separatorSave(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sep, ok := s.separatorParam(r, kind)
		if !ok {
			http.NotFound(w, r)
			return
		}
		isNew := sep.ID == 0
		sep.Label = strings.TrimSpace(r.PostFormValue("label"))
		sep.Color = models.SeparatorColor(r.PostFormValue("color"))
		var err error
		if sep.Label == "" {
			err = i18n.Errorf("separator.err_label")
		} else {
			err = s.store.SaveSeparator(&sep)
		}
		if err != nil {
			s.fragment(w, r, http.StatusUnprocessableEntity, "separator_form",
				separatorFormData{Kind: kind, Separator: sep, IsNew: isNew, Colors: models.SeparatorColors, Error: s.errText(r, err)})
			return
		}
		setFlash(w, "success", s.T(r, "flash.separator_saved", sep.Label))
		ajaxRedirect(w, "/hosts/"+kind)
	}
}

func (s *Server) separatorDelete(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sep, ok := s.separatorParam(r, kind)
		if !ok || sep.ID == 0 {
			http.NotFound(w, r)
			return
		}
		if err := s.store.DeleteSeparator(sep.ID); err != nil {
			s.serverError(w, r, err)
			return
		}
		setFlash(w, "success", s.T(r, "flash.separator_deleted", sep.Label))
		http.Redirect(w, r, "/hosts/"+kind, http.StatusSeeOther)
	}
}
