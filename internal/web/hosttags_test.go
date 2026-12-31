package web

import (
	"slices"
	"testing"

	"cpm/internal/models"
)

func TestTagsOrderedByKind(t *testing.T) {
	d := hostListData{
		HeaderNames:  map[int64]string{1: "sec_headers"},
		SnippetNames: map[int64]string{1: "compression", 2: "block_ai_bots"},
		AccessNames:  map[int64]string{1: "family"},
		Always: []hostTag{
			{Kind: "snippet", Name: "block_ai_bots", Always: true},
			{Kind: "plugin", Name: "crowdsec", Always: true},
			{Kind: "access", Name: "family", Always: true},
		},
	}
	var got []string
	for _, tg := range d.Tags(models.HostLinks{
		HeaderSetIDs: []int64{1},
		SnippetIDs:   []int64{1},
		Plugins:      []string{"defender"},
	}) {
		got = append(got, tg.Name)
	}
	want := []string{"sec_headers", "block_ai_bots", "compression", "crowdsec", "defender", "family"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
