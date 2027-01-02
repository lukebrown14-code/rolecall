package screens

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// RecoveryKind classifies why the Desktop app opened on the recovery view instead of a Workspace.
type RecoveryKind string

const (
	// RecoveryDefaultConflict reports that ~/.rolecall/workspace exists, is non-empty, and is not a Workspace.
	RecoveryDefaultConflict RecoveryKind = "default-conflict"
	// RecoveryMissingWorkspace reports that the configured (or --dir) Workspace is missing or invalid.
	RecoveryMissingWorkspace RecoveryKind = "missing-workspace"
	// RecoveryBrokenConfig reports that config.toml exists but failed to parse or could not be read.
	RecoveryBrokenConfig RecoveryKind = "broken-config"
)

// Recovery describes why no Workspace could be opened on launch, and carries the context
// needed to recover live without restarting the process.
type Recovery struct {
	// Kind classifies the launch failure.
	Kind RecoveryKind
	// Home is the Owner's home directory, used for config.Path(Home), folder picker defaults,
	// and tracker.CreateWorkspace.
	Home string
	// Path is the problematic path: ~/.rolecall/workspace (default conflict), the missing or invalid
	// Workspace path, or config.toml's path.
	Path string
	// Detail is the Owner-visible reason (never quoting private config values).
	Detail string
	// Line and Column are the 1-based parse error position for RecoveryBrokenConfig (0 if unknown).
	Line   int
	Column int
	// ConfigBroken is true when config.toml failed to parse or cannot be read. While true,
	// recovery actions never write or overwrite config.toml.
	ConfigBroken bool
	// Retry re-checks launch conditions (for example after fixing a broken config.toml).
	// When it returns a non-nil Store, the Server binds it live.
	Retry func() (*store.Store, *Recovery, error)
}

const (
	cfgKeyWorkspace     = "workspace"
	hxRedirectHeader    = "HX-Redirect"
	recoveryChoosePath  = "/recovery/choose"
	recoveryCreatePath  = "/recovery/create"
	recoveryRetryPath   = "/recovery/retry"
	recoveryEditPath    = "/files/edit"
	recoveryPageTpl     = "recovery.html"
	recoveryErrorTpl    = "recovery-error"
	errOpenFolderPicker = "Could not open folder picker: "
	errUpdateConfig     = "Could not update "
	errOpenWorkspace    = "Could not open that Workspace: "
)

type recoveryView struct {
	Title     string
	Heading   string
	Summary   string
	Detail    string
	Path      string
	Where     string
	NextStep  string
	RootClass string
	PostToken string
	HasRetry  bool
	Edit      *editorButton
}

type recoveryController struct {
	server   *Server
	helper   *app
	tpl      *template.Template
	mu       sync.RWMutex
	recovery Recovery
}

func (s *Server) recoveryHandler(rec Recovery) http.Handler {
	helper := &app{
		base:      s.gate.base,
		postToken: s.gate.postToken,
		machine:   s.cfg.machine,
		external:  s.cfg.external,
		host:      s.cfg.host,
		server:    s,
	}
	tpl := template.Must(template.New(recoveryPageTpl).Funcs(template.FuncMap{
		"path":    helper.path,
		"hasHost": helper.hasHost,
	}).ParseFS(templateFiles, "templates/recovery.html", "templates/shared/htmx-config.html", "templates/shared/icons.html", "templates/shared/feedback.html"))

	rc := &recoveryController{
		server:   s,
		helper:   helper,
		tpl:      tpl,
		recovery: rec,
	}

	mux := http.NewServeMux()
	r := router{app: helper, mux: mux}
	r.get("/static/", http.StripPrefix(helper.path(""), http.FileServerFS(staticFiles)).ServeHTTP)
	r.get("/{$}", rc.page)
	r.get("/", http.RedirectHandler(helper.path("/"), http.StatusSeeOther).ServeHTTP)
	r.post(recoveryChoosePath, rc.choose)
	r.post(recoveryCreatePath, rc.create)
	r.post(recoveryRetryPath, rc.retry)
	r.post(recoveryEditPath, rc.editConfig)
	return mux
}

func (rc *recoveryController) current() Recovery {
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	return rc.recovery
}

func (rc *recoveryController) set(next Recovery) {
	rc.mu.Lock()
	rc.recovery = next
	rc.mu.Unlock()
}

func (rc *recoveryController) page(w http.ResponseWriter, _ *http.Request) {
	rec := rc.current()
	view := rc.buildView(rec)
	draw(w, rc.tpl, recoveryPageTpl, view)
}

func (rc *recoveryController) buildView(rec Recovery) recoveryView {
	v := recoveryView{
		Title:     "Open a Workspace",
		Path:      rec.Path,
		RootClass: rc.helper.rootClass(),
		PostToken: rc.helper.postToken,
		HasRetry:  rec.Retry != nil,
	}
	switch rec.Kind {
	case RecoveryDefaultConflict:
		v.Heading = "Couldn’t create your starter Workspace"
		v.Summary = "Rolecall tried to set up a starter Workspace in this folder, but it already holds other files. Nothing inside it was changed."
		v.NextStep = "Choose an existing Rolecall Workspace, or create a new Workspace in an empty folder."
	case RecoveryBrokenConfig:
		v.Heading = "Couldn’t read " + configFileName
		v.Detail = rec.Detail
		v.Where = formatLocation(rec.Line, rec.Column)
		v.Summary = fixConfig
		v.NextStep = "You can also open an existing Workspace for this session with Choose folder…."
		if rec.Path != "" {
			v.Edit = rc.helper.settingsFileButton(editKindConfig, configFileName, rec.Line)
		}
	default:
		v.Heading = "Couldn’t open Workspace"
		if rec.Detail != "" {
			v.Summary = rec.Detail
		} else {
			v.Summary = "The configured Workspace could not be opened."
		}
		v.NextStep = "Choose an existing Rolecall Workspace, or create a new Workspace."
	}
	return v
}

func formatLocation(line, column int) string {
	switch {
	case line <= 0:
		return ""
	case column <= 0:
		return fmt.Sprintf("line %d", line)
	default:
		return fmt.Sprintf("line %d, column %d", line, column)
	}
}

func (rc *recoveryController) showError(w http.ResponseWriter, message string) {
	draw(w, rc.tpl, recoveryErrorTpl, message)
}

func (rc *recoveryController) finishRecovery(w http.ResponseWriter, r *http.Request, ws *store.Store) {
	if err := rc.server.SwitchWorkspace(ws); err != nil {
		_ = ws.Close()
		rc.showError(w, errOpenWorkspace+err.Error())
		return
	}
	if err := rc.server.reloadWorkspace(w, r); err != nil {
		rc.showError(w, reloadFailed)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (rc *recoveryController) initialDir(rec Recovery) string {
	if rec.Path != "" && rec.Kind != RecoveryBrokenConfig {
		parent := filepath.Dir(rec.Path)
		if info, err := os.Stat(parent); err == nil && info.IsDir() {
			return parent
		}
	}
	return rec.Home
}

func (rc *recoveryController) configPath(rec Recovery) string {
	if rc.helper.machine != nil && rc.helper.machine.Path != "" {
		return rc.helper.machine.Path
	}
	if rec.Home != "" {
		return configfile.Path(rec.Home)
	}
	return ""
}

func (rc *recoveryController) configBroken(rec Recovery) bool {
	if rc.helper.machine != nil && rc.helper.machine.Read != nil {
		_, err := rc.helper.machine.Read()
		return err != nil && !errors.Is(err, configfile.ErrNoWorkspace)
	}
	if rec.Home != "" {
		_, err := configfile.Load(rec.Home, "")
		return err != nil && !errors.Is(err, configfile.ErrNoWorkspace)
	}
	return rec.ConfigBroken
}

// choose handles POST /recovery/choose: opens the native folder picker, validates the
// chosen folder is a Workspace, updates config.toml unless config.toml is broken, and
// rebinds the Server live without restarting.
func (rc *recoveryController) choose(w http.ResponseWriter, r *http.Request) {
	if rc.helper.host == nil {
		rc.showError(w, "Folder selection requires the native Desktop window.")
		return
	}
	rec := rc.current()
	picked, ok, err := rc.server.pickWorkspace(w, r, "Choose Rolecall Workspace", rc.initialDir(rec))
	if err != nil {
		rc.showError(w, errOpenFolderPicker+err.Error())
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ws, err := OpenWorkspaceFolder(picked)
	if err != nil {
		rc.showError(w, err.Error())
		return
	}
	if !rc.configBroken(rec) {
		if cfgPath := rc.configPath(rec); cfgPath != "" {
			exposed, err := configfile.Patch(cfgPath, cfgKeyWorkspace, ws.Root())
			if err != nil {
				_ = ws.Close()
				rc.showError(w, errUpdateConfig+configFileName+": "+err.Error())
				return
			}
			ws.NoteSettingsPrivacy(exposed)
		}
	}
	rc.finishRecovery(w, r, ws)
}

// create handles POST /recovery/create: opens the native folder picker and creates a
// starter Workspace via the shared tracker.CreateWorkspace function.
func (rc *recoveryController) create(w http.ResponseWriter, r *http.Request) {
	if rc.helper.host == nil {
		rc.showError(w, "Creating a Workspace from this window requires the native Desktop host.")
		return
	}
	rec := rc.current()
	if strings.TrimSpace(rec.Home) == "" {
		rc.showError(w, "Could not determine your home directory to save "+configFileName+".")
		return
	}
	picked, ok, err := rc.server.pickWorkspace(w, r, "Create new Rolecall Workspace", rc.initialDir(rec))
	if err != nil {
		rc.showError(w, errOpenFolderPicker+err.Error())
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	absPicked, err := filepath.Abs(picked)
	if err != nil {
		rc.showError(w, err.Error())
		return
	}
	if tracker.IsWorkspace(absPicked) {
		rc.showError(w, absPicked+" is already a Rolecall Workspace. Use Choose folder… to open it.")
		return
	}
	res, err := tracker.CreateWorkspace(rec.Home, absPicked, tracker.CreateWorkspaceOptions{Switch: true})
	if err != nil {
		var fe *configfile.FileError
		if errors.As(err, &fe) {
			rc.showError(w, errUpdateConfig+configFileName+" while "+fe.Path+" has a syntax error. Fix it in your editor and try again, or use Choose folder… to open an existing Workspace.")
			return
		}
		rc.showError(w, err.Error())
		return
	}
	ws, err := store.OpenWorkspace(res.Root)
	if err != nil {
		rc.showError(w, "Workspace was created but could not be opened: "+err.Error())
		return
	}
	ws.NoteSettingsPrivacy(res.Exposed)
	rc.finishRecovery(w, r, ws)
}

// retry handles POST /recovery/retry: re-runs startup checks so fixing config.toml or
// restoring a Workspace takes effect without restarting.
func (rc *recoveryController) retry(w http.ResponseWriter, r *http.Request) {
	rec := rc.current()
	if rec.Retry == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ws, nextRec, err := rec.Retry()
	if err != nil {
		rc.showError(w, err.Error())
		return
	}
	if ws != nil {
		rc.finishRecovery(w, r, ws)
		return
	}
	if nextRec != nil {
		if nextRec.Retry == nil {
			nextRec.Retry = rec.Retry
		}
		rc.set(*nextRec)
	}
	w.Header().Set(hxRedirectHeader, rc.helper.path("/"))
	w.WriteHeader(http.StatusNoContent)
}

// editConfig handles POST /files/edit?kind=config&line=N from the broken-config recovery
// view without ever modifying or overwriting config.toml.
func (rc *recoveryController) editConfig(w http.ResponseWriter, r *http.Request) {
	say := func(message string) { draw(w, rc.tpl, "feedback", feedback{Message: message}) }
	if r.URL.Query().Get(fieldKind) != editKindConfig {
		say(gone)
		return
	}
	rec := rc.current()
	file := rec.Path
	if rec.Kind != RecoveryBrokenConfig || file == "" {
		file = rc.configPath(rec)
	}
	if file == "" {
		say(gone)
		return
	}
	cfg, _ := rc.helper.machineConfig()
	line, _ := strconv.Atoi(r.URL.Query().Get(fieldLine))
	rc.helper.startEditor(w, r, say, cfg.Editor, file, func(editor string) (tracker.Command, error) {
		return tracker.EditFile(editor, file, line), nil
	})
}

// OpenWorkspaceFolder validates a folder and opens it for the Desktop app, migrating if needed.
func OpenWorkspaceFolder(rawPath string) (*store.Store, error) {
	return openWorkspaceFolder(rawPath, nil, nil, false)
}

// OpenWorkspaceFolderReporting is OpenWorkspaceFolder telling report how a one-time import
// of a legacy Workspace is going, and calling writing before the first change to the
// Workspace. Either may be nil: see store.OpenWorkspaceReporting.
func OpenWorkspaceFolderReporting(rawPath string, report func(store.ImportProgress), writing func()) (*store.Store, error) {
	return openWorkspaceFolder(rawPath, report, writing, true)
}

func openWorkspaceFolder(rawPath string, report func(store.ImportProgress), writing func(), fromConfig bool) (*store.Store, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return nil, errors.New("No folder was chosen.")
	}
	if !filepath.IsAbs(rawPath) {
		rawPath = trimmed
	}
	abs, err := filepath.Abs(rawPath)
	if err != nil {
		return nil, err
	}
	// Before anything looks for a Workspace there.
	if err := store.RefuseWSL(abs); err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if fromConfig && errors.Is(err, os.ErrNotExist) && trimmed != rawPath {
		abs = filepath.Clean(trimmed)
		info, err = os.Stat(abs)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s does not exist.", abs)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder.", abs)
	}
	if !tracker.IsWorkspace(abs) {
		return nil, fmt.Errorf("%s is not a Rolecall Workspace (no rolecall.sqlite or workspace.json found). Choose an existing Workspace folder or create a new Workspace.", abs)
	}
	return store.OpenWorkspaceReporting(abs, report, writing)
}
