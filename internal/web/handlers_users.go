package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"cpm/internal/auth"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

type userFormData struct {
	User   models.User
	Groups []models.Group
	IsNew  bool
	Error  string
	// LastAdmin locks the admin switch: the user is the only administrator,
	// so CPM would become unmanageable without it.
	LastAdmin bool
	Policy    auth.Policy
	// MailConfigured enables "send the invitation by mail".
	MailConfigured bool
	// PasswordMode is "set" (the administrator types the password) or
	// "invite" (the user chooses one through a link); SendMail mails the
	// invitation.
	PasswordMode string
	SendMail     bool
}

// Values of userFormData.PasswordMode.
const (
	passwordModeSet    = "set"
	passwordModeInvite = "invite"
)

// inviteData is the invitation screen: the form that creates a new link for
// an existing user, or the message after creating one.
type inviteData struct {
	User           models.User
	MailConfigured bool
	Error          string
	// Subject and Message are the invitation; empty shows the form.
	Subject string
	Message string
	// MailSent tells that the message was mailed; MailError why that failed.
	MailSent  bool
	MailError string
}

// WhatsAppURL opens WhatsApp with the message filled in.
func (d inviteData) WhatsAppURL() string {
	return "https://wa.me/?text=" + strings.ReplaceAll(url.QueryEscape(d.Message), "+", "%20")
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
	st, err := s.store.GetSettings()
	if err != nil {
		return userFormData{}, err
	}
	d := userFormData{User: u, Groups: groups, IsNew: isNew, Policy: auth.PolicyOf(st),
		MailConfigured: st.MailConfigured(), PasswordMode: passwordModeSet}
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
	var u models.User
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
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	isNew := id == 0
	wasAdmin := u.IsAdmin
	u.Name = strings.TrimSpace(r.PostFormValue("name"))
	u.Email = strings.TrimSpace(r.PostFormValue("email"))
	u.IsAdmin = r.PostFormValue("is_admin") == "on"
	u.Language = formLanguage(r)
	u.GroupIDs = formIDs(r, "groups")

	mode, sendMail := passwordModeSet, false
	// Administrators are never invited: they get a password right away.
	if isNew && !u.IsAdmin {
		mode = oneOf(r.PostFormValue("password_mode"), passwordModeSet, passwordModeSet, passwordModeInvite)
		sendMail = r.PostFormValue("send_mail") == "on"
	}
	password := r.PostFormValue("password")
	if mode == passwordModeInvite {
		password = ""
	}
	err = validateUser(&u, password, r.PostFormValue("password_confirm"), isNew && mode == passwordModeSet, auth.PolicyOf(st))
	if err == nil && sendMail && !st.MailConfigured() {
		err = i18n.Errorf("mail.err.not_configured")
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
			// Counted after saving, inside the transaction: two administrators
			// who demote each other at the same time cannot both succeed.
			if wasAdmin && !u.IsAdmin {
				if n, err := tx.CountAdmins(); err != nil {
					return err
				} else if n == 0 {
					return i18n.Errorf("users.err.last_admin_demote")
				}
			}
			return tx.SetUserGroups(u.ID, u.GroupIDs)
		})
	}
	if err != nil {
		d, derr := s.userFormData(u, isNew)
		if derr != nil {
			s.serverError(w, r, derr)
			return
		}
		d.Error = s.errText(r, err)
		d.PasswordMode, d.SendMail = mode, sendMail
		s.fragment(w, r, http.StatusUnprocessableEntity, "user_form", d)
		return
	}
	if u.ID == currentUserID(r) {
		if saved, err := s.store.GetUser(u.ID); err == nil {
			s.auth.RenewSession(w, r, saved)
		}
	}
	setFlash(w, "success", s.T(r, "flash.user_saved", u.Email))
	if !isNew || u.IsAdmin {
		ajaxRedirect(w, "/users")
		return
	}
	d, err := s.invitation(r, st, u, password, sendMail)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.fragment(w, r, http.StatusOK, "user_invite", d)
}

// invitation builds the invitation of u, with password in it, or with a new
// link to choose a password when password is empty, and mails it on request.
func (s *Server) invitation(r *http.Request, st models.Settings, u models.User, password string, sendMail bool) (inviteData, error) {
	base := linkBase(r, st)
	site := siteName(base)
	lang := i18n.Resolve(u.Language, r.Header.Get("Accept-Language"))
	parts := []string{
		i18n.T(lang, "invite.greeting", u.DisplayName()),
		i18n.T(lang, "invite.intro", site),
		i18n.T(lang, "invite.email", u.Email),
	}
	if password == "" {
		token, err := s.store.CreatePasswordToken(u.ID, models.TokenInvite, models.InviteTokenTTL)
		if err != nil {
			return inviteData{}, err
		}
		parts = append(parts, i18n.T(lang, "invite.link", base+"/password/reset?token="+token, int(models.InviteTokenTTL.Hours()/24)))
	} else {
		parts = append(parts, i18n.T(lang, "invite.password", password))
	}
	// Administrators are never invited, so the user only logs in to sites.
	parts = append(parts, i18n.T(lang, "invite.sites"))
	d := inviteData{
		User:           u,
		MailConfigured: st.MailConfigured(),
		Subject:        i18n.T(lang, "invite.subject", site),
		Message:        strings.Join(parts, "\n\n"),
	}
	if sendMail {
		if err := s.deliver(st, u.Email, d.Subject, d.Message); err != nil {
			d.MailError = s.errText(r, err)
		} else {
			d.MailSent = true
		}
	}
	return d, nil
}

func (s *Server) inviteUser(w http.ResponseWriter, r *http.Request) (models.User, models.Settings, bool) {
	id, ok := idParam(r)
	if !ok || id == 0 {
		http.NotFound(w, r)
		return models.User{}, models.Settings{}, false
	}
	u, err := s.store.GetUser(id)
	if err != nil || u.IsAdmin {
		http.NotFound(w, r)
		return u, models.Settings{}, false
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return u, st, false
	}
	return u, st, true
}

// userInviteForm asks whether to mail a new invitation link.
func (s *Server) userInviteForm(w http.ResponseWriter, r *http.Request) {
	u, st, ok := s.inviteUser(w, r)
	if !ok {
		return
	}
	s.fragment(w, r, http.StatusOK, "user_invite", inviteData{User: u, MailConfigured: st.MailConfigured()})
}

// userInvite creates a new invitation link for an existing user.
func (s *Server) userInvite(w http.ResponseWriter, r *http.Request) {
	u, st, ok := s.inviteUser(w, r)
	if !ok {
		return
	}
	sendMail := r.PostFormValue("send_mail") == "on"
	if sendMail && !st.MailConfigured() {
		s.fragment(w, r, http.StatusUnprocessableEntity, "user_invite",
			inviteData{User: u, Error: s.T(r, "mail.err.not_configured")})
		return
	}
	d, err := s.invitation(r, st, u, "", sendMail)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.fragment(w, r, http.StatusOK, "user_invite", d)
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
	if id == currentUserID(r) {
		setFlash(w, "danger", s.T(r, "flash.user_delete_self"))
		http.Redirect(w, r, "/users", http.StatusSeeOther)
		return
	}
	err = s.store.InTx(func(tx *models.Store) error {
		if err := tx.DeleteUser(id); err != nil {
			return err
		}
		if n, err := tx.CountAdmins(); err != nil {
			return err
		} else if n == 0 {
			return errLastAdmin
		}
		return nil
	})
	switch {
	case errors.Is(err, errLastAdmin):
		setFlash(w, "danger", s.T(r, "flash.user_delete_last_admin"))
	case err != nil:
		s.serverError(w, r, err)
		return
	default:
		setFlash(w, "success", s.T(r, "flash.user_deleted", u.Email))
	}
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}

// errLastAdmin undoes a change that would leave CPM without administrator.
var errLastAdmin = errors.New("users: last administrator")

// userRevokeSessions ends all sessions of a user, in CPM and on protected
// hosts. The user can log in again with the same password.
func (s *Server) userRevokeSessions(w http.ResponseWriter, r *http.Request) {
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
	if err := s.store.RevokeUserSessions(id); err != nil {
		s.serverError(w, r, err)
		return
	}
	setFlash(w, "success", s.T(r, "flash.user_sessions_revoked", u.Email))
	http.Redirect(w, r, "/users", http.StatusSeeOther)
}

// profileRevokeSessions logs the current user out everywhere, also here.
func (s *Server) profileRevokeSessions(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RevokeUserSessions(currentUserID(r)); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.auth.ClearSession(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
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
