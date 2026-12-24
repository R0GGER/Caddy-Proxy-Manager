package models_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"cpm/internal/db"
	"cpm/internal/models"
)

func newStore(t *testing.T) *models.Store {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	return models.NewStore(sqlDB)
}

func TestSeedAndHostLinks(t *testing.T) {
	s := newStore(t)

	headers, err := s.ListSets(models.KindHeaderSets)
	if err != nil || len(headers) != 1 || headers[0].Name != "sec_headers" {
		t.Fatalf("seeded header sets: %v %+v", err, headers)
	}

	h := models.ProxyHost{Domains: "app.example.com", Scheme: "auto", UpstreamScheme: "http", Destination: "10.0.0.1:80", Enabled: true}
	h.HeaderSetIDs = []int64{headers[0].ID}
	h.Plugins = []string{"crowdsec"}
	if err := s.SaveProxyHost(&h); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetProxyHost(h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || !got.HasHeaderSet(headers[0].ID) || !got.HasPlugin("crowdsec") {
		t.Fatalf("unexpected host: %+v", got)
	}

	if err := s.DeleteSet(models.KindHeaderSets, headers[0].ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetProxyHost(h.ID)
	if len(got.HeaderSetIDs) != 0 {
		t.Fatalf("link not cascaded: %+v", got.HeaderSetIDs)
	}

	taken, err := s.SetNameTaken("compression", models.KindHeaderSets, 0)
	if err != nil || !taken {
		t.Fatalf("expected compression taken across kinds: %v %v", taken, err)
	}
}

func TestHostExclusions(t *testing.T) {
	s := newStore(t)
	snippets, _ := s.ListSets(models.KindSnippets)
	st := snippets[0]
	st.ApplyAll = true
	h := models.RedirectHost{Domains: "r.example.com", Scheme: "auto", ForwardScheme: "auto", Target: "x", StatusCode: 301, Enabled: true}
	h.ExcludedSnippetIDs = []int64{st.ID}
	h.ExcludedPlugins = []string{"crowdsec"}
	if err := s.SaveRedirectHost(&h); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRedirectHost(h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.UsesSnippet(st) || got.UsesPlugin("crowdsec", true) || !got.UsesPlugin("umami", true) {
		t.Fatalf("exclusions not loaded: %+v", got.HostLinks)
	}
	if err := s.DeleteSet(models.KindSnippets, st.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetRedirectHost(h.ID); len(got.ExcludedSnippetIDs) != 0 {
		t.Fatalf("exclusion not cascaded: %+v", got.ExcludedSnippetIDs)
	}
}

func TestSetBadge(t *testing.T) {
	s := newStore(t)
	snippets, _ := s.ListSets(models.KindSnippets)
	st := snippets[0]
	// A text badge from before colours were shared reads as colour + light.
	st.BadgeText, st.BadgeBG, st.BadgeFG, st.BadgeStyle = "SSO", "bg-blue-lt", "text-white", models.BadgeNotification
	if err := s.SaveSet(models.KindSnippets, &st); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSet(models.KindSnippets, st.ID)
	if err != nil || got.BadgeText != "SSO" || got.BadgeDotColor != "blue" || !got.BadgeLight || got.BadgeBG != "" || got.BadgeFG != "" {
		t.Fatalf("badge not saved: %v %+v", err, got)
	}
	if c := got.BadgeClass(); c != "badge bg-blue-lt badge-notification" {
		t.Fatalf("badge class: %q", c)
	}
	got.BadgeStyle, got.BadgeLight = models.BadgeInline, false
	if c := got.BadgeClass(); c != "badge bg-blue text-blue-fg" {
		t.Fatalf("inline badge class: %q", c)
	}
	got.BadgeDotColor = "#f1c40f"
	if got.BadgeClass() != "badge badge-custom" || got.BadgeHexFG() != "#1d273b" {
		t.Fatalf("custom text colour: %q %q", got.BadgeClass(), got.BadgeHexFG())
	}
	got.BadgeDotColor = "#8e44ad"
	if got.BadgeHexFG() != "#ffffff" {
		t.Fatalf("custom text colour on dark: %q", got.BadgeHexFG())
	}
	got.BadgeDotColor = ""

	got.BadgeType, got.BadgeText, got.BadgeDotColor, got.BadgeDotAnimated = models.BadgeTypeDot, "", "green", true
	if err := s.SaveSet(models.KindSnippets, &got); err != nil {
		t.Fatal(err)
	}
	dot, _ := s.GetSet(models.KindSnippets, st.ID)
	if !dot.IsDot() || !dot.HasBadge() || dot.BadgeClass() != "status-dot status-green status-dot-animated" {
		t.Fatalf("dot badge: %+v %q", dot, dot.BadgeClass())
	}
	dot.BadgeDotColor = "#8e44ad"
	if dot.BadgeDotHex() != "#8e44ad" || dot.BadgeClass() != "status-dot status-dot-animated" {
		t.Fatalf("custom dot colour: %q %q", dot.BadgeDotHex(), dot.BadgeClass())
	}
	dot.BadgeDotColor = ""
	if dot.HasBadge() {
		t.Fatal("dot without colour should not show")
	}

	dot.BadgeType, dot.BadgeIcon, dot.BadgeDotColor = models.BadgeTypeIcon, "shield-check", "teal"
	if err := s.SaveSet(models.KindSnippets, &dot); err != nil {
		t.Fatal(err)
	}
	icon, _ := s.GetSet(models.KindSnippets, st.ID)
	if !icon.IsIcon() || !icon.HasBadge() || icon.BadgeClass() != "badge-icon ti ti-shield-check text-teal" {
		t.Fatalf("icon badge: %+v %q", icon, icon.BadgeClass())
	}
	icon.BadgeDotColor = "#8e44ad"
	if icon.BadgeDotHex() != "#8e44ad" || icon.BadgeClass() != "badge-icon ti ti-shield-check" {
		t.Fatalf("custom icon colour: %q %q", icon.BadgeDotHex(), icon.BadgeClass())
	}
	icon.BadgeIcon = ""
	if icon.HasBadge() {
		t.Fatal("icon without name should not show")
	}
}

func TestPluginApplyAll(t *testing.T) {
	s := newStore(t)
	p := models.Plugin{Key: "crowdsec", Enabled: true, ApplyAll: true, Settings: map[string]string{"api_key": "k"}}
	if err := s.SavePlugin(p); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListPlugins()
	if err != nil {
		t.Fatal(err)
	}
	if !got["crowdsec"].Enabled || !got["crowdsec"].ApplyAll || got["crowdsec"].Settings["api_key"] != "k" {
		t.Fatalf("plugin: %+v", got["crowdsec"])
	}
	p.ApplyAll = false
	if err := s.SavePlugin(p); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ListPlugins()
	if got["crowdsec"].ApplyAll {
		t.Fatalf("apply_all not cleared: %+v", got["crowdsec"])
	}
}

func TestTxRollback(t *testing.T) {
	s := newStore(t)
	boom := errors.New("boom")
	err := s.InTx(func(tx *models.Store) error {
		h := models.RedirectHost{Domains: "a.example.com", Scheme: "auto", ForwardScheme: "auto", Target: "b.example.com", StatusCode: 301}
		if err := tx.SaveRedirectHost(&h); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	list, _ := s.ListRedirectHosts()
	if len(list) != 0 {
		t.Fatalf("rollback failed: %+v", list)
	}

	if err := s.SetSettingIfEmpty(models.KeyCaddyAdminURL, "http://caddy:2019"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettingIfEmpty(models.KeyCaddyAdminURL, "http://other:2019"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.GetSettings()
	if st.CaddyAdminURL != "http://caddy:2019" || st.AdminListen != "0.0.0.0:2019" {
		t.Fatalf("settings: %+v", st)
	}
}

func TestSetSettingIfFresh(t *testing.T) {
	s := newStore(t)
	if err := s.SetSettingIfFresh(models.KeyAdminListen, "localhost:2019"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.GetSettings(); st.AdminListen != "localhost:2019" {
		t.Fatalf("fresh install: admin listen = %q", st.AdminListen)
	}

	if err := s.AddHistory("{\n}\n", nil, "test", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettingIfFresh(models.KeyAdminListen, "127.0.0.1:2019"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.GetSettings(); st.AdminListen != "localhost:2019" {
		t.Fatalf("managed install: admin listen = %q", st.AdminListen)
	}
}

func TestUnchangedHistory(t *testing.T) {
	s := newStore(t)
	if same, err := s.HistoryUnchanged("a\n", nil); err != nil || same {
		t.Fatalf("empty history: same=%v err=%v", same, err)
	}
	for _, e := range []struct{ caddyfile, note string }{
		{"a\n", "saved"}, {"a\n", "startup"}, {"a\n", "startup"}, {"b\n", "startup"}, {"b\n", "manual"}, {"b\n", "startup"},
	} {
		if err := s.AddHistory(e.caddyfile, nil, e.note, 0); err != nil {
			t.Fatal(err)
		}
	}
	if same, _ := s.HistoryUnchanged("b\n", nil); !same {
		t.Fatal("identical config not detected")
	}
	if same, _ := s.HistoryUnchanged("b\n", []models.ConfigFile{{Path: "Caddyfile", Content: "b"}}); same {
		t.Fatal("different files reported as unchanged")
	}
	if err := s.AddHistory("b\n", nil, "saved", 0); err != nil {
		t.Fatal(err)
	}
	n, err := s.DeleteUnchangedHistory(func(note string) bool { return note == "manual" })
	if err != nil || n != 4 {
		t.Fatalf("deleted %d, err %v; want 4", n, err)
	}
	hist, _ := s.ListHistoryPage(10, 0)
	var notes []string
	for _, h := range hist {
		notes = append(notes, h.Note+":"+h.Caddyfile)
	}
	if got := strings.Join(notes, ","); got != "manual:b\n,startup:b\n,saved:a\n" {
		t.Fatalf("remaining = %q", got)
	}
}
