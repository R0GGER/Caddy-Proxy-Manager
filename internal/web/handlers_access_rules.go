package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"cpm/internal/auth"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

const maxRuleName = 64

type accessRuleRow struct {
	models.AccessRule
	Hosts []models.HostRef
}

type accessRulesListData struct {
	Rules      []accessRuleRow
	UserNames  map[int64]string
	GroupNames map[int64]string
	// NoAddress warns that login rules cannot work without an access address.
	NoAddress bool
}

type accessRuleFormData struct {
	Rule   models.AccessRule
	Users  []models.User
	Groups []models.Group
	IsNew  bool
	// HasPassword tells that a shared password is stored, so the field may
	// stay empty.
	HasPassword bool
	Error       string
}

func (d accessRuleFormData) HasUser(id int64) bool  { return slices.Contains(d.Rule.UserIDs, id) }
func (d accessRuleFormData) HasGroup(id int64) bool { return slices.Contains(d.Rule.GroupIDs, id) }

func (s *Server) accessRulesList(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ListAccessRules()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	usage, err := s.store.AccessRuleUsage()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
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
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := accessRulesListData{UserNames: map[int64]string{}, GroupNames: map[int64]string{}}
	for _, u := range users {
		d.UserNames[u.ID] = u.DisplayName()
	}
	for _, g := range groups {
		d.GroupNames[g.ID] = g.Name
	}
	for _, rule := range rules {
		d.Rules = append(d.Rules, accessRuleRow{AccessRule: rule, Hosts: usage[rule.ID]})
		if rule.HasLogin() && strings.TrimSpace(st.AccessAddress) == "" {
			d.NoAddress = true
		}
	}
	s.page(w, r, http.StatusOK, "access_rules_list", s.T(r, "nav.access_rules"), "access-rules", d)
}

func (s *Server) accessRuleFormData(rule models.AccessRule, isNew bool) (accessRuleFormData, error) {
	d := accessRuleFormData{Rule: rule, IsNew: isNew}
	var err error
	if d.Users, err = s.store.ListUsers(); err != nil {
		return d, err
	}
	d.Groups, err = s.store.ListGroups()
	return d, err
}

func (s *Server) accessRuleForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	rule := models.AccessRule{AuthMode: models.AuthUser, Satisfy: models.SatisfyAll, SessionHours: models.SessionHoursDefault}
	if id > 0 {
		var err error
		if rule, err = s.store.GetAccessRule(id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	d, err := s.accessRuleFormData(rule, id == 0)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d.HasPassword = rule.AuthMode == models.AuthPassword && rule.PasswordHash != ""
	s.fragment(w, r, http.StatusOK, "access_rule_form", d)
}

// parseAccessRule reads the rule form; cur is the stored rule (zero for a
// new one) whose shared password is kept when the field is left empty.
func parseAccessRule(r *http.Request, cur models.AccessRule) (models.AccessRule, error) {
	rule := models.AccessRule{
		ID:          cur.ID,
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Description: strings.TrimSpace(r.PostFormValue("description")),
		AuthMode:    oneOf(r.PostFormValue("auth_mode"), models.AuthNone, models.AuthNone, models.AuthUser, models.AuthPassword),
		Satisfy:     oneOf(r.PostFormValue("satisfy"), models.SatisfyAll, models.SatisfyAll, models.SatisfyAny, models.SatisfyLogin),
		ApplyAll:    r.PostFormValue("apply_all") == "on",
	}
	if !rule.HasLogin() {
		rule.Satisfy = models.SatisfyAll
	}
	if rule.AuthMode == models.AuthUser {
		rule.UserIDs, rule.GroupIDs = formIDs(r, "users"), formIDs(r, "groups")
	}
	rawAllow := r.PostFormValue("allow_ips")
	if rule.Satisfy == models.SatisfyLogin {
		rawAllow = ""
	}
	allow, bad := models.NormalizeIPList(rawAllow)
	rule.AllowIPs = allow
	if bad != "" {
		rule.AllowIPs = r.PostFormValue("allow_ips")
		return rule, i18n.Errorf("access.err.ip", strconv.Quote(bad))
	}
	deny, bad := models.NormalizeIPList(r.PostFormValue("deny_ips"))
	rule.DenyIPs = deny
	if bad != "" {
		rule.DenyIPs = r.PostFormValue("deny_ips")
		return rule, i18n.Errorf("access.err.ip", strconv.Quote(bad))
	}
	rule.SessionHours = models.SessionHoursDefault
	if raw := strings.TrimSpace(r.PostFormValue("session_hours")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < models.SessionHoursMin || n > models.SessionHoursMax {
			return rule, i18n.Errorf("access.err.session", models.SessionHoursMin, models.SessionHoursMax)
		}
		rule.SessionHours = n
	}

	switch {
	case rule.Name == "" || utf8.RuneCountInString(rule.Name) > maxRuleName || strings.ContainsAny(rule.Name, "\r\n"):
		return rule, i18n.Errorf("access.err.name", maxRuleName)
	case rule.AuthMode == models.AuthNone && rule.AllowIPs == "" && rule.DenyIPs == "":
		return rule, i18n.Errorf("access.err.empty")
	case rule.AuthMode == models.AuthUser && len(rule.UserIDs) == 0 && len(rule.GroupIDs) == 0:
		return rule, i18n.Errorf("access.err.no_members")
	}
	if rule.AuthMode == models.AuthPassword {
		password := r.PostFormValue("password")
		switch {
		case password != "" && len(password) < auth.MinPassword:
			return rule, i18n.Errorf("users.err.password_length", auth.MinPassword)
		case password != "" && password != r.PostFormValue("password_confirm"):
			return rule, i18n.Errorf("users.err.password_mismatch")
		case password != "":
			hash, err := auth.HashPassword(password)
			if err != nil {
				return rule, err
			}
			rule.PasswordHash = hash
		case cur.AuthMode == models.AuthPassword && cur.PasswordHash != "":
			rule.PasswordHash = cur.PasswordHash
		default:
			return rule, i18n.Errorf("access.err.password_required")
		}
	}
	return rule, nil
}

func (s *Server) accessRuleSave(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var cur models.AccessRule
	if id > 0 {
		var err error
		if cur, err = s.store.GetAccessRule(id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	rule, err := parseAccessRule(r, cur)
	var warning error
	if err == nil {
		warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.access_rule_saved", rule.Name), func(tx *models.Store) error {
			taken, err := tx.AccessRuleNameTaken(rule.Name, id)
			if err != nil {
				return err
			}
			if taken {
				return i18n.Errorf("access.err.name_taken", strconv.Quote(rule.Name))
			}
			return tx.SaveAccessRule(&rule)
		})
	}
	if err != nil {
		rule.ID = id
		d, derr := s.accessRuleFormData(rule, id == 0)
		if derr != nil {
			s.serverError(w, r, derr)
			return
		}
		d.HasPassword = cur.AuthMode == models.AuthPassword && cur.PasswordHash != ""
		d.Error = s.errText(r, err)
		s.fragment(w, r, http.StatusUnprocessableEntity, "access_rule_form", d)
		return
	}
	s.flashResult(w, r, s.T(r, "flash.access_rule_saved", rule.Name), warning)
	ajaxRedirect(w, "/access-rules")
}

// accessRuleDelete refuses rules that hosts link, since deleting one would
// silently open those hosts.
func (s *Server) accessRuleDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	rule, err := s.store.GetAccessRule(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	usage, err := s.store.AccessRuleUsage()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if hosts := usage[id]; len(hosts) > 0 {
		setFlash(w, "danger", s.T(r, "access.err.in_use", rule.Name, hostDomains(hosts)))
		http.Redirect(w, r, "/access-rules", http.StatusSeeOther)
		return
	}
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.access_rule_deleted", rule.Name), func(tx *models.Store) error {
		return tx.DeleteAccessRule(id)
	})
	if err != nil {
		setFlash(w, "danger", s.errText(r, err))
	} else {
		s.flashResult(w, r, s.T(r, "flash.access_rule_deleted", rule.Name), warning)
	}
	http.Redirect(w, r, "/access-rules", http.StatusSeeOther)
}
