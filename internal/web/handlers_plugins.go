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
	Source      string
	FolderPath  string
	File        string
	Files       []fileEntry
	FileMissing bool
	// DeletedFile is the picked file of an enabled plugin that is gone from
	// the plugin folder.
	DeletedFile string
}

type pluginCard struct {
	Def           caddy.PluginDef
	Enabled       bool
	ApplyAll      bool
	Command       string
	NativeCommand string
	DevURL        string
	Fields        []pluginField
	// DNSTaken is the name of another DNS plugin that applies to all hosts, so
	// this one can only be used per host.
	DNSTaken string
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
	// Flash is shown inside the open plugin: the page scrolls there after
	// saving, so a message at the top would go unnoticed.
	Flash *Flash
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
	var dnsForAll string
	for _, def := range caddy.Plugins {
		if p := plugins[def.Key]; def.IsDNS() && p.Enabled && p.ApplyAll {
			dnsForAll = def.Name
		}
	}
	for _, def := range caddy.Plugins {
		p, saved := plugins[def.Key]
		var dnsTaken string
		if def.IsDNS() && def.Name != dnsForAll {
			dnsTaken = dnsForAll
		}
		if def.IsDNS() && !p.Enabled {
			// Suggest all hosts, unless another DNS plugin already has that.
			p.ApplyAll = (p.ApplyAll || !saved) && dnsTaken == ""
		}
		if p.Enabled && def.PerHost {
			d.PerHost = append(d.PerHost, pluginCard{Def: def, Enabled: true, ApplyAll: p.ApplyAll, DNSTaken: dnsTaken})
		} else if p.Enabled {
			d.Global = append(d.Global, def)
		}
		var files []fileEntry
		if def.UsesFiles() {
			files = pluginFileList(st, def.Key)
			// Files of a disabled plugin stay visible, so a key never seems lost.
			if p.Enabled || len(files) > 0 {
				d.Files = append(d.Files, pluginFilesCard{Def: def, Enabled: p.Enabled, Dir: st.PluginDir(def.Key), Files: files})
			}
		}
		card := pluginCard{Def: def, Enabled: p.Enabled, ApplyAll: p.ApplyAll, DNSTaken: dnsTaken, Command: def.XcaddyCommand(), DevURL: def.DeveloperURL()}
		card.NativeCommand = caddy.NativeBuildScript(card.Command)
		for _, f := range def.Fields {
			pf := pluginField{PluginField: f, HasSet: p.Settings[f.Key] != "", On: caddy.FieldOn(p, f.Key),
				HasHelp: i18n.Has("plugin." + def.Key + ".field." + f.Key + ".help")}
			if f.Type == "checkbox" {
				pf.On = caddy.CheckboxOn(p, f)
			}
			if f.Setting != "" {
				pf.HasSet = globals[f.Setting] != ""
			}
			if f.Type != "password" {
				pf.Value = p.Settings[f.Key]
				if f.Type == "textarea" {
					pf.Value = caddy.ListLines(pf.Value)
				}
			}
			if f.Path != "" {
				pf.Source = caddy.PathSource(p, f.Key)
				pf.Files = files
				if f.Path == caddy.PathFile && pf.Source == caddy.SourceFolder {
					pf.File, pf.Value = pf.Value, ""
					pf.FileMissing = pf.File != "" && !slices.ContainsFunc(files, func(e fileEntry) bool { return e.Name == pf.File })
					// A deleted file is not offered again. Without access to the
					// folder CPM cannot tell, so then the choice is kept.
					if pf.FileMissing && !d.Unreachable {
						if p.Enabled {
							pf.DeletedFile = pf.File
						}
						pf.File, pf.FileMissing = "", false
					}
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
	pd := s.pageData(w, r, s.T(r, "nav.plugins"), "option-plugins", nil)
	if _, ok := caddy.PluginByKey(d.Open); ok && d.Manage {
		d.Flash, pd.Flash = pd.Flash, nil
	}
	pd.D = d
	s.r.execute(w, http.StatusOK, s.lang(r), "plugins", "layout", pd)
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
	if def.IsDNS() {
		p.ApplyAll = r.PostFormValue("apply_all") == "on"
	}
	globals := map[string]string{}
	for _, f := range def.Fields {
		if f.Toggle {
			p.Settings[f.Key+"_enabled"] = map[bool]string{true: "on", false: "off"}[r.PostFormValue(f.Key+"_enabled") == "on"]
			continue
		}
		if f.Type == "checkbox" {
			p.Settings[f.Key] = map[bool]string{true: "on", false: "off"}[r.PostFormValue(f.Key) == "on"]
			continue
		}
		v := strings.TrimSpace(r.PostFormValue(f.Key))
		if f.Type == "textarea" {
			v = caddy.JoinList(v)
		}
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
	kept := false
	if err != nil && p.Enabled && !old.Enabled {
		// Keep what the user just typed and uploaded even though the plugin
		// cannot be enabled, so only the cause has to be fixed.
		p.Enabled = false
		_, keepErr := save(p)
		kept = keepErr == nil
	}
	switch {
	case downloadErr != nil:
		setFlash(w, "danger", s.T(r, "flash.plugin_failed", def.Name, s.errText(r, downloadErr)))
	case kept:
		writeFlash(w, Flash{Type: "danger", Message: s.T(r, "flash.plugin_not_enabled", def.Name, s.errText(r, err)), Retry: true})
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
