package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

type groupsListData struct {
	Groups    []models.Group
	UserNames map[int64]string
}

type groupFormData struct {
	Group models.Group
	Users []models.User
	IsNew bool
	Error string
}

// IsMember reports whether the user is a member of the group being edited.
func (d groupFormData) IsMember(id int64) bool { return slices.Contains(d.Group.MemberIDs, id) }

func (s *Server) groupsList(w http.ResponseWriter, r *http.Request) {
	groups, err := s.store.ListGroups()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	users, err := s.store.ListUsers()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := groupsListData{Groups: groups, UserNames: map[int64]string{}}
	for _, u := range users {
		d.UserNames[u.ID] = u.DisplayName()
	}
	s.page(w, r, http.StatusOK, "groups_list", s.T(r, "nav.groups"), "groups", d)
}

func (s *Server) groupFormData(g models.Group, isNew bool) (groupFormData, error) {
	users, err := s.store.ListUsers()
	return groupFormData{Group: g, Users: users, IsNew: isNew}, err
}

func (s *Server) groupForm(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var g models.Group
	if id > 0 {
		var err error
		if g, err = s.store.GetGroup(id); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	d, err := s.groupFormData(g, id == 0)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.fragment(w, r, http.StatusOK, "group_form", d)
}

func (s *Server) groupSave(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	g := models.Group{
		ID:          id,
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Description: strings.TrimSpace(r.PostFormValue("description")),
		MemberIDs:   formIDs(r, "members"),
	}
	var err error
	if g.Name == "" {
		err = i18n.Errorf("groups.err.name")
	}
	if err == nil {
		// Logins of rules that allow the group are checked on every request,
		// so a membership change takes effect without a Caddy reload.
		err = s.store.InTx(func(tx *models.Store) error {
			if id > 0 {
				if _, err := tx.GetGroup(id); err != nil {
					return err
				}
			}
			taken, err := tx.GroupNameTaken(g.Name, id)
			if err != nil {
				return err
			}
			if taken {
				return i18n.Errorf("groups.err.name_taken", strconv.Quote(g.Name))
			}
			return tx.SaveGroup(&g)
		})
	}
	if err != nil {
		d, derr := s.groupFormData(g, id == 0)
		if derr != nil {
			s.serverError(w, r, derr)
			return
		}
		d.Error = s.errText(r, err)
		s.fragment(w, r, http.StatusUnprocessableEntity, "group_form", d)
		return
	}
	setFlash(w, "success", s.T(r, "flash.group_saved", g.Name))
	ajaxRedirect(w, "/groups")
}

func (s *Server) groupDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r)
	g, err := s.store.GetGroup(id)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.store.DeleteGroup(id); err != nil {
		s.serverError(w, r, err)
		return
	}
	setFlash(w, "success", s.T(r, "flash.group_deleted", g.Name))
	http.Redirect(w, r, "/groups", http.StatusSeeOther)
}
