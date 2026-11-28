package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"cpm/internal/health"
	"cpm/internal/models"
)

// hostHealthToggle switches the up/down checks on or off for all users, like
// the switch on the settings page.
func (s *Server) hostHealthToggle(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err == nil {
		value := ""
		if !st.HealthDisabled {
			value = "1"
		}
		err = s.store.SetSetting(models.KeyHealthDisabled, value)
	}
	switch {
	case err != nil:
		setFlash(w, "danger", s.errText(r, err))
	case st.HealthDisabled:
		setFlash(w, "success", s.T(r, "flash.health_enabled"))
	default:
		setFlash(w, "success", s.T(r, "flash.health_disabled"))
	}
	s.health.Kick()
	http.Redirect(w, r, localPath(r.PostFormValue("back"), "/hosts/proxy"), http.StatusSeeOther)
}

// hostHealthStream sends the up/down state of all hosts, followed by every
// change. A 204 tells EventSource not to reconnect while checks are off.
func (s *Server) hostHealthStream(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if st.HealthDisabled {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	sub := s.health.Subscribe()
	defer s.health.Unsubscribe(sub)

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(e health.Event) error {
		b, _ := json.Marshal(e)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return err
		}
		return rc.Flush()
	}
	if send(health.Event{Type: health.EventSnapshot, Hosts: s.health.Snapshot()}) != nil {
		return
	}

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e, open := <-sub:
			if !open || send(e) != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}
