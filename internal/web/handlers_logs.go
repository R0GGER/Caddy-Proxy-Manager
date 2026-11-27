package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cpm/internal/logs"
)

type logSource struct {
	Value string
	Label string
}

type logsData struct {
	Enabled   bool
	Source    string
	System    logSource
	Proxies   []logSource
	Redirects []logSource
	Files     []logSource
	Levels    []string
	Limits    []int
}

var logLimits = []int{100, 200, 500, 1000}

func (s *Server) logsPage(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := logsData{
		Enabled: strings.TrimSpace(st.LogAddress) != "",
		Source:  logs.SourceSystem,
		System:  logSource{logs.SourceSystem, s.T(r, "logs.system")},
		Levels:  logs.Levels,
		Limits:  logLimits,
	}
	if v := r.URL.Query().Get("source"); logs.ValidSource(v) {
		d.Source = v
	}
	proxies, err := s.store.ListProxyHosts()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	for _, h := range proxies {
		d.Proxies = append(d.Proxies, logSource{"proxy_" + strconv.FormatInt(h.ID, 10), strings.Join(h.DomainList(), ", ")})
	}
	redirects, err := s.store.ListRedirectHosts()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	for _, h := range redirects {
		d.Redirects = append(d.Redirects, logSource{"redirect_" + strconv.FormatInt(h.ID, 10), strings.Join(h.DomainList(), ", ")})
	}
	files, err := s.store.ListFileHosts()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	for _, h := range files {
		d.Files = append(d.Files, logSource{"file_" + strconv.FormatInt(h.ID, 10), strings.Join(h.DomainList(), ", ")})
	}
	s.page(w, r, http.StatusOK, "logs", s.T(r, "nav.logs"), "logs", d)
}

// logQuery reads source, level and q; ok is false for an unknown source.
func logQuery(r *http.Request) (string, logs.Filter, bool) {
	q := r.URL.Query()
	source := q.Get("source")
	if source == "" {
		source = logs.SourceSystem
	}
	return source, logs.NewFilter(q.Get("level"), q.Get("q")), logs.ValidSource(source)
}

func (s *Server) logsEntries(w http.ResponseWriter, r *http.Request) {
	source, f, ok := logQuery(r)
	if !ok {
		http.Error(w, s.T(r, "logs.err.unknown_source"), http.StatusBadRequest)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 5000 {
		limit = 200
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{
		"size":    s.logs.Size(source),
		"entries": s.logs.Query(source, f, limit),
	})
}

func (s *Server) logsStream(w http.ResponseWriter, r *http.Request) {
	source, f, ok := logQuery(r)
	if !ok {
		http.Error(w, s.T(r, "logs.err.unknown_source"), http.StatusBadRequest)
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return
	}

	sub := s.logs.Hub.Subscribe()
	defer s.logs.Hub.Unsubscribe(sub)
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e, open := <-sub:
			if !open {
				return
			}
			if e.Source != source || !f.Match(e) {
				continue
			}
			b, _ := json.Marshal(e)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

func (s *Server) logsDownload(w http.ResponseWriter, r *http.Request) {
	source, f, ok := logQuery(r)
	if !ok {
		http.Error(w, s.T(r, "logs.err.unknown_source"), http.StatusBadRequest)
		return
	}
	name := fmt.Sprintf("cpm-%s-%s.log", source, time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	if err := s.logs.Export(w, source, f); err != nil {
		fmt.Fprintf(w, "\n[%s]\n", s.T(r, "logs.err.export_aborted", s.errText(r, err)))
	}
}
