package models_test

import (
	"slices"
	"testing"

	"cpm/internal/models"
)

func TestSeparatorColor(t *testing.T) {
	for in, want := range map[string]string{
		"#1877BD":           "#1877bd",
		" #abc ":            "#aabbcc",
		"green":             "#2fb344",
		"#12345":            "",
		"#gggggg":           "",
		"red; background:x": "",
		"":                  "",
	} {
		if got := models.SeparatorColor(in); got != want {
			t.Errorf("SeparatorColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBaseDomain(t *testing.T) {
	for in, want := range map[string]string{
		"app.hibbit.cloud":     "hibbit.cloud",
		"hibbit.cloud":         "hibbit.cloud",
		"a.b.example.com":      "example.com",
		"*.example.com":        "example.com",
		"shop.example.co.uk":   "example.co.uk",
		"App.Example.COM:8443": "example.com",
		"192.168.1.10":         "",
		"[::1]:8080":           "",
		"localhost":            "",
		"":                     "",
	} {
		if got := models.BaseDomain(in); got != want {
			t.Errorf("BaseDomain(%q) = %q, want %q", in, got, want)
		}
	}
	if k := models.SubdomainKey("example.com", "example.com"); k != "" {
		t.Errorf("apex key = %q", k)
	}
	if a, b := models.SubdomainKey("dev.example.com", "example.com"), models.SubdomainKey("x.dev.example.com", "example.com"); a != "dev" || b != "dev.x" {
		t.Errorf("subdomain keys = %q, %q", a, b)
	}
}

func TestHostOrderAndSeparators(t *testing.T) {
	s := newStore(t)
	var ids []int64
	for _, d := range []string{"b.example.com", "a.example.com", "c.example.com"} {
		h := models.ProxyHost{Domains: d, Scheme: "auto", UpstreamScheme: "http", Destination: "127.0.0.1:80", Enabled: true}
		if err := s.SaveProxyHost(&h); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, h.ID)
	}
	hosts, _ := s.ListProxyHosts()
	pos := map[int64]int64{}
	for _, h := range hosts {
		pos[h.ID] = h.Position
	}
	if pos[ids[0]] != 1 || pos[ids[1]] != 2 || pos[ids[2]] != 3 {
		t.Fatalf("new hosts not appended: %v", pos)
	}

	sep := models.Separator{HostType: models.HostProxy, Label: "Web", Color: "bogus"}
	if err := s.SaveSeparator(&sep); err != nil {
		t.Fatal(err)
	}
	if sep.Position != 4 || sep.Color != models.SeparatorColors[0].Hex {
		t.Fatalf("separator = %+v", sep)
	}

	// The separator moves to the top, c above b; a is left out and moves to the end.
	order := []string{models.OrderToken(true, sep.ID), models.OrderToken(false, ids[2]), models.OrderToken(false, ids[0])}
	if err := s.SaveOrder(models.HostProxy, order); err != nil {
		t.Fatal(err)
	}
	hosts, _ = s.ListProxyHosts()
	pos = map[int64]int64{}
	for _, h := range hosts {
		pos[h.ID] = h.Position
	}
	seps, _ := s.ListSeparators(models.HostProxy)
	if len(seps) != 1 || seps[0].Position != 1 || pos[ids[2]] != 2 || pos[ids[0]] != 3 || pos[ids[1]] != 4 {
		t.Fatalf("order not saved: hosts %v, separators %+v", pos, seps)
	}

	// Separators of another list are not touched.
	other := models.Separator{HostType: models.HostFile, Label: "Media"}
	if err := s.SaveSeparator(&other); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveOrder(models.HostProxy, []string{models.OrderToken(true, other.ID)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSeparator(other.ID); got.Position != 1 || got.HostType != models.HostFile {
		t.Fatalf("separator of another list changed: %+v", got)
	}

	sep.Label, sep.Color = "Websites", "green"
	if err := s.SaveSeparator(&sep); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSeparator(sep.ID); got.Label != "Websites" || got.Color != "#2fb344" {
		t.Fatalf("separator not updated: %+v", got)
	}
	if err := s.DeleteSeparator(sep.ID); err != nil {
		t.Fatal(err)
	}
	if seps, _ := s.ListSeparators(models.HostProxy); len(seps) != 0 {
		t.Fatalf("separator not deleted: %+v", seps)
	}
	if all, _ := s.ListSeparators(""); len(all) != 1 {
		t.Fatalf("all separators = %+v", all)
	}
}

func TestUserHostSort(t *testing.T) {
	s := newStore(t)
	u := models.User{Email: "a@example.com", PasswordHash: "x"}
	if err := s.SaveUser(&u); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserHostSort(u.ID, `{"proxy":"manual"}`); err != nil {
		t.Fatal(err)
	}
	u.Name = "Alice"
	if err := s.SaveUser(&u); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetUser(u.ID); got.HostSort != `{"proxy":"manual"}` {
		t.Fatalf("host sort = %q", got.HostSort)
	}
	if !slices.Contains(models.SortModes(models.HostFile), models.SortType) || slices.Contains(models.SortModes(models.HostProxy), models.SortType) {
		t.Fatal("type sort only applies to file hosts")
	}
}
