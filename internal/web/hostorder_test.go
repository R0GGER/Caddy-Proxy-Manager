package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"cpm/internal/models"
)

func TestBuildRows(t *testing.T) {
	item := func(id int64, domains string, pos int64, browse bool) orderItem {
		h := &models.FileHost{ID: id, Domains: domains}
		return orderItem{row: listRow{File: h}, domains: domains, pos: pos, browse: browse}
	}
	items := []orderItem{
		item(1, "10.0.0.1", 5, false),
		item(2, "analytics.hibbit.cloud, analytics.other.net", 1, true),
		item(3, "auth.hibbit.cloud", 4, false),
		item(4, "dev.maflplus.eu", 2, true),
		item(5, "hibbit.cloud", 3, false),
	}
	render := func(rows []listRow) []string {
		var out []string
		for _, r := range rows {
			switch {
			case r.Sep != nil && r.Sep.LabelKey != "":
				out = append(out, "["+r.Sep.LabelKey+"]")
			case r.Sep != nil:
				out = append(out, "["+r.Sep.Label+"]")
			default:
				out = append(out, r.File.Domains)
			}
		}
		return out
	}
	check := func(mode string, seps []models.Separator, want ...string) {
		t.Helper()
		if got := render(buildRows(mode, items, seps)); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s:\n got %q\nwant %q", mode, got, want)
		}
	}
	check(models.SortName, nil, "10.0.0.1", "analytics.hibbit.cloud, analytics.other.net", "auth.hibbit.cloud", "dev.maflplus.eu", "hibbit.cloud")
	check(models.SortDomain, nil,
		"[hibbit.cloud]", "hibbit.cloud", "analytics.hibbit.cloud, analytics.other.net", "auth.hibbit.cloud",
		"[maflplus.eu]", "dev.maflplus.eu",
		"[sort.group_other]", "10.0.0.1")
	check(models.SortType, nil,
		"[sort.group_browse]", "analytics.hibbit.cloud, analytics.other.net", "dev.maflplus.eu",
		"[sort.group_no_browse]", "10.0.0.1", "auth.hibbit.cloud", "hibbit.cloud")
	check(models.SortManual, []models.Separator{{ID: 1, Position: 0, Label: "Top"}, {ID: 2, Position: 3, Label: "Mid"}, {ID: 3, Position: 9, Label: "End"}},
		"[Top]", "analytics.hibbit.cloud, analytics.other.net", "dev.maflplus.eu", "[Mid]", "hibbit.cloud", "auth.hibbit.cloud", "10.0.0.1", "[End]")

	rows := buildRows(models.SortDomain, items, nil)
	if rows[0].Sep.Count != 3 {
		t.Errorf("group count = %d", rows[0].Sep.Count)
	}
}

func TestHostSortAndSeparators(t *testing.T) {
	c, store, _ := bulkTestServer(t, "")
	history := func() int {
		hist, _ := store.ListHistoryPage(1, 0)
		return len(hist)
	}
	for _, d := range []string{"b.example.com", "a.other.net", "a.example.com"} {
		c.post("/hosts/proxy/new", url.Values{"domains": {d}, "scheme": {"auto"}, "upstream_scheme": {"http"},
			"destination": {"10.0.0.1:80"}, "enabled": {"on"}}, http.StatusNoContent)
	}

	// By domain is the default: a group heading per base domain.
	page := c.get("/hosts/proxy", http.StatusOK)
	if !strings.Contains(page, `class="list-sep">`) || strings.Index(page, "a.example.com") > strings.Index(page, "a.other.net") {
		t.Fatal("proxy list not grouped by domain")
	}
	if strings.Contains(page, "data-host-order") || strings.Contains(page, "/hosts/separators/proxy/new/form") {
		t.Fatal("custom order controls shown outside the custom order")
	}

	// The choice is stored per user and per list; unknown modes are ignored.
	c.post("/hosts/proxy/sort", url.Values{"mode": {"manual"}}, http.StatusSeeOther)
	c.post("/hosts/redirect/sort", url.Values{"mode": {"name"}}, http.StatusSeeOther)
	c.post("/hosts/proxy/sort", url.Values{"mode": {"type"}}, http.StatusSeeOther)
	u, _ := store.GetUserByEmail("admin@example.com")
	if modes := hostSortModes(u.HostSort); modes["proxy"] != "manual" || modes["redirect"] != "name" {
		t.Fatalf("sort modes = %q", u.HostSort)
	}
	page = c.get("/hosts/proxy", http.StatusOK)
	if !strings.Contains(page, `data-host-order="/hosts/proxy/order"`) || !strings.Contains(page, "data-drag-handle") {
		t.Fatal("custom order controls missing")
	}

	// Separators: add, validate, edit, order, delete; none of it reloads Caddy.
	applied := history()
	c.get("/hosts/separators/proxy/new/form", http.StatusOK)
	c.post("/hosts/separators/proxy/new", url.Values{"label": {" "}}, http.StatusUnprocessableEntity)
	c.post("/hosts/separators/proxy/new", url.Values{"label": {"Web"}, "color": {"#2FB344"}}, http.StatusNoContent)
	seps, _ := store.ListSeparators(models.HostProxy)
	if len(seps) != 1 || seps[0].Label != "Web" || seps[0].Color != "#2fb344" || seps[0].Position != 4 {
		t.Fatalf("separator = %+v", seps)
	}
	sid := seps[0].ID
	c.get("/hosts/separators/redirect/1/form", http.StatusNotFound)
	c.post("/hosts/separators/proxy/1", url.Values{"label": {"Websites"}, "color": {"#abc"}}, http.StatusNoContent)

	// app.js posts the order with the CSRF token in a header, not in the form.
	body := url.Values{"order": {models.OrderToken(true, sid), "h:3", "h:1", "h:2"}}.Encode()
	req, _ := http.NewRequest(http.MethodPost, c.base+"/hosts/proxy/order", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Requested-With", "fetch")
	req.Header.Set("X-CSRF-Token", c.csrf)
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("order: status %d", resp.StatusCode)
	}
	page = c.get("/hosts/proxy", http.StatusOK)
	iSep, i3, i1, i2 := strings.Index(page, `data-order="`+models.OrderToken(true, sid)+`"`), strings.Index(page, `data-order="h:3"`), strings.Index(page, `data-order="h:1"`), strings.Index(page, `data-order="h:2"`)
	if !(iSep >= 0 && iSep < i3 && i3 < i1 && i1 < i2) || !strings.Contains(page, `style="--sep: #aabbcc"`) {
		t.Fatalf("custom order not rendered: %d %d %d %d", iSep, i3, i1, i2)
	}
	if history() != applied {
		t.Fatal("sorting applied a new Caddy config")
	}
	c.post("/hosts/separators/proxy/1/delete", url.Values{}, http.StatusSeeOther)
	if seps, _ := store.ListSeparators(models.HostProxy); len(seps) != 0 {
		t.Fatal("separator not deleted")
	}

	// Only file servers offer the type grouping.
	c.post("/hosts/file/new", url.Values{"domains": {"files.example.com"}, "scheme": {"auto"}, "folder": {"files"},
		"browse": {"on"}, "enabled": {"on"}}, http.StatusNoContent)
	c.post("/hosts/file/sort", url.Values{"mode": {"type"}}, http.StatusSeeOther)
	if page := c.get("/hosts/file", http.StatusOK); !strings.Contains(page, `<option value="type" selected>`) {
		t.Fatal("type sort missing on the file list")
	}
	if page := c.get("/hosts/proxy", http.StatusOK); strings.Contains(page, `<option value="type"`) {
		t.Fatal("type sort offered on the proxy list")
	}
}

func TestSnippetBadgeCustomDotColor(t *testing.T) {
	c, store, _ := bulkTestServer(t, "")
	badge := url.Values{"name": {"sso"}, "body": {"log"}, "badge_type": {"dot"}, "badge_text": {"SSO"}}
	for _, bad := range []string{"#8e44a", "red; x", "magenta"} {
		badge.Set("badge_dot_color", bad)
		c.post("/snippets/new", badge, http.StatusUnprocessableEntity)
	}
	badge.Set("badge_dot_color", "#8E44AD")
	c.post("/snippets/new", badge, http.StatusSeeOther)
	page := c.get("/snippets", http.StatusOK)
	if !strings.Contains(page, `<span class="status-dot badge-notification" style="--tblr-status-color: #8e44ad" title="SSO"></span>`) {
		t.Fatal("custom dot colour not rendered")
	}
	sets, _ := store.ListSets(models.KindSnippets)
	i := slices.IndexFunc(sets, func(s models.Set) bool { return s.Name == "sso" })
	if i < 0 || sets[i].BadgeDotColor != "#8e44ad" {
		t.Fatalf("snippets: %+v", sets)
	}
	if form := c.get("/snippets/"+strconv.FormatInt(sets[i].ID, 10), http.StatusOK); !strings.Contains(form, `name="badge_dot_color" type="radio" value="#8e44ad" class="form-colorinput-input" aria-label="Custom color" checked`) {
		t.Fatal("custom dot colour not selected in the form")
	}
}
