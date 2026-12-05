package caddy

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"cpm/internal/models"
)

func TestManualTemplateSite(t *testing.T) {
	out := os.Getenv("CPM_MANUAL_OUT")
	if out == "" {
		t.Skip()
	}
	in := Input{Settings: models.Settings{FileServerRoot: "/srv"}}
	for i, tpl := range models.FileTemplates {
		in.FileHosts = append(in.FileHosts, models.FileHost{
			ID: int64(i + 1), Domains: fmt.Sprintf("localhost:%d", 8081+i), Scheme: "http", Folder: tpl,
			Browse: true, Enabled: true, FileHostOptions: models.FileHostOptions{Template: tpl, SortBy: "namedirfirst"},
		})
	}
	flat, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "Caddyfile"), []byte(flat), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTemplateAssets(filepath.Join(out, "srv")); err != nil {
		t.Fatal(err)
	}
}
