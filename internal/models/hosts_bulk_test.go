package models_test

import (
	"slices"
	"testing"

	"cpm/internal/models"
)

func TestHostLinksApply(t *testing.T) {
	l := models.HostLinks{
		HeaderSetIDs:       []int64{1},
		SnippetIDs:         []int64{5},
		ExcludedSnippetIDs: []int64{9},
		Plugins:            []string{"umami"},
	}
	l.Apply(models.LinkChange{
		Add:           true,
		HeaderSetIDs:  []int64{1, 2},
		SnippetIDs:    []int64{9},
		Plugins:       []string{"crowdsec"},
		AllSnippetIDs: []int64{9},
	})
	if !slices.Equal(l.HeaderSetIDs, []int64{1, 2}) || len(l.ExcludedSnippetIDs) != 0 || !slices.Equal(l.Plugins, []string{"umami", "crowdsec"}) {
		t.Fatalf("after add: %+v", l)
	}
	if !slices.Equal(l.SnippetIDs, []int64{5}) {
		t.Fatalf("apply-all snippet must not be linked: %+v", l.SnippetIDs)
	}

	l.Apply(models.LinkChange{
		HeaderSetIDs:  []int64{1},
		SnippetIDs:    []int64{9, 5},
		Plugins:       []string{"umami"},
		AllSnippetIDs: []int64{9},
	})
	if !slices.Equal(l.HeaderSetIDs, []int64{2}) || len(l.SnippetIDs) != 0 || !slices.Equal(l.ExcludedSnippetIDs, []int64{9}) || !slices.Equal(l.Plugins, []string{"crowdsec"}) {
		t.Fatalf("after remove: %+v", l)
	}
}

func TestSetHostLinksKeepsHost(t *testing.T) {
	s := newStore(t)
	h := models.FileHost{Domains: "f.example.com", Scheme: "auto", Folder: "f", Enabled: true}
	h.Plugins = []string{"umami"}
	if err := s.SaveFileHost(&h); err != nil {
		t.Fatal(err)
	}
	ref, links, err := s.GetHost(models.HostFile, h.ID)
	if err != nil || ref.Domains != "f.example.com" || !ref.Enabled {
		t.Fatalf("GetHost: %+v %v", ref, err)
	}
	links.Apply(models.LinkChange{Add: true, Plugins: []string{"crowdsec"}})
	if err := s.SetHostLinks(models.HostFile, h.ID, links); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHostEnabled(models.HostFile, h.ID, false); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetFileHost(h.ID)
	if got.Enabled || got.Folder != "f" || !got.HasPlugin("umami") || !got.HasPlugin("crowdsec") {
		t.Fatalf("unexpected host: %+v", got)
	}
	if _, _, err := s.GetHost("bogus", h.ID); err != models.ErrNotFound {
		t.Fatalf("unknown type: %v", err)
	}
}
