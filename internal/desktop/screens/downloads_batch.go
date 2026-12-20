package screens

import (
	"crypto/rand"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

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
