package caddy

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"cpm/internal/i18n"
	"cpm/internal/models"
)

// RejectedError means Caddy refused the generated config; the change was not saved.
// Message is Caddy's own (untranslated) error.
type RejectedError struct {
	Message string
	Hints   []*i18n.Error
}

func (e *RejectedError) Error() string { return e.Localize(i18n.Default) }

func (e *RejectedError) Localize(lang string) string {
	msg := i18n.T(lang, "caddy.rejected", e.Message)
	if len(e.Hints) == 0 {
		return msg
	}
	hints := make([]string, len(e.Hints))
	for i, h := range e.Hints {
		hints[i] = h.Localize(lang)
	}
	return msg + " - " + strings.Join(hints, "; ")
}

// Applier keeps Caddy in sync with the database.
type Applier struct {
	store   *models.Store
	mu      sync.Mutex
	dataDir string
	version string
}

func NewApplier(store *models.Store) *Applier {
	return &Applier{store: store, dataDir: DefaultDataDir()}
}

// SetDataDir sets the Caddy data dir (with the certificate storage) as CPM sees it.
func (a *Applier) SetDataDir(dir string) {
	if dir != "" {
		a.dataDir = dir
	}
}

// DataDir is the Caddy data dir as CPM sees it.
func (a *Applier) DataDir() string { return a.dataDir }

// SetVersion sets the version of the Caddy binary; call it before serving requests.
func (a *Applier) SetVersion(v string) { a.version = v }

// Version is the Caddy version, or an empty string when it is unknown.
func (a *Applier) Version() string { return a.version }

// Preview renders the Caddyfile for the current database state.
func (a *Applier) Preview() (string, error) {
	in, err := LoadInput(a.store)
	if err != nil {
		return "", err
	}
	return Generate(in)
}

// config is a rendered configuration: the flat Caddyfile (validated and kept
// in the history) and, in file mode, the files to write.
type config struct {
	settings models.Settings
	flat     string
	files    []File
	certs    []models.Certificate
	// force makes Caddy reload even when the config did not change.
	force bool
}

func build(in Input) (config, error) {
	c := config{settings: in.Settings, certs: in.Certificates}
	var err error
	if c.flat, err = Generate(in); err != nil {
		return c, err
	}
	if in.Settings.FileMode() {
		c.files, err = GenerateFiles(in, in.Settings.CaddyDir())
	}
	return c, err
}

// checkSitePrefix names the validation-only sites that import a set. Caddy
// only parses a snippet where it is imported, so without them a broken set
// would only surface once a host uses it.
const checkSitePrefix = "http://cpm-check-"

// withSetChecks appends one validation site per set name to the Caddyfile.
func withSetChecks(caddyfile string, sets []string) string {
	var b strings.Builder
	b.WriteString(caddyfile)
	for i, name := range sets {
		writeBlock(&b, fmt.Sprintf("%s%d.invalid", checkSitePrefix, i), []string{"import " + name})
	}
	return b.String()
}

// Mutate runs fn in a transaction, validates the resulting Caddyfile with
// Caddy and only commits when Caddy accepts it (or is unreachable, in which
// case the change is saved and a warning is returned). Each set in checkSets
// is also validated inside a site block.
func (a *Applier) Mutate(userID int64, note string, fn func(tx *models.Store) error, checkSets ...string) (warning, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	var cfg config
	var client *Client
	var unreachable error
	err = a.store.InTx(func(tx *models.Store) error {
		if err := fn(tx); err != nil {
			return err
		}
		in, err := LoadInput(tx)
		if err != nil {
			return err
		}
		if cfg, err = build(in); err != nil {
			return err
		}
		client = NewClient(in.Settings.CaddyAdminURL)
		text := withSetChecks(cfg.flat, checkSets)
		if _, err := client.Adapt(text); err != nil {
			var apiErr *APIError
			if errors.As(err, &apiErr) {
				return explainSets(explain(apiErr, in.Plugins, text), text, checkSets)
			}
			unreachable = err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if unreachable != nil {
		_ = a.store.RecordApply(time.Now().Unix(), unreachable.Error())
		return i18n.Errorf("caddy.saved_not_applied", unreachable), nil
	}
	if err := a.load(client, cfg, userID, note, true); err != nil {
		return i18n.Errorf("caddy.saved_load_failed", err), nil
	}
	return nil, nil
}

// Apply pushes the current database state to Caddy.
func (a *Applier) Apply(userID int64, note string) error {
	return a.apply(userID, note, false, false)
}

// Reload pushes the current database state to Caddy and makes Caddy reload
// even when the config is unchanged, so files the plugins read (such as the
// GeoIP database) are read again.
func (a *Applier) Reload(userID int64, note string) error {
	return a.apply(userID, note, true, true)
}

// Reissue makes Caddy obtain new certificates for names. Caddy keeps its
// certificates in a cache that survives config reloads, so deleting the files
// alone does nothing until a restart. The sites of these names are therefore
// first loaded as plain HTTP, which drops their certificates from the cache;
// then remove deletes them from the storage and the normal config is loaded
// again, so Caddy finds no certificate and requests a new one.
func (a *Applier) Reissue(userID int64, note string, names []string, remove func() error) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	in, err := LoadInput(a.store)
	if err != nil {
		return err
	}
	cfg, err := build(in)
	if err != nil {
		return err
	}
	in.ReissueNames = map[string]bool{}
	for _, n := range names {
		in.ReissueNames[strings.ToLower(n)] = true
	}
	tmp, err := Generate(in)
	if err != nil {
		return err
	}
	client := NewClient(in.Settings.CaddyAdminURL)
	if err := client.Load(tmp); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			return explain(apiErr, in.Plugins, tmp)
		}
		return err
	}
	removeErr := remove()
	if err := a.load(client, cfg, userID, note, true); err != nil {
		return err
	}
	return removeErr
}

// apply pushes the current database state to Caddy; with skipUnchanged no
// history entry is added when the config equals the latest one.
func (a *Applier) apply(userID int64, note string, skipUnchanged, force bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	in, err := LoadInput(a.store)
	if err != nil {
		return err
	}
	cfg, err := build(in)
	if err != nil {
		_ = a.store.RecordApply(time.Now().Unix(), err.Error())
		return err
	}
	cfg.force = force
	client := NewClient(in.Settings.CaddyAdminURL)
	if _, err := client.Adapt(cfg.flat); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			err = explain(apiErr, in.Plugins, cfg.flat)
		}
		_ = a.store.RecordApply(time.Now().Unix(), err.Error())
		return err
	}
	return a.load(client, cfg, userID, note, skipUnchanged)
}

// Rollback loads a Caddyfile from the history into Caddy. The database is not
// changed, so the next change regenerates the config from the database.
func (a *Applier) Rollback(userID, historyID int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	entry, err := a.store.GetHistory(historyID)
	if err != nil {
		return err
	}
	settings, err := a.store.GetSettings()
	if err != nil {
		return err
	}
	certs, err := a.store.ListCertificates()
	if err != nil {
		return err
	}
	cfg := config{settings: settings, flat: entry.Caddyfile, certs: certs}
	if settings.FileMode() {
		cfg.files = entry.Files
		if len(cfg.files) == 0 {
			cfg.files = []File{{Path: MainFile, Content: ManagedMarker + "\n" + entry.Caddyfile}}
		}
	}
	return a.load(NewClient(settings.CaddyAdminURL), cfg, userID,
		i18n.T(i18n.Default, "note.rollback", historyID), false)
}

// load writes the files (file mode) and loads the config into Caddy. In file
// mode Caddy gets the main Caddyfile and reads the imports from disk itself.
// When loading fails the previous files are put back.
func (a *Applier) load(client *Client, cfg config, userID int64, note string, skipUnchanged bool) error {
	fail := func(err error) error {
		_ = a.store.RecordApply(time.Now().Unix(), err.Error())
		return err
	}
	text := cfg.flat
	load := client.Load
	if cfg.force {
		load = client.Reload
	}
	if usesTemplates(cfg.settings, cfg.flat) {
		if err := WriteTemplateAssets(cfg.settings.FileRoot()); err != nil {
			return fail(err)
		}
	}
	if cfg.files != nil {
		// Caddy only finds some errors while it starts the config, such as a
		// refused plugin token. The files must then not stay behind: Caddy
		// reads them at its next start and would not come up anymore.
		before, err := takeSnapshot(cfg.settings.ConfigDir)
		if err != nil {
			return fail(err)
		}
		recordFail := fail
		fail = func(err error) error {
			if rerr := before.restore(); rerr != nil {
				log.Printf("caddy: restoring the previous files in %s: %v", cfg.settings.ConfigDir, rerr)
			}
			return recordFail(err)
		}
		certsChanged, err := WriteCertFiles(cfg.settings.ConfigDir, cfg.certs)
		if err != nil {
			return fail(err)
		}
		if certsChanged {
			load = client.Reload
		}
		if err := WriteFiles(cfg.settings.ConfigDir, cfg.files); err != nil {
			return fail(err)
		}
		text = mainFile(cfg.files)
	}
	if err := load(text); err != nil {
		var apiErr *APIError
		if cfg.files != nil && errors.As(err, &apiErr) {
			err = i18n.Errorf("caddy.load_files_failed", apiErr, cfg.settings.ConfigDir, cfg.settings.CaddyDir())
		}
		return fail(err)
	}
	unchanged := false
	if skipUnchanged {
		var err error
		if unchanged, err = a.store.HistoryUnchanged(cfg.flat, cfg.files); err != nil {
			return err
		}
	}
	if !unchanged {
		if err := a.store.AddHistory(cfg.flat, cfg.files, note, userID); err != nil {
			return err
		}
	}
	return a.store.RecordApply(time.Now().Unix(), "")
}

func mainFile(files []File) string {
	for _, f := range files {
		if f.Path == MainFile {
			return f.Content
		}
	}
	return ""
}

// Probe checks a config dir before file mode is switched on; see ProbeFiles.
func (a *Applier) Probe(adminURL, dir, caddyDir string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ProbeFiles(dir, caddyDir, NewClient(adminURL))
}

// Files renders the files of the current database state for the preview; it
// returns nil when file mode is off.
func (a *Applier) Files() ([]File, error) {
	in, err := LoadInput(a.store)
	if err != nil || !in.Settings.FileMode() {
		return nil, err
	}
	return GenerateFiles(in, in.Settings.CaddyDir())
}

// StartupApply re-pushes the config when CPM managed Caddy before, so a
// Caddy restart without --resume does not lose the configuration. A fresh
// install never overwrites an existing Caddy config.
func (a *Applier) StartupApply() {
	n, err := a.store.CountHistory()
	if err != nil || n == 0 {
		return
	}
	if removed, err := a.store.DeleteUnchangedHistory(deliberateNote); err != nil {
		log.Printf("caddy: history cleanup failed: %v", err)
	} else if removed > 0 {
		log.Printf("caddy: %d unchanged versions removed from history", removed)
	}
	for attempt := 1; attempt <= 5; attempt++ {
		err := a.apply(0, i18n.T(i18n.Default, "note.startup_apply"), true, false)
		if err == nil {
			log.Printf("caddy: config applied at startup")
			return
		}
		var rejected *RejectedError
		if errors.As(err, &rejected) {
			log.Printf("caddy: config rejected at startup: %v", err)
			return
		}
		log.Printf("caddy: attempt %d failed: %v", attempt, err)
		time.Sleep(time.Duration(attempt) * 5 * time.Second)
	}
}

// deliberateNote reports whether a history note is a manual re-apply or a
// rollback, which stay in the history even when the config did not change.
// Notes are stored in the language of the user, so all languages are checked.
func deliberateNote(note string) bool {
	for _, l := range i18n.Languages {
		if note == i18n.T(l.Code, "note.reapplied") {
			return true
		}
		prefix, _, _ := strings.Cut(i18n.T(l.Code, "note.rollback"), "{0}")
		if prefix != "" && strings.HasPrefix(note, prefix) {
			return true
		}
	}
	return false
}

// WaitReachable polls the Caddy Admin API until it answers or timeout passes.
func (a *Applier) WaitReachable(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for !a.Status().Reachable && time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
	}
}

type Status struct {
	Reachable bool
	Err       error `json:"-"`
	URL       string
}

func (a *Applier) Status() Status {
	settings, err := a.store.GetSettings()
	if err != nil {
		return Status{Err: err}
	}
	return Test(settings.CaddyAdminURL)
}

// Test checks whether a Caddy Admin API is reachable at url.
func Test(url string) Status {
	c := NewClient(url)
	c.HTTP.Timeout = 3 * time.Second
	st := Status{URL: c.BaseURL}
	if _, err := c.Config(); err != nil {
		st.Err = err
		return st
	}
	st.Reachable = true
	return st
}

var missingModuleRe = regexp.MustCompile(`(?i)unrecognized (directive|global option|subdirective)|not a registered directive|module not registered|unknown module|unknown directive`)

var caddyfileLineRe = regexp.MustCompile(`Caddyfile:(\d+)`)

// lineContext describes the line of the generated Caddyfile that Caddy's
// message points at, plus the top-level block it is in; nil without a line.
func lineContext(msg, caddyfile string) *i18n.Error {
	n, line, block, blockLine := errorLocation(msg, caddyfile)
	if n == 0 {
		return nil
	}
	if block != "" && blockLine != n {
		return i18n.Errorf("caddy.hint_line_block", n, strconv.Quote(line), strconv.Quote(block), blockLine)
	}
	return i18n.Errorf("caddy.hint_line", n, strconv.Quote(line))
}

func isLineHint(h *i18n.Error) bool {
	return h.Key == "caddy.hint_line" || h.Key == "caddy.hint_line_block"
}

// errorLocation finds the line Caddy's message points at and the top-level
// block header above it; n is 0 when the message has no usable line number.
func errorLocation(msg, caddyfile string) (n int, line, block string, blockLine int) {
	m := caddyfileLineRe.FindStringSubmatch(msg)
	if m == nil {
		return 0, "", "", 0
	}
	n, err := strconv.Atoi(m[1])
	lines := strings.Split(caddyfile, "\n")
	if err != nil || n < 1 || n > len(lines) {
		return 0, "", "", 0
	}
	for i := n - 1; i >= 0; i-- {
		if l := lines[i]; l != "" && l[0] != '\t' && l[0] != ' ' && strings.HasSuffix(strings.TrimSpace(l), "{") {
			block, blockLine = strings.TrimSuffix(strings.TrimSpace(l), " {"), i+1
			break
		}
	}
	return n, strings.TrimSpace(lines[n-1]), block, blockLine
}

// explainSets rewrites a rejection caused by one of the checked sets so the
// message names that set instead of a line of the generated config.
func explainSets(err error, caddyfile string, sets []string) error {
	var e *RejectedError
	if len(sets) == 0 || !errors.As(err, &e) {
		return err
	}
	_, _, block, _ := errorLocation(e.Message, caddyfile)
	name := ""
	if rest, ok := strings.CutPrefix(block, checkSitePrefix); ok {
		if i, err := strconv.Atoi(strings.TrimSuffix(rest, ".invalid")); err == nil && i < len(sets) {
			name = sets[i]
		}
	} else if strings.HasPrefix(block, "(") && strings.HasSuffix(block, ")") {
		for _, s := range sets {
			if block == "("+s+")" {
				name = s
			}
		}
	}
	if name == "" {
		return err
	}
	hints := []*i18n.Error{i18n.Errorf("caddy.hint_set_in_site", name)}
	for _, h := range e.Hints {
		if !isLineHint(h) {
			hints = append(hints, h)
		}
	}
	e.Hints = hints
	return e
}

func explain(apiErr *APIError, plugins map[string]models.Plugin, caddyfile string) error {
	e := &RejectedError{Message: apiErr.Message}
	if h := lineContext(apiErr.Message, caddyfile); h != nil {
		e.Hints = append(e.Hints, h)
	}
	if missingModuleRe.MatchString(apiErr.Message) {
		var mods []string
		for _, def := range Plugins {
			if p, ok := plugins[def.Key]; ok && p.Enabled {
				for _, m := range def.Modules() {
					mods = append(mods, "--with "+m)
				}
			}
		}
		if len(mods) > 0 {
			e.Hints = append(e.Hints, i18n.Errorf("caddy.hint_missing_plugin_build", "xcaddy build "+strings.Join(mods, " ")))
		} else {
			e.Hints = append(e.Hints, i18n.Errorf("caddy.hint_missing_plugin"))
		}
	}
	return e
}
