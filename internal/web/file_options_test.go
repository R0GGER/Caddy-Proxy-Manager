package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"cpm/internal/models"
)

func fileFormRequest(v url.Values) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ParseForm()
	return r
}

func TestParseFileFormOptions(t *testing.T) {
	r := fileFormRequest(url.Values{
		"domains": {"files.example.com"}, "browse": {"on"},
		"hide": {".git\r\n*.env, .git"}, "index_files": {"index.html,Home.HTM"},
		"disable_canonical_uris": {"on"}, "reveal_symlinks": {"on"},
		"sort_by": {"time"}, "sort_order": {"desc"}, "layout": {"grid"},
		"file_limit": {"5000"}, "page_limit": {" 100 "}, "template": {"wiki"},
	})
	var h models.FileHost
	if err := parseFileForm(r, &h); err != nil {
		t.Fatal(err)
	}
	want := models.FileHostOptions{
		Hide: ".git\n*.env", IndexFiles: "index.html Home.HTM", DisableCanonicalURIs: true, RevealSymlinks: true,
		SortBy: "time", SortOrder: "desc", FileLimit: 5000, Layout: "grid", PageLimit: 100, Template: "wiki",
	}
	if h.FileHostOptions != want {
		t.Fatalf("options = %+v", h.FileHostOptions)
	}

	r = fileFormRequest(url.Values{"domains": {"files.example.com"}, "sort_by": {"bogus"}, "layout": {"tiles"}})
	h = models.FileHost{}
	if err := parseFileForm(r, &h); err != nil || h.FileHostOptions != (models.FileHostOptions{}) {
		t.Fatalf("unknown values not reset: %+v %v", h.FileHostOptions, err)
	}

	for field, value := range map[string]string{
		"hide":        "{bad}",
		"index_files": `"index.html"`,
		"file_limit":  "-1",
		"page_limit":  "ten",
		"template":    "bogus",
		"folder":      ".cpm-assets/x",
	} {
		r = fileFormRequest(url.Values{"domains": {"files.example.com"}, field: {value}})
		if err := parseFileForm(r, &models.FileHost{}); err == nil {
			t.Errorf("%s=%q accepted", field, value)
		}
	}
	if models.ValidFolder(".CPM-assets") || !models.ValidFolder("media/.cpm-assets") {
		t.Error("only the template folder itself must be reserved")
	}
	if models.ValidFolder(".cpm-plugins") || models.ValidFolder(".CPM-Plugins/geoip") || !models.ValidFolder("media/.cpm-plugins") {
		t.Error("only the plugin folder itself must be reserved")
	}

	// A domain error still keeps the options for the re-rendered form.
	r = fileFormRequest(url.Values{"domains": {"bad domain!"}, "layout": {"list"}})
	h = models.FileHost{}
	if err := parseFileForm(r, &h); err == nil || h.Layout != "list" {
		t.Fatalf("options lost on domain error: %+v %v", h.FileHostOptions, err)
	}
}
