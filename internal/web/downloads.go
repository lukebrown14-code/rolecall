package web

import (
	"crypto/rand"
	"errors"
	"fmt"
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
	downloadAllPath           = "/files/download-all"
	downloadAllStepPath       = "/files/download-all/step"
	revealPath                = "/files/reveal"
	settingsDownloadsPickPath = "/settings/downloads/pick"

	paramClashAction = "action"
	paramBatchToken  = "batch"
	paramRevealToken = "token"
	paramPickFrom    = "from"

	clashActionSkip       = "skip"
	clashActionReplace    = "replace"
	clashActionReplaceAll = "replace_all"
	clashActionStop       = "stop"
	pickFromDialog        = "dialog"

	downloadTempPattern = ".rolecall-download-*"
	revealMaxEntries    = 64
	batchMaxEntries     = 32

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
	Title    string
	Text     string
	Action   string
	Hidden   []hiddenField
	Choices  []downloadClashChoice
	NoCancel bool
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
	// Generated exports stream to the browser on GET. Only a native POST can write
	// to Downloads, using the same folder and name-clash handling as PDFs.
	export := func(route string, serve func(http.ResponseWriter, *http.Request, *template.Template)) {
		r.get(route, func(w http.ResponseWriter, q *http.Request) { serve(w, q, nil) })
		if a.hasHost() {
			r.post(route, func(w http.ResponseWriter, q *http.Request) { serve(w, q, downloadsT) })
		}
	}
	export(portableExportPath, a.portableExport)
	export("/files/version", a.versionDownload)
	export(wordExportPath, a.wordDownload)
	export("/profile/onboarding/source", a.resumeSource)
	r.post(downloadPath, a.downloadToFolder(downloadsT))
	r.post(downloadAllPath, a.downloadAllPDFs(downloadsT))
	r.post(downloadAllStepPath, a.downloadAllPDFsStep(downloadsT))
	r.post(profileCVDownloadPath, a.profileCVDownloadToFolder(downloadsT))
	r.post(revealPath, a.revealDownloads(downloadsT))
	r.post(settingsDownloadsPickPath, a.pickDownloadsFolder(settingsT, downloadsT))
}

func (a *app) downloadToFolder(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		a.handleSingleDownload(w, q, t, a.openApplicationDownload)
	}
}

func (a *app) profileCVDownloadToFolder(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		a.handleSingleDownload(w, q, t, a.openProfileCVDownload)
	}
}

// handleSingleDownload serves POST /files/download and POST /profile/cv/download when a
// native host is present: copies the validated file atomically into Downloads, asks Skip or
// Replace on a name clash, or reports folder problems with a way to choose another folder.
func (a *app) handleSingleDownload(w http.ResponseWriter, q *http.Request, t *template.Template, open func(*http.Request) (downloadSource, bool)) {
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
	a.saveDownload(w, q, t, src.name, src.file)
}

func (a *app) saveDownload(w http.ResponseWriter, q *http.Request, t *template.Template, name string, source io.Reader) {
	routePath := strings.TrimPrefix(q.URL.Path, a.base)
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
	dst, safeName, outcome, err := copyToDownloads(dir, name, source, policy)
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

// downloadBatch is the server-side state machine of one in-progress "Download all PDFs"
// batch (K17, #381). Clients carry only an opaque random token, never paths or file lists.
type downloadBatch struct {
	folder     string
	dir        string
	pdfs       []string
	index      int
	replaceAll bool
	saved      []string
	replaced   []string
	skipped    []string
	paths      []string
}

// downloadBatchRegistry holds active "Download all PDFs" batches keyed by opaque random
// tokens. Each clash step consumes its token via take() and, if another clash occurs,
// stores the advanced batch under a fresh token via put().
type downloadBatchRegistry struct {
	mu      sync.Mutex
	order   []string
	entries map[string]*downloadBatch
}

func newDownloadBatchRegistry() *downloadBatchRegistry {
	return &downloadBatchRegistry{entries: map[string]*downloadBatch{}}
}

func (r *downloadBatchRegistry) put(b *downloadBatch) string {
	if b == nil {
		return ""
	}
	token := rand.Text()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[token] = b
	r.order = append(r.order, token)
	for len(r.order) > batchMaxEntries {
		oldest := r.order[0]
		r.order = r.order[1:]
		delete(r.entries, oldest)
	}
	return token
}

func (r *downloadBatchRegistry) take(token string) (*downloadBatch, bool) {
	if token == "" {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.entries[token]
	if !ok {
		return nil, false
	}
	delete(r.entries, token)
	if i := slices.Index(r.order, token); i >= 0 {
		r.order = slices.Delete(r.order, i, i+1)
	}
	return b, true
}

func (a *app) batchDownloadClashView(token, safeName, dir string, current, total int) downloadClashView {
	return downloadClashView{
		Title:    downloadClashHeading,
		Text:     fmt.Sprintf("%s already exists in %s (file %d of %d).", safeName, dir, current, total),
		Action:   a.path(downloadAllStepPath),
		Hidden:   []hiddenField{{Name: paramBatchToken, Value: token}},
		NoCancel: true,
		Choices: []downloadClashChoice{
			{Label: "Stop", Value: clashActionStop},
			{Label: "Skip", Value: clashActionSkip},
			{Label: "Replace all", Value: clashActionReplaceAll},
			{Label: "Replace", Value: clashActionReplace, Primary: true},
		},
	}
}

// downloadAllPDFs is POST /files/download-all?app=: starts a fresh batch copying every
// built PDF of the Application into the configured Downloads folder.
func (a *app) downloadAllPDFs(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if !a.hasHost() {
			http.Error(w, hostOnlyError, http.StatusNotFound)
			return
		}
		r, ok := a.chosen(q.URL.Query().Get(paramApp))
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		if len(r.PDFs) == 0 {
			draw(w, t, "feedback", feedback{Message: "No built PDFs to download."})
			return
		}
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
		pdfs := slices.Clone(r.PDFs)
		slices.Sort(pdfs)
		b := &downloadBatch{
			folder: r.Folder,
			dir:    dir,
			pdfs:   pdfs,
		}
		a.runBatch(w, t, b, downloadAsk)
	}
}

// downloadAllPDFsStep is POST /files/download-all/step: advances a paused batch using the
// Owner's clash resolution choice (skip, replace, replace_all, or stop).
func (a *app) downloadAllPDFsStep(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if !a.hasHost() {
			http.Error(w, hostOnlyError, http.StatusNotFound)
			return
		}
		b, ok := a.batches.take(q.FormValue(paramBatchToken))
		if !ok {
			http.Error(w, "That download batch is no longer active.", http.StatusNotFound)
			return
		}
		switch q.FormValue(paramClashAction) {
		case clashActionStop:
			a.finishBatch(w, t, b, true)
		case clashActionSkip:
			if b.index < len(b.pdfs) {
				b.skipped = append(b.skipped, safeDownloadName(b.pdfs[b.index]))
				b.index++
			}
			a.runBatch(w, t, b, downloadAsk)
		case clashActionReplace:
			a.runBatch(w, t, b, downloadReplace)
		case clashActionReplaceAll:
			b.replaceAll = true
			a.runBatch(w, t, b, downloadReplace)
		default:
			http.Error(w, "Unknown download action.", http.StatusBadRequest)
		}
	}
}

func (a *app) runBatch(w http.ResponseWriter, t *template.Template, b *downloadBatch, firstPolicy downloadPolicy) {
	for b.index < len(b.pdfs) {
		pdf := b.pdfs[b.index]
		policy := downloadAsk
		if b.replaceAll {
			policy = downloadReplace
		} else if firstPolicy != downloadAsk {
			policy = firstPolicy
			firstPolicy = downloadAsk
		}

		dst, safeName, outcome, err := a.copyBatchPDF(b.folder, b.dir, pdf, policy)
		if err != nil {
			a.batchError(w, t, b, safeName, err)
			return
		}
		switch outcome {
		case copyClash:
			token := a.batches.put(b)
			draw(w, t, tmplDownloadClash, a.batchDownloadClashView(token, safeName, b.dir, b.index+1, len(b.pdfs)))
			return
		case copySaved:
			b.saved = append(b.saved, safeName)
			b.paths = append(b.paths, dst)
		case copyReplaced:
			b.replaced = append(b.replaced, safeName)
			b.paths = append(b.paths, dst)
		case copySkipped:
			b.skipped = append(b.skipped, safeName)
		}
		b.index++
	}
	a.finishBatch(w, t, b, false)
}

func (a *app) copyBatchPDF(folder, dir, pdf string, policy downloadPolicy) (dst, safeName string, outcome copyOutcome, err error) {
	safeName = safeDownloadName(pdf)
	f, _, openErr := a.workspace.OpenKept(folder, "out/"+pdf)
	if openErr != nil {
		return "", safeName, 0, openErr
	}
	defer func() { _ = f.Close() }()
	return copyToDownloads(dir, pdf, f, policy)
}

func (a *app) batchError(w http.ResponseWriter, t *template.Template, b *downloadBatch, safeName string, err error) {
	var dirErr *downloadDirError
	if errors.As(err, &dirErr) {
		problem := dirErr.Error()
		if summary := batchSummaryMessage(b.saved, b.replaced, b.skipped, false); summary != "" {
			problem += " " + summary + "."
		}
		draw(w, t, tmplDownloadDirError, a.downloadDirErrorView(dirErr.Dir, problem, true))
		return
	}
	msg := join([]string{
		"Could not save " + safeName + ": " + store.DisplayText(err.Error()),
		batchSummaryMessage(b.saved, b.replaced, b.skipped, false),
	})
	fb := feedback{Message: msg}
	if paths := dedupePaths(b.paths); len(paths) > 0 {
		fb.Action = a.revealBatchAction(paths)
	}
	draw(w, t, "feedback", fb)
}

func (a *app) finishBatch(w http.ResponseWriter, t *template.Template, b *downloadBatch, stopped bool) {
	fb := feedback{Message: batchSummaryMessage(b.saved, b.replaced, b.skipped, stopped)}
	if paths := dedupePaths(b.paths); len(paths) > 0 {
		fb.Action = a.revealBatchAction(paths)
	}
	draw(w, t, "feedback", fb)
}

func (a *app) revealBatchAction(paths []string) *feedbackAction {
	token := a.reveals.register(paths...)
	name := "downloaded PDFs"
	if len(paths) == 1 {
		name = filepath.Base(paths[0])
	}
	return a.revealAction(token, name)
}

func batchSummaryMessage(saved, replaced, skipped []string, stopped bool) string {
	var parts []string
	if len(saved) > 0 {
		parts = append(parts, fmt.Sprintf("Saved %s", strings.Join(saved, ", ")))
	}
	if len(replaced) > 0 {
		parts = append(parts, fmt.Sprintf("Replaced %s", strings.Join(replaced, ", ")))
	}
	if len(skipped) > 0 {
		parts = append(parts, fmt.Sprintf("Skipped %s", strings.Join(skipped, ", ")))
	}
	if stopped {
		if len(parts) == 0 {
			return "Stopped · No files copied"
		}
		parts = append(parts, "Stopped")
	}
	return join(parts)
}

func dedupePaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}
