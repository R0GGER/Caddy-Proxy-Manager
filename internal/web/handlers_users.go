package web

import (
	"net/http"
	"slices"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

type userFormData struct {
	User   models.User
	Groups []models.Group
	IsNew  bool
	Error  string
	// LastAdmin locks the admin and login switches: the user is the only
	// administrator, so CPM would become unmanageable without them.
	LastAdmin bool
}

// InGroup reports whether the user being edited is a member of the group.
func (d userFormData) InGroup(id int64) bool { return slices.Contains(d.User.GroupIDs, id) }

type usersListData struct {
	Users      []models.User
	GroupNames map[int64]string
}

func (s *Server) usersList(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	groups, err := s.store.ListGroups()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := usersListData{Users: users, GroupNames: map[int64]string{}}
	for _, g := range groups {
		d.GroupNames[g.ID] = g.Name
	}
	s.page(w, r, http.StatusOK, "users_list", s.T(r, "nav.users"), "users", d)
}

func (s *Server) userFormData(u models.User, isNew bool) (userFormData, error) {
	groups, err := s.store.ListGroups()
	if err != nil {
		return userFormData{}, err
	}
	d := userFormData{User: u, Groups: groups, IsNew: isNew}
	if !isNew {
		if stored, err := s.store.GetUser(u.ID); err == nil && stored.IsAdmin {
			d.LastAdmin = mustCount(s.store.CountAdmins()) <= 1
		}
	}
	return d, nil
}

func (s *Server) userForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	u := models.User{CanLogin: true}
	if id > 0 {
		var err error
		if u, err = s.store.GetUser(id); err != nil {
			http.NotFound(w, r)
			return
		}
		if u.GroupIDs, err = s.store.GetUserGroupIDs(id); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	data, err := s.userFormData(u, id == 0)
	if err != nil {
		s.serverError(w, r, err)
		return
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
	u.CanLogin = r.PostFormValue("can_login") == "on" || u.IsAdmin
	u.Language = formLanguage(r)
	u.GroupIDs = formIDs(r, "groups")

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
		err = s.store.InTx(func(tx *models.Store) error {
			if err := tx.SaveUser(&u); err != nil {
				return err
			}
			return tx.SetUserGroups(u.ID, u.GroupIDs)
		})
	}
	if err != nil {
		d, derr := s.userFormData(u, id == 0)
		if derr != nil {
			s.serverError(w, r, derr)
			return
		}
		d.Error = s.errText(r, err)
		s.fragment(w, r, http.StatusUnprocessableEntity, "user_form", d)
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
