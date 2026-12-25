// Package logs receives Caddy's JSON logs over TCP, keeps them per source
// (the system log or the access log of one host) and serves them to the
// Logs page.
package logs

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cpm/internal/caddy"
)

// SourceSystem holds every log line that is not an access log of a host.
const SourceSystem = "system"

var sourceRe = regexp.MustCompile(`^(system|proxy_[0-9]+|redirect_[0-9]+|file_[0-9]+)$`)

// ValidSource reports whether s is a source name; it is also used as a file name.
func ValidSource(s string) bool { return sourceRe.MatchString(s) }

// SourceHost splits the source of an access log into the host type and ID.
func SourceHost(source string) (kind string, id int64, ok bool) {
	kind, raw, found := strings.Cut(source, "_")
	id, err := strconv.ParseInt(raw, 10, 64)
	return kind, id, found && err == nil
}

// Levels are the levels Caddy (zap) logs with, in display order.
var Levels = []string{"DEBUG", "INFO", "WARN", "ERROR", "PANIC", "FATAL"}

// Entry is one formatted log line.
type Entry struct {
	Seq    uint64    `json:"seq"`
	Time   time.Time `json:"-"`
	Level  string    `json:"level"`
	Source string    `json:"-"`
	Text   string    `json:"text"`
}

const timeLayout = "2006-01-02T15:04:05.000Z"

var errNotJSON = errors.New("not a JSON log line")

// Parse turns one JSON line from Caddy into an Entry.
func Parse(line []byte) (Entry, error) {
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil || m == nil {
		return Entry{}, errNotJSON
	}
	e := Entry{
		Time:  parseTime(m["ts"]),
		Level: normalizeLevel(str(m["level"])),
	}
	logger := str(m["logger"])
	e.Source = sourceOf(logger)
	if e.Source == SourceSystem {
		e.Text = formatSystem(e, logger, m)
	} else {
		e.Text = formatAccess(e, m)
	}
	return e, nil
}

func sourceOf(logger string) string {
	prefix := caddy.AccessLoggerScope + caddy.ReservedPrefix
	if rest, ok := strings.CutPrefix(logger, prefix); ok && rest != SourceSystem && ValidSource(rest) {
		return rest
	}
	return SourceSystem
}

func normalizeLevel(l string) string {
	l = strings.ToUpper(l)
	switch l {
	case "DPANIC":
		return "PANIC"
	case "WARNING":
		return "WARN"
	case "":
		return "INFO"
	}
	return l
}

func parseTime(v any) time.Time {
	switch t := v.(type) {
	case float64:
		sec := math.Floor(t)
		return time.Unix(int64(sec), int64(math.Round((t-sec)*1e6))*1e3).UTC()
	case string:
		if f, err := strconv.ParseFloat(t, 64); err == nil {
			return parseTime(f)
		}
		if ts, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return ts.UTC()
		}
	}
	return time.Now().UTC()
}

func str(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprint(t)
	}
}

func prefix(e Entry) string {
	return fmt.Sprintf("%s %-7s ", e.Time.Format(timeLayout), e.Level)
}

func formatSystem(e Entry, logger string, m map[string]any) string {
	var b strings.Builder
	b.WriteString(prefix(e))
	if logger != "" {
		b.WriteString("[" + logger + "] ")
	}
	b.WriteString(str(m["msg"]))
	for _, k := range []string{"level", "ts", "logger", "msg"} {
		delete(m, k)
	}
	if len(m) > 0 {
		if extra, err := json.Marshal(m); err == nil {
			b.WriteString(" ")
			b.Write(extra)
		}
	}
	return b.String()
}

// formatAccess renders an access log line, for example:
// 2026-11-23T23:15:22.994Z INFO    200 GET app.example.com /path 12ms 1.2.3.4 "curl/8.0"
func formatAccess(e Entry, m map[string]any) string {
	req, _ := m["request"].(map[string]any)
	ip := str(req["client_ip"])
	if ip == "" {
		ip = str(req["remote_ip"])
	}
	ua := ""
	if h, ok := req["headers"].(map[string]any); ok {
		if v, ok := h["User-Agent"].([]any); ok && len(v) > 0 {
			ua = str(v[0])
		}
	}
	status := str(m["status"])
	if status == "" || status == "0" {
		status = "-"
	}
	var dur string
	if d, ok := m["duration"].(float64); ok {
		dur = formatDuration(time.Duration(d * float64(time.Second)))
	}
	line := fmt.Sprintf("%s%s %s %s %s %s %s %q", prefix(e), status, str(req["method"]), str(req["host"]), str(req["uri"]), dur, ip, ua)
	if msg := str(m["msg"]); msg != "" && msg != "handled request" {
		line += " " + msg
	}
	if errMsg := str(m["err"]); errMsg != "" {
		line += " err=" + errMsg
	}
	return line
}

func formatDuration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return strconv.FormatInt(d.Microseconds(), 10) + "µs"
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	default:
		return strconv.FormatFloat(d.Seconds(), 'f', 2, 64) + "s"
	}
}

// Filter selects entries by exact level and a case-insensitive search text.
type Filter struct {
	Level string
	Query string
}

func NewFilter(level, query string) Filter {
	f := Filter{Query: strings.ToLower(strings.TrimSpace(query))}
	level = strings.ToUpper(strings.TrimSpace(level))
	for _, l := range Levels {
		if l == level {
			f.Level = l
		}
	}
	return f
}

func (f Filter) Match(e Entry) bool {
	if f.Level != "" && e.Level != f.Level {
		return false
	}
	return f.Query == "" || strings.Contains(strings.ToLower(e.Text), f.Query)
}
