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

func TestHostBadge(t *testing.T) {
	c, store, _ := bulkTestServer(t, "")
	c.post("/snippets/new", url.Values{"name": {"sso"}, "body": {"log"}, "badge_text": {"SSO"}, "badge_dot_color": {"blue"}, "badge_style": {"inline"}}, http.StatusSeeOther)
	sets, _ := store.ListSets(models.KindSnippets)
	i := slices.IndexFunc(sets, func(s models.Set) bool { return s.Name == "sso" })
	if i < 0 {
		t.Fatal("snippet not saved")
	}
	snippetID := strconv.FormatInt(sets[i].ID, 10)
	host := url.Values{"domains": {"app.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.1:80"},
		"enabled": {"on"}, "snippets": {snippetID}, "badge_type": {"icon"}, "badge_icon": {"ti-Star"}, "badge_dot_color": {"yellow"}, "badge_text": {"Fav"}}

	for _, bad := range []string{"star<b>", "star x", "-star"} {
		host.Set("badge_icon", bad)
		c.post("/hosts/proxy/new", host, http.StatusUnprocessableEntity)
	}
	host.Set("badge_icon", "ti-Star")
	c.post("/hosts/proxy/new", host, http.StatusNoContent)

	page := c.get("/hosts/proxy", http.StatusOK)
	icon := `<span class="badge-icon ti ti-star text-yellow badge-notification" title="Fav" role="img" aria-label="Fav"></span>`
	snippet := `<span class="badge bg-blue text-blue-fg">SSO</span>`
	if i, j := strings.Index(page, icon), strings.Index(page, snippet); i < 0 || j < i {
		t.Fatalf("host badge not shown before the snippet badge:\n%s", page)
	}
	form := c.get("/hosts/proxy/1/form", http.StatusOK)
	if !strings.Contains(form, `href="#tab-badge"`) || !strings.Contains(form, `name="badge_icon" value="star"`) ||
		!strings.Contains(form, `name="badge_type" value="icon" checked`) {
		t.Fatal("badge tab missing or not filled in")
	}

	// A bulk change of the links keeps the badge.
	ref, links, err := store.GetHost(models.HostProxy, 1)
	if err != nil {
		t.Fatal(err)
	}
	links.Apply(models.LinkChange{SnippetIDs: []int64{sets[i].ID}})
	if err := store.SetHostLinks(ref.Type, ref.ID, links); err != nil {
		t.Fatal(err)
	}
	if h, _ := store.GetProxyHost(1); h.Badge.BadgeIcon != "star" || h.Badge.BadgeText != "Fav" {
		t.Fatalf("badge lost: %+v", h.Badge)
	}

	host.Set("badge_dot_color", "#8E44AD")
	host.Set("badge_style", "inline")
	c.post("/hosts/proxy/1", host, http.StatusNoContent)
	if page := c.get("/hosts/proxy", http.StatusOK); !strings.Contains(page, `<span class="badge-icon ti ti-star" style="color: #8e44ad" title="Fav" role="img" aria-label="Fav"></span>`) {
		t.Fatal("custom icon colour not rendered")
	}

	// Without a text, a text badge is no badge.
	for _, k := range []string{"badge_type", "badge_icon", "badge_dot_color", "badge_text", "snippets"} {
		host.Del(k)
	}
	c.post("/hosts/proxy/1", host, http.StatusNoContent)
	if page := c.get("/hosts/proxy", http.StatusOK); strings.Contains(page, "badge-icon") || strings.Contains(page, "source-link") {
		t.Fatal("badge still shown")
	}
	if h, _ := store.GetProxyHost(1); h.Badge != (models.Badge{}) {
		t.Fatalf("badge kept: %+v", h.Badge)
	}
}

func TestHeaderSetBadge(t *testing.T) {
	c, store, _ := bulkTestServer(t, "")
	if form := c.get("/headers/new", http.StatusOK); !strings.Contains(form, `id="tab-set-badge"`) {
		t.Fatal("header set form has no badge tab")
	}
	c.post("/headers/new", url.Values{"name": {"hsts"}, "body": {"header Strict-Transport-Security max-age=31536000"},
		"badge_type": {"icon"}, "badge_icon": {"shield-check-filled"}, "badge_dot_color": {"green"}, "badge_text": {"HSTS"}}, http.StatusSeeOther)
	sets, _ := store.ListSets(models.KindHeaderSets)
	i := slices.IndexFunc(sets, func(s models.Set) bool { return s.Name == "hsts" })
	if i < 0 || sets[i].BadgeIcon != "shield-check-filled" {
		t.Fatalf("header set badge not saved: %+v", sets)
	}
	icon := `<span class="badge-icon ti ti-shield-check-filled text-green badge-notification" title="HSTS" role="img" aria-label="HSTS"></span>`
	host := url.Values{"domains": {"app.example.com"}, "scheme": {"auto"}, "upstream_scheme": {"http"}, "destination": {"10.0.0.1:80"}, "enabled": {"on"}}
	c.post("/hosts/proxy/new", host, http.StatusNoContent)
	if strings.Contains(c.get("/hosts/proxy", http.StatusOK), icon) {
		t.Fatal("badge shown on a host without the header set")
	}
	host.Set("header_sets", strconv.FormatInt(sets[i].ID, 10))
	c.post("/hosts/proxy/1", host, http.StatusNoContent)
	if !strings.Contains(c.get("/hosts/proxy", http.StatusOK), icon) {
		t.Fatal("header set badge missing on host")
	}
}

func TestBadgeTabOnAllHostForms(t *testing.T) {
	c, _, _ := bulkTestServer(t, "")
	for _, kind := range []string{"proxy", "redirect", "file"} {
		if form := c.get("/hosts/"+kind+"/new/form", http.StatusOK); !strings.Contains(form, `id="tab-badge"`) {
			t.Errorf("%s form has no badge tab", kind)
		}
	}
	c.post("/hosts/redirect/new", url.Values{"domains": {"old.example.com"}, "scheme": {"auto"}, "forward_scheme": {"auto"},
		"target": {"new.example.com"}, "status_code": {"301"}, "enabled": {"on"}, "badge_type": {"dot"}, "badge_dot_color": {"red"}}, http.StatusNoContent)
	if page := c.get("/hosts/redirect", http.StatusOK); !strings.Contains(page, `<span class="status-dot status-red badge-notification"></span>`) {
		t.Fatal("redirect badge missing")
	}
	c.post("/hosts/file/new", url.Values{"domains": {"files.example.com"}, "scheme": {"auto"}, "folder": {"files"}, "browse": {"on"},
		"enabled": {"on"}, "badge_text": {"NAS"}, "badge_dot_color": {"green"}, "badge_light": {"on"}}, http.StatusNoContent)
	if page := c.get("/hosts/file", http.StatusOK); !strings.Contains(page, `<span class="badge bg-green-lt badge-notification">NAS</span>`) {
		t.Fatal("file host badge missing")
	}
	c.post("/hosts/file/1", url.Values{"domains": {"files.example.com"}, "scheme": {"auto"}, "folder": {"files"}, "browse": {"on"},
		"enabled": {"on"}, "badge_text": {"NAS"}, "badge_dot_color": {"#F1C40F"}}, http.StatusNoContent)
	if page := c.get("/hosts/file", http.StatusOK); !strings.Contains(page, `<span class="badge badge-custom badge-notification" style="--badge: #f1c40f; --badge-fg: #1d273b">NAS</span>`) {
		t.Fatal("custom text badge colour not rendered")
	}
}
