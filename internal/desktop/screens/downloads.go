package screens

import (
	"bytes"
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

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/downloads"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Native downloads into the Owner's Downloads folder (issue #380): safe naming shared with
// browser attachment downloads, atomic copy into the configured Downloads folder, clash and
// folder-error dialogs reusable by batch download (#381), a bounded server-side Reveal token
// registry, and the Settings › Folders and editor › Downloads folder picker.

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

	octetStreamMIME  = "application/octet-stream"
	revealMaxEntries = 64
	batchMaxEntries  = 32

	hostOnlyError        = "Not available in browser mode."
	labelChooseFolder    = "Choose folder…"
	labelReveal          = "Reveal"
	labelSkip            = "Skip"
	pickDownloadsTitle   = "Choose Downloads folder"
	downloadErrorHeading = "Can’t save to Downloads"
	downloadClashHeading = "File already exists"

	tmplDownloadClash    = "download-clash"
	tmplDownloadDirError = "download-dir-error"
)

// tokenStore holds values under opaque random tokens during this server run, so a page
// carries a token and never a filesystem path. The oldest goes once there are more than max.
type tokenStore[T any] struct {
	max     int
	mu      sync.Mutex
	order   []string
	entries map[string]T
}

func newTokenStore[T any](max int) *tokenStore[T] {
	return &tokenStore[T]{max: max, entries: map[string]T{}}
}

func (s *tokenStore[T]) put(value T) string {
	token := rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[token] = value
	s.order = append(s.order, token)
	for len(s.order) > s.max {
		delete(s.entries, s.order[0])
		s.order = s.order[1:]
	}
	return token
}

func (s *tokenStore[T]) get(token string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.entries[token]
	return value, ok
}

// take is get for a token that works once.
func (s *tokenStore[T]) take(token string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.entries[token]
	delete(s.entries, token)
	s.order = slices.DeleteFunc(s.order, func(t string) bool { return t == token })
	return value, ok
}

// revealAction is the message's Reveal button for saved files, under a token the reveal route
// takes back.
func (a *app) revealAction(name string, paths ...string) *feedbackAction {
	if len(paths) == 0 || !a.hasHost() {
		return nil
	}
	return &feedbackAction{
		Label:     labelReveal,
		Href:      a.path(revealPath) + "?" + paramRevealToken + "=" + url.QueryEscape(a.reveals.put(slices.Clone(paths))),
		AriaLabel: "Reveal " + name,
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
		SettingsHref: a.settingsHref(settingsView{Page: pageFiles}),
	}
	if canPick && a.hasHost() {
		v.PickHref = a.path(settingsDownloadsPickPath) + "?" + paramPickFrom + "=" + pickFromDialog
	}
	return v
}

// drawDownloadsProblem says why there is no Downloads folder to save in.
func (a *app) drawDownloadsProblem(w http.ResponseWriter, t *template.Template, err error) {
	var dirErr *downloads.DirError
	if errors.As(err, &dirErr) {
		draw(w, t, tmplDownloadDirError, a.downloadDirErrorView(dirErr.Dir, dirErr.Error(), true))
		return
	}
	draw(w, t, tmplDownloadDirError, a.downloadDirErrorView("", configProblemText(err), false))
}

func (a *app) singleDownloadClashView(routePath string, query url.Values, safeName, dir string) downloadClashView {
	return downloadClashView{
		Title:  downloadClashHeading,
		Text:   safeName + " already exists in " + dir + ".",
		Action: a.downloadClashActionURL(routePath, query),
		Choices: []downloadClashChoice{
			{Label: labelSkip, Value: clashActionSkip},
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

func parseDownloadPolicy(raw string) downloads.Policy {
	switch raw {
	case clashActionReplace:
		return downloads.Replace
	case clashActionSkip:
		return downloads.Skip
	default:
		return downloads.Ask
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
	r.post(downloadPath, a.downloadToFolder(downloadsT, a.openApplicationDownload))
	r.post(downloadAllPath, a.downloadAllPDFs(downloadsT))
	r.post(downloadAllStepPath, a.downloadAllPDFsStep(downloadsT))
	r.post(profileCVDownloadPath, a.downloadToFolder(downloadsT, a.openProfileCVDownload))
	r.post(revealPath, a.revealDownloads(downloadsT))
	r.post(settingsDownloadsPickPath, a.pickDownloadsFolder(settingsT, downloadsT))
}

// hostOnly is a handler that only the native window has.
func (a *app) hostOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if !a.hasHost() {
			http.Error(w, hostOnlyError, http.StatusNotFound)
			return
		}
		h(w, q)
	}
}

// downloadToFolder handles native downloads for both application files and CVs.
func (a *app) downloadToFolder(t *template.Template, open func(*http.Request) (downloadSource, bool)) http.HandlerFunc {
	return a.hostOnly(func(w http.ResponseWriter, q *http.Request) {
		src, ok := open(q)
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		defer func() { _ = src.file.Close() }()
		a.saveDownload(w, q, t, src.name, src.file)
	})
}

// sendGenerated answers with a file held in memory: into Downloads for the native window,
// which gives downloads as its dialogs, else to the browser.
func (a *app) sendGenerated(w http.ResponseWriter, q *http.Request, downloads *template.Template, name, contentType string, data []byte) {
	if downloads != nil {
		a.saveDownload(w, q, downloads, name, bytes.NewReader(data))
		return
	}
	w.Header().Set("Content-Disposition", attachmentHeader(name))
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (a *app) saveDownload(w http.ResponseWriter, q *http.Request, t *template.Template, name string, source io.Reader) {
	routePath := strings.TrimPrefix(q.URL.Path, a.base)
	dir, err := a.downloadsFolder()
	if err != nil {
		a.drawDownloadsProblem(w, t, err)
		return
	}

	policy := parseDownloadPolicy(q.FormValue(paramClashAction))
	dst, safeName, outcome, err := downloads.Copy(dir, name, source, policy)
	if err != nil {
		var dirErr *downloads.DirError
		if errors.As(err, &dirErr) {
			draw(w, t, tmplDownloadDirError, a.downloadDirErrorView(dirErr.Dir, dirErr.Error(), true))
			return
		}
		draw(w, t, "feedback", feedback{Message: "Could not save " + safeName + ": " + store.DisplayText(err.Error())})
		return
	}

	var message string
	switch outcome {
	case downloads.Clash:
		draw(w, t, tmplDownloadClash, a.singleDownloadClashView(routePath, q.URL.Query(), safeName, dir))
		return
	case downloads.Saved:
		message = "Saved " + safeName
	case downloads.Replaced:
		message = "Replaced " + safeName
	case downloads.Skipped:
		message = "Skipped " + safeName + " (kept existing file)"
	}
	draw(w, t, "feedback", feedback{Message: message, Action: a.revealAction(safeName, dst)})
}

// revealDownloads is POST /files/reveal?token=...: resolves the server-issued token and asks
// the native host to highlight those files. Forged or unknown tokens are rejected with 404.
func (a *app) revealDownloads(t *template.Template) http.HandlerFunc {
	return a.hostOnly(func(w http.ResponseWriter, q *http.Request) {
		paths, ok := a.reveals.get(q.FormValue(paramRevealToken))
		if !ok {
			http.Error(w, "That download is no longer available to reveal.", http.StatusNotFound)
			return
		}
		if err := a.unlessAsking(func() error { return a.host.Reveal(paths...) }); err != nil {
			draw(w, t, "feedback", feedback{Message: "Could not reveal file: " + store.DisplayText(err.Error())})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// effectiveDownloads returns the Downloads folder path from config.toml, or the OS default
// when it is unset.
func (a *app) effectiveDownloads(cfg configfile.Config) string {
	dir := cfg.Downloads
	if !filepath.IsAbs(dir) {
		dir = strings.TrimSpace(dir)
	}
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dir = filepath.Join(home, "Downloads")
		}
	}
	return filepath.Clean(dir)
}

// downloadsFolder reads the current Downloads folder from config.toml (or the OS default
// when unset). A broken config.toml returns its load error.
func (a *app) downloadsFolder() (string, error) {
	cfg, err := a.machineConfig()
	if err != nil {
		return "", err
	}
	dir := a.effectiveDownloads(cfg)
	if dir == "" || dir == "." {
		return "", &downloads.DirError{Missing: true}
	}
	return dir, nil
}

// downloadsSetting is the Downloads folder in Settings › Folders and editor when a native host
// is active. Browser mode omits it.
func (a *app) downloadsSetting(cfg configfile.Config) setting {
	dir := a.effectiveDownloads(cfg)
	return setting{ID: configID(cfgKeyDownloads), Label: labelDownloads, Warning: configWarning(cfg, cfgKeyDownloads),
		Controls: []control{{Note: dir, Actions: []rowAction{{Label: labelChooseFolder, Href: a.path(settingsDownloadsPickPath), Post: true}}}}}
}

// pickDownloadsFolder is POST /settings/downloads/pick: opens the native folder picker and
// writes downloads into config.toml via config.Patch. Cancelling leaves config.toml untouched.
func (a *app) pickDownloadsFolder(settingsT, downloadsT *template.Template) http.HandlerFunc {
	return a.hostOnly(func(w http.ResponseWriter, r *http.Request) {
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
		initial := a.effectiveDownloads(was)
		chosen, ok, pickErr := a.server.pickFolder(w, r, pickDownloadsTitle, initial)
		if pickErr != nil {
			fail(initial, "Could not choose folder: "+store.DisplayText(pickErr.Error()), true)
			return
		}
		if !ok || chosen == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		chosen = filepath.Clean(chosen)
		back, held, err := a.changeConfig(cfgKeyDownloads, chosen)
		if err != nil {
			msg := "Could not save Downloads folder: " + store.DisplayText(err.Error())
			if fromDialog {
				draw(w, downloadsT, tmplDownloadDirError, a.downloadDirErrorView(chosen, msg, true))
				return
			}
			refuse(w, settingsT, configID(cfgKeyDownloads), errors.New(msg))
			return
		}
		prevLabel := configfile.SourceDefault
		if dir, _ := held.(string); dir != "" {
			prevLabel = dir
		}
		undone := "Downloads folder back to " + prevLabel
		if fromDialog {
			fb := feedback{Message: "Saved Downloads: " + chosen}
			if back != nil {
				fb.Undo = a.undoLog.record(undone, back)
			}
			draw(w, downloadsT, "feedback", fb)
			return
		}
		a.answerSaved(w, r, settingsT, settingsView{Page: pageFiles}, saved{ID: configID(cfgKeyDownloads), Message: "Saved Downloads: " + chosen, Undo: undone, Back: back})
	})
}
