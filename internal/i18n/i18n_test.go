package i18n

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var placeholderRe = regexp.MustCompile(`\{\d+\}`)

func placeholders(msg string) string {
	p := placeholderRe.FindAllString(msg, -1)
	sort.Strings(p)
	return strings.Join(p, ",")
}

func TestCatalogsMatchEnglish(t *testing.T) {
	en := catalogs[Default]
	if len(en) == 0 {
		t.Fatal("English catalog is empty")
	}
	for _, l := range Languages {
		c := catalogs[l.Code]
		for k, msg := range en {
			tr, ok := c[k]
			if !ok {
				t.Errorf("%s: missing key %s", l.Code, k)
				continue
			}
			if strings.TrimSpace(tr) == "" {
				t.Errorf("%s: empty message for %s", l.Code, k)
			}
			if placeholders(tr) != placeholders(msg) {
				t.Errorf("%s: %s has placeholders %q, English has %q", l.Code, k, placeholders(tr), placeholders(msg))
			}
			if strings.Count(tr, "<") != strings.Count(msg, "<") {
				t.Errorf("%s: %s has different markup than English", l.Code, k)
			}
		}
		for k := range c {
			if _, ok := en[k]; !ok {
				t.Errorf("%s: key %s does not exist in English", l.Code, k)
			}
		}
	}
}

func TestDateFormats(t *testing.T) {
	for _, l := range Languages {
		f := T(l.Code, "fmt.datetime")
		if !strings.Contains(f, "2006") || !strings.Contains(f, "15:04") {
			t.Errorf("%s: invalid date format %q", l.Code, f)
		}
	}
}

func TestT(t *testing.T) {
	if got := T("en", "history.title", 7); got != "Config version #7" {
		t.Fatalf("T: %q", got)
	}
	if got := T("xx", "history.title", 7); got != "Config version #7" {
		t.Fatalf("fallback: %q", got)
	}
	if got := T("en", "no.such.key"); got != "no.such.key" {
		t.Fatalf("missing key: %q", got)
	}
	if got := HTML("en", "proxy.confirm_delete", "<b>"); got != "Delete proxy host &lt;b&gt;?" {
		t.Fatalf("HTML escaping: %q", got)
	}
}

func TestMatch(t *testing.T) {
	cases := map[string]string{
		"":                        "",
		"de-DE,de;q=0.9,en;q=0.8": "de",
		"en-US;q=0.8,nl;q=0.95":   "nl",
		"nb-NO":                   "nb",
		"no":                      "nb",
		"nn-NO,sv;q=0.5":          "nb",
		"ja,zh;q=0.9":             "",
		"ja,fr-CA;q=0.3":          "fr",
		"pl;q=0,it;q=0.1":         "it",
	}
	for in, want := range cases {
		if got := Match(in); got != want {
			t.Errorf("Match(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Resolve("sv", "de"); got != "sv" {
		t.Errorf("preference ignored: %q", got)
	}
	if got := Resolve("", "ja"); got != Default {
		t.Errorf("default: %q", got)
	}
}

func TestErrorLocalizes(t *testing.T) {
	inner := errors.New("boom")
	err := Errorf("import.line", 3, Errorf("import.site_block", `"a.com"`, 4, inner))
	if !errors.Is(err, inner) {
		t.Fatal("errors.Is does not see the wrapped error")
	}
	if got := err.Error(); got != `line 3: site block "a.com" (line 4): boom` {
		t.Fatalf("English: %q", got)
	}
	if got, en := Localize("nl", err), err.Error(); got == en {
		t.Fatalf("not localized: %q", got)
	}
	if got := Localize("de", inner); got != "boom" {
		t.Fatalf("plain error: %q", got)
	}
}
