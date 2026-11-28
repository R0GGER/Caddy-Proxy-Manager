package web

import (
	"net/http"
	"strings"

	"cpm/internal/caddy"
	"cpm/internal/i18n"
	"cpm/internal/models"
)

type pluginField struct {
	caddy.PluginField
	Value   string
	HasSet  bool
	HasHelp bool
	On      bool
}

type pluginCard struct {
	Def           caddy.PluginDef
	Enabled       bool
	Command       string
	NativeCommand string
	DevURL        string
	Fields        []pluginField
}

type pluginsData struct {
	Cards         []pluginCard
	ShowBuild     bool
	XcaddyBuild   string
	NativeBuild   string
	NativeRestore string
}

func (s *Server) pluginsPage(w http.ResponseWriter, r *http.Request) {
	plugins, err := s.store.ListPlugins()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := pluginsData{ShowBuild: !s.bundledCaddy}
	var mods []string
	for _, def := range caddy.Plugins {
		p := plugins[def.Key]
		card := pluginCard{Def: def, Enabled: p.Enabled, Command: def.XcaddyCommand(), DevURL: def.DeveloperURL()}
		card.NativeCommand = caddy.NativeBuildScript(card.Command)
		for _, f := range def.Fields {
			pf := pluginField{PluginField: f, HasSet: p.Settings[f.Key] != "", On: caddy.FieldOn(p, f.Key),
				HasHelp: i18n.Has("plugin." + def.Key + ".field." + f.Key + ".help")}
			if f.Type != "password" {
				pf.Value = p.Settings[f.Key]
			}
			card.Fields = append(card.Fields, pf)
		}
		d.Cards = append(d.Cards, card)
		for _, m := range def.Modules() {
			mods = append(mods, "    --with "+m)
		}
	}
	d.XcaddyBuild = "xcaddy build \\\n" + strings.Join(mods, " \\\n")
	d.NativeBuild = caddy.NativeBuildScript(d.XcaddyBuild)
	d.NativeRestore = caddy.NativeRestoreScript
	s.page(w, r, http.StatusOK, "plugins", s.T(r, "nav.plugins"), "plugins", d)
}

type pluginOptionsCard struct {
	Def      caddy.PluginDef
	ApplyAll bool
}

type pluginOptionsData struct {
	Plugins []pluginOptionsCard
	Global  []caddy.PluginDef
}

func (s *Server) enabledPerHostPlugins() ([]pluginOptionsCard, error) {
	plugins, err := s.store.ListPlugins()
	if err != nil {
		return nil, err
	}
	var out []pluginOptionsCard
	for _, def := range caddy.Plugins {
		p := plugins[def.Key]
		if def.PerHost && p.Enabled {
			out = append(out, pluginOptionsCard{Def: def, ApplyAll: p.ApplyAll})
		}
	}
	return out, nil
}

func (s *Server) pluginOptionsPage(w http.ResponseWriter, r *http.Request) {
	cards, err := s.enabledPerHostPlugins()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	plugins, err := s.store.ListPlugins()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := pluginOptionsData{Plugins: cards}
	for _, def := range caddy.Plugins {
		if !def.PerHost && plugins[def.Key].Enabled {
			d.Global = append(d.Global, def)
		}
	}
	s.page(w, r, http.StatusOK, "plugin_options", s.T(r, "nav.plugins"), "option-plugins", d)
}

func (s *Server) pluginOptionsSave(w http.ResponseWriter, r *http.Request) {
	plugins, err := s.store.ListPlugins()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.plugin_options"), func(tx *models.Store) error {
		for _, def := range caddy.Plugins {
			p := plugins[def.Key]
			if !def.PerHost || !p.Enabled {
				continue
			}
			p.ApplyAll = r.PostFormValue("apply_all_"+def.Key) == "on"
			if err := tx.SavePlugin(p); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		setFlash(w, "danger", s.T(r, "flash.plugin_options_failed", s.errText(r, err)))
	} else {
		s.flashResult(w, r, s.T(r, "flash.plugin_options"), warning)
	}
	http.Redirect(w, r, "/options/plugins", http.StatusSeeOther)
}

func (s *Server) pluginSave(w http.ResponseWriter, r *http.Request) {
	def, ok := caddy.PluginByKey(r.PathValue("key"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	plugins, err := s.store.ListPlugins()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	old := plugins[def.Key]
	p := models.Plugin{Key: def.Key, Enabled: r.PostFormValue("enabled") == "on", ApplyAll: old.ApplyAll, Settings: map[string]string{}}
	for _, f := range def.Fields {
		if f.Toggle {
			p.Settings[f.Key+"_enabled"] = map[bool]string{true: "on", false: "off"}[r.PostFormValue(f.Key+"_enabled") == "on"]
			continue
		}
		v := strings.TrimSpace(r.PostFormValue(f.Key))
		if f.Type == "password" && v == "" {
			v = old.Settings[f.Key]
		}
		if v != "" {
			p.Settings[f.Key] = v
		}
	}

	state := map[bool]string{true: "enabled", false: "disabled"}[p.Enabled]
	warning, err := s.applier.Mutate(currentUserID(r), s.T(r, "note.plugin_"+state, def.Name), func(tx *models.Store) error {
		return tx.SavePlugin(p)
	})
	if err != nil {
		setFlash(w, "danger", s.T(r, "flash.plugin_failed", def.Name, s.errText(r, err)))
	} else {
		s.flashResult(w, r, s.T(r, "flash.plugin_"+state, def.Name), warning)
	}
	http.Redirect(w, r, "/plugins", http.StatusSeeOther)
}
