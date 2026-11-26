package web

import (
	"net/http"
)

func (s *Server) reapply(w http.ResponseWriter, r *http.Request) {
	if err := s.applier.Apply(currentUserID(r), s.T(r, "note.reapplied")); err != nil {
		setFlash(w, "danger", s.T(r, "flash.apply_failed", s.errText(r, err)))
	} else {
		setFlash(w, "success", s.T(r, "flash.reapplied"))
	}
	http.Redirect(w, r, localPath(r.PostFormValue("back"), "/hosts/proxy"), http.StatusSeeOther)
}
