package caddy

import (
	"reflect"
	"strings"
	"testing"
)

const diffOld = `{
	email a@b.c
}

(cpm_error_404) {
	respond 404
}

a.example.com, www.a.example.com {
	reverse_proxy 10.0.0.1:80
}

https://b.example.com {
	reverse_proxy 10.0.0.2:80
}

c.example.com {
	redir https://d.example.com
}

`

func TestCompareConfigsSites(t *testing.T) {
	updated := strings.Replace(diffOld, "10.0.0.2:80", "10.0.0.3:80", 1)
	updated = strings.Replace(updated, "c.example.com {\n\tredir https://d.example.com\n}\n\n", "", 1)
	updated += "e.example.com {\n\tfile_server\n}\n\n"

	got := CompareConfigs(diffOld, updated)
	want := []SiteChange{
		{Addresses: []string{"b.example.com"}, Kind: SiteChanged},
		{Addresses: []string{"e.example.com"}, Kind: SiteAdded},
		{Addresses: []string{"c.example.com"}, Kind: SiteRemoved},
	}
	if !reflect.DeepEqual(got.Sites, want) {
		t.Fatalf("sites = %+v, want %+v", got.Sites, want)
	}
	if got.GlobalChanged || len(got.Snippets) != 0 {
		t.Fatalf("unexpected global/snippet change: %+v", got)
	}
}

func TestCompareConfigsCatchAll(t *testing.T) {
	old := diffOld + "https:// {\n\timport cpm_default_site\n}\n\n"
	updated := diffOld + "https:// {\n\ttls internal\n\timport cpm_default_site\n}\n\n"
	got := CompareConfigs(old, updated).Sites
	want := []SiteChange{{Addresses: []string{"https://"}, Kind: SiteChanged}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sites = %+v, want %+v", got, want)
	}
}

func TestCompareConfigsGlobalAndSnippets(t *testing.T) {
	updated := strings.Replace(diffOld, "a@b.c", "x@y.z", 1)
	updated = strings.Replace(updated, "respond 404", "respond 404 {\n\t\tclose\n\t}", 1)

	got := CompareConfigs(diffOld, updated)
	if !got.GlobalChanged {
		t.Fatal("global change not detected")
	}
	if !reflect.DeepEqual(got.Snippets, []string{"cpm_error_404"}) {
		t.Fatalf("snippets = %v", got.Snippets)
	}
	if len(got.Sites) != 0 {
		t.Fatalf("sites = %+v", got.Sites)
	}
}

func TestCompareConfigsUnchanged(t *testing.T) {
	if c := CompareConfigs(diffOld, diffOld); !c.Empty() {
		t.Fatalf("changes = %+v", c)
	}
}

func TestDiffLines(t *testing.T) {
	updated := strings.Replace(diffOld, "10.0.0.2:80", "10.0.0.3:80", 1)
	hs := DiffLines(diffOld, updated)
	if len(hs) != 1 {
		t.Fatalf("hunks = %d, want 1", len(hs))
	}
	var ops []string
	for _, l := range hs[0] {
		if l.Op != " " {
			ops = append(ops, l.Op+l.Text)
		}
	}
	want := []string{"-\treverse_proxy 10.0.0.2:80", "+\treverse_proxy 10.0.0.3:80"}
	if !reflect.DeepEqual(ops, want) {
		t.Fatalf("changed lines = %q, want %q", ops, want)
	}
	if n := len(hs[0]); n != 2+2*diffContext {
		t.Fatalf("hunk length = %d, want %d", n, 2+2*diffContext)
	}
	if hs := DiffLines(diffOld, diffOld); len(hs) != 0 {
		t.Fatalf("identical texts gave %d hunks", len(hs))
	}
}
