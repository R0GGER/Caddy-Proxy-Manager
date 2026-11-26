package web

import (
	"testing"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

func TestSetTemplates(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range []setKind{headerKind, snippetKind} {
		for _, tpl := range k.Templates {
			if seen[tpl.Name] {
				t.Errorf("duplicate template name %s", tpl.Name)
			}
			seen[tpl.Name] = true
			if err := validateSet(models.Set{Name: tpl.Name, Body: tpl.Body}); err != nil {
				t.Errorf("%s: %v", tpl.Name, err)
			}
			if !i18n.Has(tpl.Description) {
				t.Errorf("%s: missing message %s", tpl.Name, tpl.Description)
			}
		}
	}
}
