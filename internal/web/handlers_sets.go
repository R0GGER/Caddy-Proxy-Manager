package web

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

// setKind describes a kind of set; Title, Singular and Intro are message keys.
type setKind struct {
	Kind     models.SetKind
	Path     string
	Title    string
	Singular string
	Intro        string
	PasteExample string
	Templates    []setTemplate
}

var (
	headerKind = setKind{
		Kind:     models.KindHeaderSets,
		Path:     "/headers",
		Title:    "sets.headers.title",
		Singular: "sets.headers.singular",
		Intro:    "sets.headers.intro",
		PasteExample: "# Security headers\n(sec_headers) {\n\theader {\n\t\tStrict-Transport-Security \"max-age=31536000; includeSubDomains; preload\"\n\t\tX-Content-Type-Options \"nosniff\"\n\t\t-Server\n\t}\n}",
		Templates:    headerTemplates,
	}
	snippetKind = setKind{
		Kind:     models.KindSnippets,
		Path:     "/snippets",
		Title:    "sets.snippets.title",
		Singular: "sets.snippets.singular",
		Intro:    "sets.snippets.intro",
		PasteExample: "# DSM Mobile\n(dsm_force_desktop) {\n\t@dsm_mobile {\n\t\tpath /\n\t\theader_regexp User-Agent (?i)(mobile|android|iphone|ipad|ipod)\n\t\tnot query forceDesktop=*\n\t}\n\trewrite @dsm_mobile ?{query}&forceDesktop=desktop\n}",
		Templates:    snippetTemplates,
	}
)

var setNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

const maxBadgeText = 20

type setListData struct {
	Kind      setKind
	Sets      []models.Set
	Templates []setTemplateView
}

type setTemplateView struct {
	setTemplate
	Active bool
}

type setEditData struct {
	Kind  setKind
	Set   models.Set
	IsNew bool
	Error string
}

func (setEditData) BadgeBGClasses() []string { return models.BadgeBGClasses }
func (setEditData) BadgeFGClasses() []string { return models.BadgeFGClasses }
func (setEditData) BadgeColors() []string    { return models.BadgeColors }

// SupportsBadge reports whether the kind supports a badge.
func (d setEditData) SupportsBadge() bool { return d.Kind.Kind == models.KindSnippets }

func (s *Server) setList(k setKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sets, err := s.store.ListSets(k.Kind)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		d := setListData{Kind: k, Sets: sets}
		for _, t := range k.Templates {
			taken, err := s.store.SetNameTaken(t.Name, k.Kind, 0)
			if err != nil {
				s.serverError(w, r, err)
				return
			}
			d.Templates = append(d.Templates, setTemplateView{setTemplate: t, Active: taken})
		}
		s.page(w, r, http.StatusOK, "sets_list", s.T(r, k.Title), strings.TrimPrefix(k.Path, "/"), d)
	}
}

func (s *Server) setActivate(k setKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := k.template(r.PathValue("name"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		st := models.Set{Name: t.Name, Description: s.T(r, t.Description), Body: t.Body}
		warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.set_saved", s.T(r, k.Singular), st.Name), func(tx *models.Store) error {
			taken, err := tx.SetNameTaken(st.Name, k.Kind, 0)
			if err != nil {
				return err
			}
			if taken {
				return i18n.Errorf("sets.name_taken", strconv.Quote(st.Name))
			}
			return tx.SaveSet(k.Kind, &st)
		}, st.Name)
		if err != nil {
			setFlash(w, "danger", s.errText(r, err))
		} else {
			s.flashResult(w, r, s.T(r, "flash.set_saved", s.T(r, k.Singular), st.Name), warning)
		}
		http.Redirect(w, r, k.Path, http.StatusSeeOther)
	}
}

func (s *Server) setEdit(k setKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idParam(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		d := setEditData{Kind: k, IsNew: id == 0}
		if id > 0 {
			st, err := s.store.GetSet(k.Kind, id)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			d.Set = st
		}
		title := s.T(r, "sets.add", s.T(r, k.Singular))
		if id > 0 {
			title = s.T(r, k.Singular) + ": " + d.Set.Name
		}
		s.page(w, r, http.StatusOK, "set_edit", title, strings.TrimPrefix(k.Path, "/"), d)
	}
}

func (s *Server) setSave(k setKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idParam(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		st := models.Set{
			ID:          id,
			Name:        strings.TrimSpace(r.PostFormValue("name")),
			Description: strings.TrimSpace(r.PostFormValue("description")),
			ApplyAll:    r.PostFormValue("apply_all") == "on",
			BadgeType:        r.PostFormValue("badge_type"),
			BadgeText:        strings.TrimSpace(r.PostFormValue("badge_text")),
			BadgeBG:          r.PostFormValue("badge_bg"),
			BadgeFG:          r.PostFormValue("badge_fg"),
			BadgeStyle:       r.PostFormValue("badge_style"),
			BadgeDotColor:    r.PostFormValue("badge_dot_color"),
			BadgeDotAnimated: r.PostFormValue("badge_dot_animated") == "on",
		}
		if st.BadgeType == "" {
			st.BadgeType = models.BadgeTypeText
		}
		if st.BadgeStyle == "" {
			st.BadgeStyle = models.BadgeNotification
		}
		body, wrapped, desc := caddy.NormalizeSetBody(r.PostFormValue("body"))
		st.Body = body
		if st.Name == "" {
			st.Name = wrapped
		}
		if st.Description == "" {
			st.Description = desc
		}

		var warning error
		err := validateSet(st)
		if err == nil {
			warning, err = s.applier.Mutate(currentUserID(r), s.T(r, "note.set_saved", s.T(r, k.Singular), st.Name), func(tx *models.Store) error {
				taken, err := tx.SetNameTaken(st.Name, k.Kind, id)
				if err != nil {
					return err
				}
				if taken {
					return i18n.Errorf("sets.name_taken", strconv.Quote(st.Name))
				}
				if id > 0 {
					if _, err := tx.GetSet(k.Kind, id); err != nil {
						return err
					}
				}
				return tx.SaveSet(k.Kind, &st)
			}, st.Name)
		}
		if err != nil {
			s.page(w, r, http.StatusUnprocessableEntity, "set_edit", s.T(r, k.Singular), strings.TrimPrefix(k.Path, "/"),
				setEditData{Kind: k, Set: st, IsNew: id == 0, Error: s.errText(r, err)})
			return
		}
		s.flashResult(w, r, s.T(r, "flash.set_saved", s.T(r, k.Singular), st.Name), warning)
		http.Redirect(w, r, k.Path, http.StatusSeeOther)
	}
}

func validateSet(st models.Set) error {
	if !setNameRe.MatchString(st.Name) {
		return i18n.Errorf("sets.err.name_chars")
	}
	if strings.HasPrefix(st.Name, caddy.ReservedPrefix) {
		return i18n.Errorf("sets.err.reserved", caddy.ReservedPrefix)
	}
	if st.Body == "" {
		return i18n.Errorf("sets.err.empty")
	}
	if strings.Count(st.Body, "{") != strings.Count(st.Body, "}") {
		return i18n.Errorf("sets.err.braces")
	}
	if utf8.RuneCountInString(st.BadgeText) > maxBadgeText ||
		(st.BadgeBG != "" && !slices.Contains(models.BadgeBGClasses, st.BadgeBG)) ||
		(st.BadgeFG != "" && !slices.Contains(models.BadgeFGClasses, st.BadgeFG)) ||
		(st.BadgeStyle != "" && st.BadgeStyle != models.BadgeNotification && st.BadgeStyle != models.BadgeInline) ||
		(st.BadgeType != "" && st.BadgeType != models.BadgeTypeText && st.BadgeType != models.BadgeTypeDot) ||
		(st.BadgeDotColor != "" && !slices.Contains(models.BadgeColors, st.BadgeDotColor)) {
		return i18n.Errorf("sets.err.badge", maxBadgeText)
	}
	return nil
}

func (s *Server) setDelete(k setKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := idParam(r)
		st, err := s.store.GetSet(k.Kind, id)
		if !ok || err != nil {
			http.NotFound(w, r)
			return
		}
		warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.set_deleted", s.T(r, k.Singular), st.Name), func(tx *models.Store) error {
			return tx.DeleteSet(k.Kind, id)
		})
		if err != nil {
			setFlash(w, "danger", s.errText(r, err))
		} else {
			s.flashResult(w, r, s.T(r, "flash.set_deleted", s.T(r, k.Singular), st.Name), warning)
		}
		http.Redirect(w, r, k.Path, http.StatusSeeOther)
	}
}
