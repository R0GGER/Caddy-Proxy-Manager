package models_test

import (
	"slices"
	"testing"

	"cpm/internal/models"
)

func TestFileHostOptionsRoundTrip(t *testing.T) {
	s := newStore(t)
	opts := models.FileHostOptions{
		Hide: ".git\n*.env", IndexFiles: "index.html Home.HTM", DisableCanonicalURIs: true, RevealSymlinks: true,
		SortBy: "size", SortOrder: "asc", FileLimit: 500, Layout: "grid", PageLimit: 50,
	}
	h := models.FileHost{Domains: "f.example.com", Scheme: "auto", Folder: "f", Browse: true, Enabled: true, FileHostOptions: opts}
	if err := s.SaveFileHost(&h); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetFileHost(h.ID)
	if err != nil || got.FileHostOptions != opts {
		t.Fatalf("after insert: %+v %v", got.FileHostOptions, err)
	}
	if !slices.Equal(got.HideList(), []string{".git", "*.env"}) || !slices.Equal(got.IndexList(), []string{"index.html", "Home.HTM"}) {
		t.Fatalf("lists: %v %v", got.HideList(), got.IndexList())
	}

	got.FileHostOptions = models.FileHostOptions{Layout: "list"}
	if err := s.SaveFileHost(&got); err != nil {
		t.Fatal(err)
	}
	all, _ := s.ListFileHosts()
	if len(all) != 1 || all[0].FileHostOptions != (models.FileHostOptions{Layout: "list"}) {
		t.Fatalf("after update: %+v", all)
	}
}
