package web

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"cpm/internal/models"
)

const (
	faviconMaxBytes   = 256 << 10
	faviconHitTTL     = 24 * time.Hour
	faviconMissTTL    = time.Hour
	faviconMaxEntries = 2000
)

// faviconAPIBase serves icons by domain or service name, e.g. /plex.
const faviconAPIBase = "https://faviconapi.com/"

// faviconNameRe matches a bare service name typed in the favicon field.
var faviconNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

var faviconHostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

type faviconEntry struct {
	data        []byte
	contentType string
	expires     time.Time
}

// faviconCache fetches favicons from faviconapi.com (or a custom URL) and keeps
// them in memory. Misses are cached too, so unknown domains are not looked up
// on every page view.
type faviconCache struct {
	api    string
	client *http.Client

	mu      sync.Mutex
	entries map[string]faviconEntry
}

func newFaviconCache() *faviconCache {
	return &faviconCache{
		api:     faviconAPIBase,
		client:  &http.Client{Timeout: 10 * time.Second},
		entries: map[string]faviconEntry{},
	}
}

// faviconHost turns a source domain into the hostname to look up: lowercase,
// without port and without a leading wildcard. Subdomains are kept as they are.
func faviconHost(domain string) (string, bool) {
	d := strings.ToLower(strings.TrimSpace(domain))
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	d = strings.TrimPrefix(d, "*.")
	if len(d) == 0 || len(d) > 253 || !faviconHostRe.MatchString(d) {
		return "", false
	}
	return d, true
}

// validFaviconURL reports whether u is an absolute http(s) URL.
func validFaviconURL(u string) bool {
	p, err := url.Parse(u)
	return err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != ""
}

// faviconSrc is the image URL for a domain in the UI. The version parameter
// changes with the custom URL so browsers drop their cached copy.
func faviconSrc(domain, customURL string) string {
	src := "/favicon/" + url.PathEscape(strings.ToLower(domain))
	if customURL != "" {
		sum := sha256.Sum256([]byte(customURL))
		src += "?v=" + hex.EncodeToString(sum[:4])
	}
	return src
}

func (c *faviconCache) get(host, source string) (faviconEntry, bool) {
	key := host + "|" + source
	now := time.Now()
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && now.Before(e.expires) {
		return e, e.data != nil
	}

	e = c.fetch(source)
	c.mu.Lock()
	if len(c.entries) >= faviconMaxEntries {
		for k, v := range c.entries {
			if now.After(v.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= faviconMaxEntries {
			c.entries = map[string]faviconEntry{}
		}
	}
	c.entries[key] = e
	c.mu.Unlock()
	return e, e.data != nil
}

func (c *faviconCache) fetch(source string) faviconEntry {
	miss := faviconEntry{expires: time.Now().Add(faviconMissTTL)}
	req, err := http.NewRequest(http.MethodGet, source, nil)
	if err != nil {
		return miss
	}
	req.Header.Set("Accept", "image/*")
	resp, err := c.client.Do(req)
	if err != nil {
		return miss
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return miss
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !strings.HasPrefix(ct, "image/") {
		return miss
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, faviconMaxBytes+1))
	if err != nil || len(data) == 0 || len(data) > faviconMaxBytes {
		return miss
	}
	return faviconEntry{data: data, contentType: ct, expires: time.Now().Add(faviconHitTTL)}
}

func (s *Server) favicon(w http.ResponseWriter, r *http.Request) {
	if on, err := s.faviconsEnabled(); err != nil {
		s.serverError(w, r, err)
		return
	} else if !on {
		faviconMissing(w)
		return
	}
	domain := strings.ToLower(r.PathValue("domain"))
	host, ok := faviconHost(domain)
	if !ok {
		faviconMissing(w)
		return
	}
	source := s.favicons.api + host
	if custom, err := s.store.FaviconURL(domain); err == nil && validFaviconURL(custom) {
		source = custom
	} else if err != nil && err != models.ErrNotFound {
		s.serverError(w, r, err)
		return
	}
	e, ok := s.favicons.get(host, source)
	if !ok {
		faviconMissing(w)
		return
	}
	h := w.Header()
	h.Set("Content-Type", e.contentType)
	h.Set("Cache-Control", "private, max-age=86400")
	w.Write(e.data)
}

func faviconMissing(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusNotFound)
}
