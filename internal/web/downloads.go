package web

import (
	"crypto/rand"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Native downloads into the Owner's Downloads folder (issue #380): safe naming shared with
// browser attachment downloads, atomic copy into the configured Downloads folder, clash and
// folder-error dialogs reusable by batch download (#381), a bounded server-side Reveal token
// registry, and the Settings › This machine › Downloads folder picker.

const (
	downloadPath              = "/files/download"
	revealPath                = "/files/reveal"
	settingsDownloadsPickPath = "/settings/downloads/pick"

	paramClashAction = "action"
	paramRevealToken = "token"
	paramPickFrom    = "from"

	clashActionSkip    = "skip"
	clashActionReplace = "replace"
	pickFromDialog     = "dialog"

	downloadTempPattern = ".rolecall-download-*"
	revealMaxEntries    = 64

	hostOnlyError        = "Not available in browser mode."
	labelChooseFolder    = "Choose folder…"
	labelReveal          = "Reveal"
	pickDownloadsTitle   = "Choose Downloads folder"
	downloadErrorHeading = "Can’t save to Downloads"
	downloadClashHeading = "File already exists"

	tmplDownloadClash    = "download-clash"
	tmplDownloadDirError = "download-dir-error"
)

// downloadPolicy controls how copyToDownloads responds when the destination already exists.
type downloadPolicy int

const (
	// downloadAsk stops with copyClash if a file of the same name already exists.
	downloadAsk downloadPolicy = iota
	// downloadReplace atomically replaces any existing file of the same name.
	downloadReplace
	// downloadSkip leaves any existing file untouched and reports copySkipped.
	downloadSkip
)

// copyOutcome is the result of one copyToDownloads call.
type copyOutcome int

const (
	copySaved copyOutcome = iota
	copyReplaced
	copySkipped
	copyClash
)

// downloadDirError reports that the configured Downloads folder is missing, not a folder,
// or not writable.
type downloadDirError struct {
	Dir        string
	Missing    bool
	NotDir     bool
	Unwritable bool
	Err        error
}

func (e *downloadDirError) Error() string {
	switch {
	case e.Missing:
		return "The Downloads folder does not exist. Choose another folder to save downloads."
	case e.NotDir:
		return "The configured Downloads path is not a folder. Choose a folder to save downloads."
	case e.Unwritable:
		return "The Downloads folder is not writable. Check its permissions or choose another folder."
	default:
		return "The Downloads folder could not be used. Choose another folder to save downloads."
	}
}

func (e *downloadDirError) Unwrap() error { return e.Err }

// safeDownloadName turns any stored filename into a plain filename that cannot escape its
// folder, hide behind a leading dot, or smuggle control or bidi-override characters.
// Both browser downloads (attachmentHeader) and native Downloads copies use this rule.
func safeDownloadName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || unicode.Is(unicode.Cf, r) {
			return '_'
		}
		return r
	}, store.DisplayText(name))
	if name = strings.TrimLeft(name, ". "); name == "" {
		return "download"
	}
	return name
}

// defaultDownloadsDir is the operating system's default Downloads folder (~/Downloads).
func defaultDownloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Downloads")
}

// effectiveDownloads returns the Downloads folder path and its origin ("config.toml" or
// "default").
func (a *app) effectiveDownloads(cfg configfile.Config) (dir, source string) {
	dir = strings.TrimSpace(cfg.Downloads)
	source = cfg.DownloadsSource
	if dir == "" {
		dir = defaultDownloadsDir()
		source = configfile.SourceDefault
	}
	if source == "" {
		source = configfile.SourceDefault
	}
	return filepath.Clean(dir), source
}

// downloadsFolder reads the current Downloads folder from config.toml (or the OS default
// when unset). A broken config.toml returns its load error.
func (a *app) downloadsFolder() (string, error) {
	cfg, err := a.machineConfig()
	if err != nil {
		return "", err
	}
	dir, _ := a.effectiveDownloads(cfg)
	if dir == "" || dir == "." {
		return "", &downloadDirError{Missing: true}
	}
	return dir, nil
}

// copyToDownloads copies src into dir under safeDownloadName(rawName). The write goes to a
// temp file in dir, syncs and closes it, and renames or links it into place so a failure
// never leaves a partial file.
func copyToDownloads(dir, rawName string, src io.Reader, policy downloadPolicy) (dst, safeName string, outcome copyOutcome, err error) {
	safeName = safeDownloadName(rawName)
	dir = filepath.Clean(dir)

	info, statErr := os.Stat(dir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return "", safeName, 0, &downloadDirError{Dir: dir, Missing: true, Err: statErr}
		}
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: isPermErr(statErr), Err: statErr}
	}
	if !info.IsDir() {
		return "", safeName, 0, &downloadDirError{Dir: dir, NotDir: true}
	}

	dst = filepath.Join(dir, safeName)
	if filepath.Dir(dst) != dir || filepath.Base(dst) != safeName {
		return "", safeName, 0, errors.New("unsafe download filename")
	}

	_, lstatErr := os.Lstat(dst)
	exists := lstatErr == nil
	if lstatErr != nil && !errors.Is(lstatErr, os.ErrNotExist) {
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: isPermErr(lstatErr), Err: lstatErr}
	}
	if exists {
		switch policy {
		case downloadAsk:
			return dst, safeName, copyClash, nil
		case downloadSkip:
			return dst, safeName, copySkipped, nil
		}
	}

	tmp, createErr := os.CreateTemp(dir, downloadTempPattern)
	if createErr != nil {
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: isPermErr(createErr), Err: createErr}
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, copyErr := io.Copy(tmp, src); copyErr != nil {
		_ = tmp.Close()
		return "", safeName, 0, copyErr
	}
	if syncErr := tmp.Sync(); syncErr != nil {
		_ = tmp.Close()
		return "", safeName, 0, syncErr
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return "", safeName, 0, closeErr
	}

	if policy == downloadReplace {
		if renameErr := os.Rename(tmpPath, dst); renameErr != nil {
			return "", safeName, 0, classifyDirErr(dir, renameErr)
		}
		committed = true
		if exists {
			return dst, safeName, copyReplaced, nil
		}
		return dst, safeName, copySaved, nil
	}

	// downloadAsk saw no file at dst; link atomically so a concurrent file is never clobbered.
	if linkErr := os.Link(tmpPath, dst); linkErr == nil {
		_ = os.Remove(tmpPath)
		committed = true
		return dst, safeName, copySaved, nil
	} else if errors.Is(linkErr, os.ErrExist) {
		return dst, safeName, copyClash, nil
	} else if isPermErr(linkErr) {
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: true, Err: linkErr}
	}

	// Filesystem without hardlink support: re-check and rename.
	if _, checkErr := os.Lstat(dst); checkErr == nil {
		return dst, safeName, copyClash, nil
	}
	if renameErr := os.Rename(tmpPath, dst); renameErr != nil {
		return "", safeName, 0, classifyDirErr(dir, renameErr)
	}
	committed = true
	return dst, safeName, copySaved, nil
}

func isPermErr(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES)
}

func classifyDirErr(dir string, err error) error {
	if isPermErr(err) {
		return &downloadDirError{Dir: dir, Unwritable: true, Err: err}
	}
	return err
}

// revealRegistry holds opaque tokens for recently downloaded paths during this server run.
// HTTP requests pass a token, never a filesystem path.
type revealRegistry struct {
	mu      sync.Mutex
	order   []string
	entries map[string][]string
}

func newRevealRegistry() *revealRegistry {
	return &revealRegistry{entries: map[string][]string{}}
}

// register stores one or more saved paths under a fresh random token and evicts the oldest
// token if the registry exceeds revealMaxEntries.
func (r *revealRegistry) register(paths ...string) string {
	var clean []string
	for _, p := range paths {
		if p != "" {
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return ""
	}
	token := rand.Text()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[token] = clean
	r.order = append(r.order, token)
	for len(r.order) > revealMaxEntries {
		oldest := r.order[0]
		r.order = r.order[1:]
		delete(r.entries, oldest)
	}
	return token
}

// lookup returns a defensive copy of the saved paths for token, or false when unknown.
func (r *revealRegistry) lookup(token string) ([]string, bool) {
	if token == "" {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	paths, ok := r.entries[token]
	if !ok || len(paths) == 0 {
		return nil, false
	}
	return slices.Clone(paths), true
}

// revealAction builds the toast's Reveal POST button for a registered token.
func (a *app) revealAction(token, name string) *feedbackAction {
	if token == "" || !a.hasHost() {
		return nil
	}
	aria := "Reveal in file manager"
	if name != "" {
		aria = "Reveal " + name
	}
	return &feedbackAction{
		Label:     labelReveal,
		Href:      a.path(revealPath) + "?" + paramRevealToken + "=" + url.QueryEscape(token),
		AriaLabel: aria,
	}
}

// downloadClashChoice is one resolution button in a download-clash dialog.
type downloadClashChoice struct {
	Label   string
	Value   string
	Primary bool
}

// downloadClashView is the dialog shown when a downloaded file already exists in Downloads.
// Both single-file download (#380) and batch download (#381) share this dialog.
type downloadClashView struct {
	Title   string
	Text    string
	Action  string
	Hidden  []hiddenField
	Choices []downloadClashChoice
}

// downloadDirErrorView is the dialog shown when the Downloads folder is missing, unwritable,
// or unreadable from config.toml.
type downloadDirErrorView struct {
	Title        string
	Problem      string
	Path         string
	PickHref     string
	SettingsHref string
}

func (a *app) downloadDirErrorView(dir, problem string, canPick bool) downloadDirErrorView {
	v := downloadDirErrorView{
		Title:        downloadErrorHeading,
		Problem:      problem,
		Path:         dir,
		SettingsHref: a.path(settingsScreen.Path) + "?group=" + url.QueryEscape(groupMachine),
	}
	if canPick && a.hasHost() {
		v.PickHref = a.path(settingsDownloadsPickPath) + "?" + paramPickFrom + "=" + pickFromDialog
	}
	return v
}

func (a *app) singleDownloadClashView(routePath string, query url.Values, safeName, dir string) downloadClashView {
	return downloadClashView{
		Title:  downloadClashHeading,
		Text:   safeName + " already exists in " + dir + ".",
		Action: a.downloadClashActionURL(routePath, query),
		Choices: []downloadClashChoice{
			{Label: "Skip", Value: clashActionSkip},
			{Label: "Replace", Value: clashActionReplace, Primary: true},
		},
	}
}

func (a *app) downloadClashActionURL(routePath string, query url.Values) string {
	clean := make(url.Values, len(query))
	for k, vals := range query {
		if k == paramClashAction {
			continue
		}
		clean[k] = slices.Clone(vals)
	}
	if len(clean) == 0 {
		return a.path(routePath)
	}
	return a.path(routePath) + "?" + clean.Encode()
}

func parseDownloadPolicy(raw string) downloadPolicy {
	switch raw {
	case clashActionReplace:
		return downloadReplace
	case clashActionSkip:
		return downloadSkip
	default:
		return downloadAsk
	}
}

// downloadRoutes registers the native download, reveal, and folder-picker POST routes.
func (a *app) downloadRoutes(r router, settingsT, downloadsT *template.Template) {
	r.post(downloadPath, a.downloadToFolder(downloadsT))
	r.post(profileCVDownloadPath, a.profileCVDownloadToFolder(downloadsT))
	r.post(revealPath, a.revealDownloads(downloadsT))
	r.post(settingsDownloadsPickPath, a.pickDownloadsFolder(settingsT, downloadsT))
}

func (a *app) downloadToFolder(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		a.handleSingleDownload(w, q, t, downloadPath, a.openApplicationDownload)
	}
}

func (a *app) profileCVDownloadToFolder(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		a.handleSingleDownload(w, q, t, profileCVDownloadPath, a.openProfileCVDownload)
	}
}

// handleSingleDownload serves POST /files/download and POST /profile/cv/download when a
// native host is present: copies the validated file atomically into Downloads, asks Skip or
// Replace on a name clash, or reports folder problems with a way to choose another folder.
func (a *app) handleSingleDownload(w http.ResponseWriter, q *http.Request, t *template.Template, routePath string, open func(*http.Request) (downloadSource, bool)) {
	if !a.hasHost() {
		http.Error(w, hostOnlyError, http.StatusNotFound)
		return
	}
	src, ok := open(q)
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	defer func() { _ = src.file.Close() }()

	dir, err := a.downloadsFolder()
	if err != nil {
		var dirErr *downloadDirError
		if errors.As(err, &dirErr) {
			draw(w, t, tmplDownloadDirError, a.downloadDirErrorView(dirErr.Dir, dirErr.Error(), true))
			return
		}
		draw(w, t, tmplDownloadDirError, a.downloadDirErrorView("", configProblemText(err), false))
		return
	}

	policy := parseDownloadPolicy(q.FormValue(paramClashAction))
	dst, safeName, outcome, err := copyToDownloads(dir, src.name, src.file, policy)
	if err != nil {
		var dirErr *downloadDirError
		if errors.As(err, &dirErr) {
			draw(w, t, tmplDownloadDirError, a.downloadDirErrorView(dirErr.Dir, dirErr.Error(), true))
			return
		}
		draw(w, t, "feedback", feedback{Message: "Could not save " + safeName + ": " + store.DisplayText(err.Error())})
		return
	}

	switch outcome {
	case copyClash:
		draw(w, t, tmplDownloadClash, a.singleDownloadClashView(routePath, q.URL.Query(), safeName, dir))
	case copySaved:
		token := a.reveals.register(dst)
		draw(w, t, "feedback", feedback{Message: "Saved " + safeName, Action: a.revealAction(token, safeName)})
	case copyReplaced:
		token := a.reveals.register(dst)
		draw(w, t, "feedback", feedback{Message: "Replaced " + safeName, Action: a.revealAction(token, safeName)})
	case copySkipped:
		token := a.reveals.register(dst)
		draw(w, t, "feedback", feedback{Message: "Skipped " + safeName + " (kept existing file)", Action: a.revealAction(token, safeName)})
	}
}

// revealDownloads is POST /files/reveal?token=...: resolves the server-issued token and asks
// the native host to highlight those files. Forged or unknown tokens are rejected with 404.
func (a *app) revealDownloads(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if !a.hasHost() {
			http.Error(w, hostOnlyError, http.StatusNotFound)
			return
		}
		paths, ok := a.reveals.lookup(q.FormValue(paramRevealToken))
		if !ok {
			http.Error(w, "That download is no longer available to reveal.", http.StatusNotFound)
			return
		}
		if err := a.host.Reveal(paths...); err != nil {
			draw(w, t, "feedback", feedback{Message: "Could not reveal file: " + store.DisplayText(err.Error())})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// downloadsRow is the Downloads row shown in Settings › This machine when a native host is
// active. Browser mode omits it.
func (a *app) downloadsRow(cfg configfile.Config) settingRow {
	dir, source := a.effectiveDownloads(cfg)
	return settingRow{
		Label:   labelDownloads,
		Value:   dir,
		Origin:  sourceLabel(source),
		Warning: configWarning(cfg, cfgKeyDownloads),
		Actions: []rowAction{{Label: labelChooseFolder, Href: a.path(settingsDownloadsPickPath), Post: true}},
	}
}

// pickDownloadsFolder is POST /settings/downloads/pick: opens the native folder picker and
// writes downloads into config.toml via config.Patch. Cancelling leaves config.toml untouched.
func (a *app) pickDownloadsFolder(settingsT, downloadsT *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.hasHost() {
			http.Error(w, hostOnlyError, http.StatusNotFound)
			return
		}
		fromDialog := r.URL.Query().Get(paramPickFrom) == pickFromDialog
		fail := func(dir, msg string, canPick bool) {
			if fromDialog {
				draw(w, downloadsT, tmplDownloadDirError, a.downloadDirErrorView(dir, msg, canPick))
				return
			}
			draw(w, settingsT, "feedback", feedback{Message: msg})
		}
		was, err := a.machineConfig()
		if err != nil {
			fail("", configProblemText(err), false)
			return
		}
		initial, _ := a.effectiveDownloads(was)
		chosen, ok, pickErr := a.host.PickFolder(r.Context(), pickDownloadsTitle, initial)
		if pickErr != nil {
			fail(initial, "Could not choose folder: "+store.DisplayText(pickErr.Error()), true)
			return
		}
		chosen = strings.TrimSpace(chosen)
		if !ok || chosen == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		chosen = filepath.Clean(chosen)
		if err := a.writeConfig(cfgKeyDownloads, chosen); err != nil {
			msg := "Could not save Downloads folder: " + store.DisplayText(err.Error())
			if fromDialog {
				draw(w, downloadsT, tmplDownloadDirError, a.downloadDirErrorView(chosen, msg, true))
				return
			}
			a.answerSettings(w, settingsT, groupMachine, feedback{Message: msg})
			return
		}
		prev := ""
		prevLabel := configfile.SourceDefault
		if was.DownloadsSource == configfile.SourceConfig && was.Downloads != "" {
			prev = was.Downloads
			prevLabel = was.Downloads
		}
		undo := a.undoLog.record(labelDownloads+" back to "+prevLabel, a.undoConfig(cfgKeyDownloads, prev))
		fb := feedback{Message: "Saved Downloads: " + chosen, Undo: undo}
		if fromDialog {
			draw(w, downloadsT, "feedback", fb)
			return
		}
		a.answerSettings(w, settingsT, groupMachine, fb)
	}
}
