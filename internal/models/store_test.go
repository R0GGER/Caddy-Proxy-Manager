package models_test

import (
	"errors"
	"path/filepath"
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
