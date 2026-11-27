package web

import (
	"net/http"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

type userFormData struct {
	User  models.User
	IsNew bool
	Error string
}

func (s *Server) usersList(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.page(w, r, http.StatusOK, "users_list", s.T(r, "nav.users"), "users", users)
}

func (s *Server) userForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	data := userFormData{IsNew: id == 0}
	if id > 0 {
		u, err := s.store.GetUser(id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		data.User = u
	}
	s.fragment(w, r, http.StatusOK, "user_form", data)
}

func (s *Server) userSave(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var u models.User
	if id > 0 {
		var err error
		if u, err = s.store.GetUser(id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	wasAdmin := u.IsAdmin
	u.Name = strings.TrimSpace(r.PostFormValue("name"))
	u.Email = strings.TrimSpace(r.PostFormValue("email"))
	u.IsAdmin = r.PostFormValue("is_admin") == "on"
	u.Language = formLanguage(r)

	err := validateUser(&u, r.PostFormValue("password"), r.PostFormValue("password_confirm"), id == 0)
	if err == nil && wasAdmin && !u.IsAdmin {
		if n, _ := s.store.CountAdmins(); n <= 1 {
			err = i18n.Errorf("users.err.last_admin_demote")
		}
	}
	if err == nil {
		if other, e := s.store.GetUserByEmail(u.Email); e == nil && other.ID != u.ID {
			err = i18n.Errorf("users.err.email_taken")
		}
	}
	if err == nil {
		err = s.store.SaveUser(&u)
	}
	if err != nil {
		s.fragment(w, r, http.StatusUnprocessableEntity, "user_form", userFormData{User: u, IsNew: id == 0, Error: s.errText(r, err)})
		return
	}
	setFlash(w, "success", s.T(r, "flash.user_saved", u.Email))
	ajaxRedirect(w, "/users")
}

func (s *Server) userDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok || id == 0 {
		http.NotFound(w, r)
		return
	}
	u, err := s.store.GetUser(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case id == currentUserID(r):
		setFlash(w, "danger", s.T(r, "flash.user_delete_self"))
	case u.IsAdmin && mustCount(s.store.CountAdmins()) <= 1:
		setFlash(w, "danger", s.T(r, "flash.user_delete_last_admin"))
	default:
		if err := s.store.DeleteUser(id); err != nil {
			s.serverError(w, r, err)
			return
		}
		setFlash(w, "success", s.T(r, "flash.user_deleted", u.Email))
	}
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}

// profileLanguage stores the UI language of the logged in user.
func (s *Server) profileLanguage(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetUserLanguage(currentUserID(r), formLanguage(r)); err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, localPath(r.PostFormValue("back"), "/"), http.StatusSeeOther)
}

// formTheme reads a posted theme; unknown values mean "follow the system".
func formTheme(r *http.Request) string {
	switch r.PostFormValue("theme") {
	case "light", "dark":
		return r.PostFormValue("theme")
	default:
		return ""
	}
}

// profileTheme stores the UI theme of the logged in user.
func (s *Server) profileTheme(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetUserTheme(currentUserID(r), formTheme(r)); err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, localPath(r.PostFormValue("back"), "/"), http.StatusSeeOther)
}

func mustCount(n int, err error) int {
	if err != nil {
		return 0
	}
	return n
}
