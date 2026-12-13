package web

import (
	"errors"
	"net/http"
	"slices"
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
	// Path fields: Source is folder or custom, FolderPath the path in folder
	// mode, File the picked file and Files the uploaded files to pick from.
	Source     string
	FolderPath string
	File        string
	Files       []fileEntry
	FileMissing bool
}

type pluginCard struct {
	Def           caddy.PluginDef
	Enabled       bool
	ApplyAll      bool
	Command       string
	NativeCommand string
	DevURL        string
	Fields        []pluginField
}

type pluginGroup struct {
	Category string
	Cards    []pluginCard
}

type pluginsData struct {
	// Manage selects the "Activate & configure" tab; Open is the plugin to expand there.
	Manage        bool
	Upload        bool
	Open          string
	Files         []pluginFilesCard
	Unreachable   bool
	FileRoot      string
	MaxUpload     string
	PerHost       []pluginCard
	Global        []caddy.PluginDef
	Groups        []pluginGroup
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
	globals, err := s.store.SettingValues()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	st, err := s.store.GetSettings()
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	q := r.URL.Query()
	d := pluginsData{ShowBuild: !s.bundledCaddy, Manage: q.Get("tab") == "manage", Upload: q.Get("tab") == "upload", Open: q.Get("open"),
		Unreachable: !fileRootReachable(st), FileRoot: st.FileRoot(), MaxUpload: formatSize(maxUploadBytes)}
	var mods []string
	cards := map[string][]pluginCard{}
	for _, def := range caddy.Plugins {
		p := plugins[def.Key]
		if p.Enabled && def.PerHost {
			d.PerHost = append(d.PerHost, pluginCard{Def: def, Enabled: true, ApplyAll: p.ApplyAll})
		} else if p.Enabled {
			d.Global = append(d.Global, def)
		}
		var files []fileEntry
		if def.UsesFiles() {
			files = pluginFileList(st, def.Key)
			if p.Enabled {
				d.Files = append(d.Files, pluginFilesCard{Def: def, Dir: st.PluginDir(def.Key), Files: files})
			}
		}
		card := pluginCard{Def: def, Enabled: p.Enabled, ApplyAll: p.ApplyAll, Command: def.XcaddyCommand(), DevURL: def.DeveloperURL()}
		card.NativeCommand = caddy.NativeBuildScript(card.Command)
		for _, f := range def.Fields {
			pf := pluginField{PluginField: f, HasSet: p.Settings[f.Key] != "", On: caddy.FieldOn(p, f.Key),
				HasHelp: i18n.Has("plugin." + def.Key + ".field." + f.Key + ".help")}
			if f.Setting != "" {
				pf.HasSet = globals[f.Setting] != ""
			}
			if f.Type != "password" {
				pf.Value = p.Settings[f.Key]
			}
			if f.Path != "" {
				pf.Source = caddy.PathSource(p, f.Key)
				pf.Files = files
				if f.Path == caddy.PathFile && pf.Source == caddy.SourceFolder {
					pf.File, pf.Value = pf.Value, ""
					pf.FileMissing = pf.File != "" && !slices.ContainsFunc(files, func(e fileEntry) bool { return e.Name == pf.File })
				}
				pf.FolderPath = caddy.FolderPath(f, st.PluginDir(def.Key), pf.File)
				if pf.FolderPath == "" {
					pf.FolderPath = st.PluginDir(def.Key) + "/"
				}
			}
			card.Fields = append(card.Fields, pf)
		}
		cards[def.Category] = append(cards[def.Category], card)
		for _, m := range def.Modules() {
			mods = append(mods, "    --with "+m)
		}
	}
	for _, c := range caddy.Categories {
		if len(cards[c]) > 0 {
			d.Groups = append(d.Groups, pluginGroup{Category: c, Cards: cards[c]})
		}
	}
	d.XcaddyBuild = "xcaddy build \\\n" + strings.Join(mods, " \\\n")
	d.NativeBuild = caddy.NativeBuildScript(d.XcaddyBuild)
	d.NativeRestore = caddy.NativeRestoreScript
	s.page(w, r, http.StatusOK, "plugins", s.T(r, "nav.plugins"), "option-plugins", d)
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
	back := "/options/plugins?tab=manage&open=" + def.Key + "#plugin-" + def.Key
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				setFlash(w, "danger", s.T(r, "files.err.too_large", formatSize(maxUploadBytes)))
			} else {
				setFlash(w, "danger", s.T(r, "files.err.failed", s.T(r, "files.upload"), err))
			}
			filesDone(w, r, back)
			return
		}
		defer r.MultipartForm.RemoveAll()
	}
	old := plugins[def.Key]
	p := models.Plugin{Key: def.Key, Enabled: r.PostFormValue("enabled") == "on", ApplyAll: old.ApplyAll, Settings: map[string]string{}}
	globals := map[string]string{}
	for _, f := range def.Fields {
		if f.Toggle {
			p.Settings[f.Key+"_enabled"] = map[bool]string{true: "on", false: "off"}[r.PostFormValue(f.Key+"_enabled") == "on"]
			continue
		}
		v := strings.TrimSpace(r.PostFormValue(f.Key))
		if f.Path != "" {
			src := r.PostFormValue(f.Key + "_source")
			if src != caddy.SourceCustom {
				src = caddy.SourceFolder
			}
			p.Settings[f.Key+"_source"] = src
			if src == caddy.SourceFolder && f.Path == caddy.PathFile {
				if v = r.PostFormValue(f.Key + "_file"); !validName(v) {
					v = ""
				}
				name, err := s.savePluginUpload(r, def.Key, f.Key+"_upload")
				if err != nil {
					setFlash(w, "danger", s.T(r, "flash.plugin_failed", def.Name, s.errText(r, err)))
					filesDone(w, r, back)
					return
				}
				if name != "" {
					v = name
				}
			}
		}
		if f.Setting != "" {
			if v != "" {
				globals[f.Setting] = v
			}
			continue
		}
		if f.Type == "password" && v == "" {
			v = old.Settings[f.Key]
		}
		if v != "" {
			p.Settings[f.Key] = v
		}
	}

	if p.Enabled && def.UsesFiles() {
		if st, err := s.store.GetSettings(); err == nil {
			ensureFolder(st, models.PluginAssetsDir+"/"+def.Key)
		}
	}

	downloaded := ""
	var downloadErr error
	if def.Key == "geoip" && r.PostFormValue("geoip_download") == "on" {
		st, err := s.store.GetSettings()
		if err == nil {
			downloaded, err = downloadGeoIP(r.Context(), st, p)
		}
		if downloadErr = err; err == nil {
			p.Settings["db_path"], p.Settings["db_path_source"] = downloaded, caddy.SourceFolder
		}
	}

	save := func(p models.Plugin) (error, error) {
		state := map[bool]string{true: "enabled", false: "disabled"}[p.Enabled]
		return s.applier.Mutate(currentUserID(r), s.T(r, "note.plugin_"+state, def.Name), func(tx *models.Store) error {
			for k, v := range globals {
				if err := tx.SetSetting(k, v); err != nil {
					return err
				}
			}
			return tx.SavePlugin(p)
		})
	}
	state := map[bool]string{true: "enabled", false: "disabled"}[p.Enabled]
	warning, err := save(p)
	if err != nil && downloadErr != nil && p.Enabled != old.Enabled {
		// Keep the credentials the user just typed even though the plugin cannot be enabled without a database.
		p.Enabled = old.Enabled
		warning, _ = save(p)
	}
	switch {
	case downloadErr != nil:
		setFlash(w, "danger", s.T(r, "flash.plugin_failed", def.Name, s.errText(r, downloadErr)))
	case err != nil:
		setFlash(w, "danger", s.T(r, "flash.plugin_failed", def.Name, s.errText(r, err)))
	case downloaded != "":
		// The file name may be the same as before, so Caddy must reload to read the new data.
		if warning == nil && p.Enabled {
			warning = s.applier.Reload(currentUserID(r), s.T(r, "note.geoip_updated"))
		}
		s.flashResult(w, r, s.T(r, "flash.geoip_downloaded", downloaded), warning)
	default:
		s.flashResult(w, r, s.T(r, "flash.plugin_"+state, def.Name), warning)
	}
	filesDone(w, r, back)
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
