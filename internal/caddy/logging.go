package caddy

import (
	"fmt"
	"strings"

	"cpm/internal/models"
)

// Logger names Caddy Proxy Manager gives Caddy's loggers. Access logs of a
// site end up under "http.log.access.<name>".
const (
	SystemLogger      = ReservedPrefix + "system"
	AccessLoggerScope = "http.log.access."
)

func ProxyLogger(id int64) string    { return fmt.Sprintf("%sproxy_%d", ReservedPrefix, id) }
func RedirectLogger(id int64) string { return fmt.Sprintf("%sredirect_%d", ReservedPrefix, id) }
func FileLogger(id int64) string     { return fmt.Sprintf("%sfile_%d", ReservedPrefix, id) }

func logLevel(s models.Settings) string {
	switch l := strings.ToUpper(strings.TrimSpace(s.LogLevel)); l {
	case "DEBUG", "INFO", "WARN", "ERROR":
		return l
	}
	return "INFO"
}

// netOutput sends JSON lines to the collector. soft_start (Caddy 2.7+) keeps
// Caddy running while Caddy Proxy Manager is unreachable.
func netOutput(addr string) string {
	return "output net " + quote(addr) + " {\n\tsoft_start\n}\nformat json"
}

// systemLog is the global logger for everything except access logs.
func systemLog(s models.Settings) []string {
	addr := strings.TrimSpace(s.LogAddress)
	if addr == "" {
		return nil
	}
	return []string{"log " + SystemLogger + " {\n" + indent(netOutput(addr)+"\nlevel "+logLevel(s)+"\nexclude http.log.access") + "}"}
}

// siteLog is the access log of one site block.
func siteLog(s models.Settings, name string) []string {
	addr := strings.TrimSpace(s.LogAddress)
	if addr == "" {
		return nil
	}
	return []string{"log " + name + " {\n" + indent(netOutput(addr)) + "}"}
}
