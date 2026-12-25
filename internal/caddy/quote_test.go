package caddy

import (
	"strings"
	"testing"

	"cpm/internal/models"
)

// lexQuoted reads one quoted token the way Caddy's lexer does.
func lexQuoted(t *testing.T, s string) string {
	t.Helper()
	if s[0] == '`' {
		if strings.Index(s[1:], "`") != len(s)-2 {
			t.Fatalf("backtick token closes early: %s", s)
		}
		return s[1 : len(s)-1]
	}
	var b strings.Builder
	escaped := false
	for i := 1; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' && !escaped {
			escaped = true
			continue
		}
		if ch == '"' && !escaped {
			if i != len(s)-1 {
				t.Fatalf("token closes early: %s", s)
			}
			return b.String()
		}
		if escaped && ch != '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(ch)
		escaped = false
	}
	t.Fatalf("token is not closed: %s", s)
	return ""
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"30m":              "30m",
		"":                 `""`,
		"a b":              `"a b"`,
		`a"b`:              `"a\"b"`,
		`D:\web`:           `D:\web`,
		`pass\`:            "`pass\\`",
		`x\" }`:            "`x\\\" }`",
		"a\n}\nrespond hi": "\"a\n}\nrespond hi\"",
		"<<EOF":            `"<<EOF"`,
		"#x":               `"#x"`,
		"a\u00a0#b\u00a0c":  "\"a\u00a0#b\u00a0c\"",
	} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
	if got := quoteArg("https://a.example/{uri}#top"); got != "https://a.example/{uri}#top" {
		t.Errorf("placeholder target changed: %s", got)
	}

	// Every combination stays one token; what checkValue accepts is unchanged.
	const chars = "a\\\"` "
	var walk func(s string, n int)
	walk = func(s string, n int) {
		got := lexQuoted(t, quoteToken(s))
		if checkValue("f", s) == nil && got != s {
			t.Fatalf("quoteToken(%q) reads back as %q", s, got)
		}
		if n > 0 {
			for _, c := range chars {
				walk(s+string(c), n-1)
			}
		}
	}
	walk("", 6)
}

func TestPluginValuesCannotInject(t *testing.T) {
	const evil = "1m\n}\nrespond pwned"
	for _, def := range Plugins {
		for _, f := range def.Fields {
			if f.Setting != "" {
				continue
			}
			p := models.Plugin{Key: def.Key, Enabled: true, ApplyAll: true, Settings: map[string]string{f.Key: evil}}
			if _, err := Generate(Input{Plugins: map[string]models.Plugin{def.Key: p}}); err == nil {
				t.Errorf("%s.%s: line break accepted", def.Key, f.Key)
			}
			p.Enabled = false
			if _, err := Generate(Input{Plugins: map[string]models.Plugin{def.Key: p}}); err != nil {
				t.Errorf("%s.%s: a plugin that is off blocks the config: %v", def.Key, f.Key, err)
			}
		}
	}
	in := Input{Plugins: map[string]models.Plugin{"coraza": {Key: "coraza", Enabled: true, Settings: map[string]string{"include": "x` }"}}}}
	if _, err := Generate(in); err == nil {
		t.Error("backtick in coraza include accepted")
	}
	in = Input{Settings: models.Settings{CloudflareAPIToken: "a\nb"}, Plugins: map[string]models.Plugin{"cloudflare": {Key: "cloudflare", Enabled: true}}}
	if _, err := Generate(in); err == nil {
		t.Error("line break in Cloudflare token accepted")
	}
}

func TestRedirectTargetQuoted(t *testing.T) {
	for _, target := range []string{`https://a.example/?q="x"`, "https://a.example/`x", `https://a.example/x\`} {
		dir := redirect(models.RedirectHost{Target: target, StatusCode: 302})
		if _, got, _, _, err := parseRedir(dir); err != nil || !strings.HasSuffix(target, got) {
			t.Errorf("%s: imported as %q, %v", dir, got, err)
		}
	}
}

func TestGlobalValuesRoundTrip(t *testing.T) {
	for in, want := range map[string]string{
		`"me@example.com"`: "me@example.com",
		"`me@example.com`": "me@example.com",
		"{env.EMAIL}":      "{env.EMAIL}",
		`"{$EMAIL}"`:       "{$EMAIL}",
		"{$EMAIL}":         "{$EMAIL}",
	} {
		g, err := parseGlobalBlock("\temail " + in + "\n\tadmin \"localhost:2019\"\n")
		if err != nil || g.ACMEEmail != want || g.AdminListen != "localhost:2019" {
			t.Errorf("import of %s: %q, %q, %v", in, g.ACMEEmail, g.AdminListen, err)
		}
		// Values stored with their quotes by an older import keep working.
		out, err := Generate(Input{Settings: models.Settings{ACMEEmail: in}})
		if err != nil || !strings.Contains(out, "\temail "+want+"\n") {
			t.Errorf("render of %s: %v\n%s", in, err, out)
		}
	}
}

func TestUnusedRedirectTargetDoesNotBlock(t *testing.T) {
	h := models.RedirectHost{ID: 1, Domains: "a.example.com", Target: "x\\`", StatusCode: 301}
	gen := func(h models.RedirectHost) error {
		_, err := Generate(Input{RedirectHosts: []models.RedirectHost{h}})
		return err
	}
	if err := gen(h); err != nil {
		t.Errorf("disabled redirect blocks the config: %v", err)
	}
	h.Enabled = true
	if err := gen(h); err == nil {
		t.Error("unusable target accepted")
	}
	h.StatusCode = 404
	if err := gen(h); err != nil {
		t.Errorf("target of a 404 host blocks the config: %v", err)
	}
}
