package screens

import (
	"crypto/rand"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"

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
	r.post(downloadPath, a.downloadToFolder(downloadsT, a.openApplicationDownload))
	r.post(downloadAllPath, a.downloadAllPDFs(downloadsT))
	r.post(downloadAllStepPath, a.downloadAllPDFsStep(downloadsT))
	r.post(profileCVDownloadPath, a.downloadToFolder(downloadsT, a.openProfileCVDownload))
	r.post(revealPath, a.revealDownloads(downloadsT))
	r.post(settingsDownloadsPickPath, a.pickDownloadsFolder(settingsT, downloadsT))
}

// downloadToFolder handles native downloads for both application files and CVs.
func (a *app) downloadToFolder(t *template.Template, open func(*http.Request) (downloadSource, bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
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
