package caddy

import (
	"strings"
	"unicode"

	"cpm/internal/i18n"
)

// quote renders a setting as exactly one Caddyfile token.
func quote(s string) string {
	if strings.ContainsAny(s, "{}#") {
		return quoteToken(s)
	}
	return quoteArg(s)
}

// quoteArg is quote for values that may hold placeholders such as {uri},
// which stay readable without quotes.
func quoteArg(s string) string {
	// Caddy ends a token at any Unicode whitespace, such as a no-break space.
	if s == "" || strings.ContainsAny(s, "\"`") || strings.IndexFunc(s, unicode.IsSpace) >= 0 || strings.HasPrefix(s, "#") ||
		strings.HasPrefix(s, "<<") || strings.HasPrefix(s, `\`) || strings.HasSuffix(s, `\`) {
		return quoteToken(s)
	}
	return s
}

// quoteToken puts s in quotes. Between double quotes Caddy only knows the
// escape \", so a backslash can neither be escaped nor stand right before a
// quote; values with a backslash go between backticks, where everything is
// literal.
func quoteToken(s string) string {
	if strings.Contains(s, `\`) && !strings.Contains(s, "`") {
		return "`" + s + "`"
	}
	var b strings.Builder
	b.WriteByte('"')
	run := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			if run%2 == 1 {
				// Not representable, see checkValue; never close the string early.
				b.WriteByte('\\')
			}
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
		if s[i] == '\\' {
			run++
		} else {
			run = 0
		}
	}
	if run%2 == 1 {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

// quoteWords quotes every word of a list by itself.
func quoteWords(list []string) string {
	out := make([]string, len(list))
	for i, w := range list {
		out[i] = quote(w)
	}
	return strings.Join(out, " ")
}

// checkValue refuses a value that cannot be written to a Caddyfile unchanged:
// one with a line break, or with both a backslash and a backtick. name tells
// the user which field it is.
func checkValue(name, v string) error {
	if strings.ContainsAny(v, "\r\n\x00") || (strings.Contains(v, `\`) && strings.Contains(v, "`")) {
		return i18n.Errorf("generator.unsafe_value", name)
	}
	return nil
}

// unquoteToken undoes quoteToken for a token without whitespace.
func unquoteToken(s string) string {
	if len(s) >= 2 && s[0] == s[len(s)-1] {
		switch s[0] {
		case '`':
			return s[1 : len(s)-1]
		case '"':
			return strings.ReplaceAll(s[1:len(s)-1], `\"`, `"`)
		}
	}
	return s
}
