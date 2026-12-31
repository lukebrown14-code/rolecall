package screens

import (
	"bytes"
	"errors"
	"html/template"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/downloads"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The record's files: what is attached to each Document, the built PDFs, the copy in sent/
// and the Markdown files. The Desktop app attaches, reads and hands them out. It builds
// none.

const (
	// attachPath takes a file, so security.go lets it send a larger body than a form.
	attachPath = "/files/attach"
	// maxUploadBytes is the largest attached file and the form around it.
	maxUploadBytes = store.MaxAttachedSize + 64<<10
	// Comparing large PDFs on a record refresh would make navigation wait.
	maxComparedPDFBytes = 2 << 20

	// The kinds of file a download names.
	kindAttached = "attached"
	kindPDF      = "pdf"
	kindSent     = "sent"
)

var documentLabels = map[string]string{store.AttachedResume: "Resume", store.AttachedCoverLetter: "Cover letter"}

var documentFiles = map[string]string{store.AttachedResume: fileResume, store.AttachedCoverLetter: fileLetter}

// fileLink is one file and what can be done with it. Read is "" for one the app cannot
// show, Open "" for one the Owner's Editor cannot open.
type fileLink struct{ Name, Read, Download, Open string }

// slotView is one Document's place for a file to send.
type slotView struct {
	Document, Label string
	Upload          string // where a picked or dropped file goes
	Attached        *fileLink
	Remove          string     // opens the question
	PDFs            []fileLink // built, shown while nothing is attached
}

type filesView struct {
	Title     string
	Meter     meter
	Slots     []slotView
	Note      string
	Collapsed bool // the working files are the ones sent
	Accept    string
	MaxBytes  int
	Pages     []fileLink // the Markdown files with text
	All       string     // opens the list of every file
	// DownloadAll copies every built PDF into Downloads (K17); set only when a native
	// Host is present and the Application has built PDFs.
	DownloadAll string
	// Applied opens the Move dialog at Applied, under a Draft whose files are all there
	// (the design's "I've applied"). Empty for any other Application.
	Applied string
	Missing []link // directs a Draft to each needed attachment slot
}

// submittedView is what was sent, from sent/.
type submittedView struct {
	At, Date string
	Rows     []submittedRow
}

type submittedRow struct {
	Label    string
	File     fileLink
	ShowName bool
}

// readable reports that the app can show a file's text.
func readable(name string) bool {
	return slices.Contains([]string{".md", ".markdown", ".txt"}, strings.ToLower(filepath.Ext(name)))
}

// sentCopy is sent/, or nil when there is none or it cannot be listed.
func (a *app) sentCopy(r store.Application) *store.Sent {
	if !r.HasSent {
		return nil
	}
	sent, err := a.workspace.SentCopy(r.Folder)
	if err != nil {
		return nil
	}
	return sent
}

func (a *app) sentLink(id string, f store.SentFile) fileLink {
	l := fileLink{Name: f.Name, Download: a.dialogHref("/files/download", id, "kind", kindSent, "file", f.Path)}
	if readable(f.Name) {
		l.Read = a.dialogHref("/files/read", id, "sent", f.Path)
	}
	return l
}

// submitted is each Document as it was sent: the file the Owner had attached, else the
// built PDF, else the Markdown.
func (a *app) submitted(id string, sent *store.Sent, env tracker.Env) *submittedView {
	if sent == nil {
		return nil
	}
	v := &submittedView{}
	if !sent.At.IsZero() {
		v.At = sent.At.In(env.Now.Location()).Format(time.DateOnly)
		v.Date = day(v.At, env.Now)
	}
	for _, document := range []string{store.AttachedResume, store.AttachedCoverLetter} {
		var attached, pdfs, markdown []store.SentFile
		for _, f := range sent.Files {
			switch {
			case f.Document != document:
			case f.Attached:
				attached = append(attached, f)
			case filepath.Ext(f.Name) == ".pdf":
				pdfs = append(pdfs, f)
			default:
				markdown = append(markdown, f)
			}
		}
		for _, files := range [][]store.SentFile{attached, pdfs, markdown} {
			if len(files) == 0 {
				continue
			}
			for _, f := range files {
				v.Rows = append(v.Rows, submittedRow{Label: documentLabels[document], File: a.sentLink(id, f), ShowName: v.At == "" || len(files) > 1})
			}
			break
		}
	}
	return v
}

// files is the side rail's files panel.
func (a *app) files(r store.Application, id string, sent *store.Sent) filesView {
	coverage := tracker.CoverageOf(r)
	v := filesView{Title: "Documents", MaxBytes: store.MaxAttachedSize, Accept: strings.Join(store.AttachedTypes, ","),
		All: a.dialogHref("/files/all", id),
		Meter: meter{Done: coverage.Have, Total: coverage.Need(),
			Label: plural(coverage.Have, "file", "files") + " of " + plural(coverage.Need(), "Document", "Documents") + " to send"}}
	if a.hasHost() && len(r.PDFs) > 0 {
		v.DownloadAll = a.dialogHref(downloadAllPath, id)
	}
	slot := func(document, label string, held *store.Attached) slotView {
		s := slotView{Document: document, Label: label,
			Upload: a.dialogHref(attachPath, id, "document", document, "was", held.Version())}
		if held == nil {
			for _, pdf := range r.BuiltPDFs(document) {
				s.PDFs = append(s.PDFs, a.pdfLink(id, pdf))
			}
			return s
		}
		link := fileLink{Name: held.Name, Download: a.dialogHref("/files/download", id, "kind", kindAttached, "document", document)}
		if readable(held.Name) {
			// Only a text file is worth opening in the Owner's Editor; a PDF is not.
			link.Read = a.dialogHref("/files/read", id, "document", document)
			link.Open = a.openHref(id, editKindDocument, "", document, 0)
		}
		s.Attached, s.Remove = &link, a.dialogHref("/files/remove", id, "document", document, "was", held.Version())
		return s
	}
	for _, d := range coverage.Documents {
		v.Slots = append(v.Slots, slot(d.Document, documentLabels[d.Document], d.Attached))
		if r.Status == store.StatusDraft && !d.Covered() {
			v.Missing = append(v.Missing, link{Label: "Go to " + documentNames[d.Document], Href: "#attach-" + d.Document})
		}
	}
	if r.Status == store.StatusDraft && coverage.Have == coverage.Need() {
		v.Applied = a.dialogHref("/move", id, "to", store.StatusApplied)
	}
	switch r.LetterRequirement() {
	case store.LetterUnclear:
		v.Note = "Cover letter requirement unclear · Check the employer instructions"
	case store.LetterRequired:
		v.Note = "Cover letter required by employer"
	case store.LetterRequested:
		v.Note = "Cover letter requested"
	case store.LetterOmitted:
		v.Note = "Resume only · Cover letter not required"
		if r.AttachedCoverLetter != nil {
			v.Slots = append(v.Slots, slot(store.AttachedCoverLetter, documentLabels[store.AttachedCoverLetter]+" · Optional", r.AttachedCoverLetter))
		}
	}
	if sent != nil {
		v.Title = "Working files"
		v.Collapsed = a.sameAsSent(r.Folder, v.Slots, sent.Files)
	}
	for _, name := range markdownFiles {
		text, problem := a.readingText(r.Folder, name)
		if problem == "" && strings.TrimSpace(string(text)) == "" {
			continue
		}
		v.Pages = append(v.Pages, fileLink{Name: name, Read: a.dialogHref("/files/read", id, "name", name)})
	}
	return v
}

// sameAsSent reports that each working slot matches the files archived for that Document.
// Markdown sources have their own disclosure.
func (a *app) sameAsSent(folder string, slots []slotView, sent []store.SentFile) bool {
	budget := int64(maxComparedPDFBytes)
	for _, file := range sent {
		if file.Document != "" && (file.Attached || strings.HasPrefix(file.Path, "sent/out/")) &&
			!slices.ContainsFunc(slots, func(slot slotView) bool { return slot.Document == file.Document }) {
			return false
		}
	}
	for _, slot := range slots {
		var attachments, pdfs []store.SentFile
		for _, file := range sent {
			if file.Document != slot.Document {
				continue
			}
			if file.Attached {
				attachments = append(attachments, file)
			} else if strings.HasPrefix(file.Path, "sent/out/") {
				pdfs = append(pdfs, file)
			}
		}
		if slot.Attached != nil {
			if len(attachments) != 1 {
				return false
			}
			same, err := a.workspace.SameAsSent(folder, slot.Document)
			if err != nil || !same {
				return false
			}
			continue
		}
		if len(attachments) != 0 || len(slot.PDFs) == 0 || len(slot.PDFs) != len(pdfs) {
			return false
		}
		for _, pdf := range slot.PDFs {
			i := slices.IndexFunc(pdfs, func(f store.SentFile) bool { return f.Name == pdf.Name })
			if i < 0 {
				return false
			}
			size, same := a.sameKeptPDF(folder, pdf.Name, pdfs[i].Path, budget)
			if !same {
				return false
			}
			budget -= size
		}
	}
	return len(slots) > 0
}

func (a *app) sameKeptPDF(folder, name, sent string, budget int64) (int64, bool) {
	current, currentInfo, err := a.workspace.OpenKept(folder, "out/"+name)
	if err != nil {
		return 0, false
	}
	defer func() { _ = current.Close() }()
	archived, archivedInfo, err := a.workspace.OpenKept(folder, sent)
	if err != nil {
		return 0, false
	}
	defer func() { _ = archived.Close() }()
	size := currentInfo.Size()
	if size != archivedInfo.Size() || size > budget {
		return 0, false
	}
	var before, after [32 << 10]byte
	for remaining := size; remaining > 0; {
		count := min(remaining, int64(len(before)))
		if _, err := io.ReadFull(current, before[:count]); err != nil {
			return 0, false
		}
		if _, err := io.ReadFull(archived, after[:count]); err != nil || !bytes.Equal(before[:count], after[:count]) {
			return 0, false
		}
		remaining -= count
	}
	_, currentEnd := current.Read(before[:1])
	_, archivedEnd := archived.Read(after[:1])
	return size, currentEnd == io.EOF && archivedEnd == io.EOF
}

func (a *app) pdfLink(id, name string) fileLink {
	return fileLink{Name: name, Download: a.dialogHref("/files/download", id, "kind", kindPDF, "name", name)}
}

func (a *app) fileRoutes(r router, t *template.Template) {
	r.get("/files/history", a.history(t))
	r.post("/files/restore", a.versionAction(t))
	r.post("/files/open-version", a.versionAction(t))
	r.get("/files/all", a.allFiles(t))
	r.get("/files/read", a.readFile(t))
	r.get("/files/download", a.download)
	r.get("/files/remove", a.removeDialog(t))
	r.post("/files/remove", a.removeFile(t))
	r.post(attachPath, a.attach(t))
}

// downloadSource is one validated Workspace file ready to stream or copy into Downloads.
type downloadSource struct {
	file io.ReadSeekCloser
	name string
	at   time.Time
}

// openApplicationDownload resolves one downloadable file of an Application from the request
// query. Only a file a listing of the Application holds can be named.
func (a *app) openApplicationDownload(q *http.Request) (downloadSource, bool) {
	query := q.URL.Query()
	r, ok := a.chosen(query.Get(paramApp))
	if !ok {
		return downloadSource{}, false
	}
	var (
		src downloadSource
		err = os.ErrNotExist
	)
	open := func(file string) {
		var info os.FileInfo
		var opened *os.File
		if opened, info, err = a.workspace.OpenKept(r.Folder, file); err == nil {
			src = downloadSource{file: opened, name: path.Base(file), at: info.ModTime()}
		}
	}
	switch query.Get("kind") {
	case kindAttached:
		var slot store.Slot
		if slot, err = store.ApplicationSlot(r.Folder, query.Get("document")); err == nil {
			var f io.ReadSeekCloser
			var held *store.Attached
			if f, held, err = a.workspace.OpenAttached(slot); err == nil {
				src = downloadSource{file: f, name: held.Name, at: held.At}
			}
		}
	case kindPDF:
		if pdf := query.Get("name"); slices.Contains(r.PDFs, pdf) {
			open("out/" + pdf)
		}
	case kindSent:
		if sent := a.sentCopy(r); sent != nil {
			file := query.Get("file")
			if slices.ContainsFunc(sent.Files, func(s store.SentFile) bool { return s.Path == file }) {
				open(file)
			}
		}
	}
	if err != nil || src.file == nil {
		return downloadSource{}, false
	}
	return src, true
}

// serveAttachment writes one validated downloadSource as a browser file download.
func serveAttachment(w http.ResponseWriter, q *http.Request, src downloadSource) {
	defer func() { _ = src.file.Close() }()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", attachmentHeader(src.name))
	http.ServeContent(w, q, "", src.at, src.file)
}

// download hands out one file as a file, never as a page: GET /files/download?app=&kind=.
// Only a file a listing of the Application holds can be named.
func (a *app) download(w http.ResponseWriter, q *http.Request) {
	src, ok := a.openApplicationDownload(q)
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	serveAttachment(w, q, src)
}

// attachmentHeader is the Content-Disposition of a download under a name no system will
// read as a path or an instruction.
func attachmentHeader(name string) string {
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": downloads.SafeName(name)}); v != "" {
		return v
	}
	return "attachment"
}

// uploadedFile is the file part of an upload, with the name exactly as it was sent:
// Part.FileName would cut a path down to its last part, and the store refuses it instead.
func uploadedFile(q *http.Request) (string, *multipart.Part, error) {
	reader, err := q.MultipartReader()
	if err != nil {
		return "", nil, err
	}
	for {
		part, err := reader.NextPart()
		if err != nil {
			return "", nil, err
		}
		if part.FormName() != "file" {
			continue
		}
		_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil {
			return "", nil, store.ErrAttachedName
		}
		return params["filename"], part, nil
	}
}

// unfinished reports that a file was attached, put back or removed, but not all of the change was
// made or confirmed.
// The error's own text tells the Owner so.
func unfinished(err error) bool {
	_, ok := errors.AsType[*store.UnfinishedError](err)
	return ok
}

// refusedFile says why a file was not attached or removed.
func refusedFile(err error) string {
	var tooLong *http.MaxBytesError
	switch {
	case errors.As(err, &tooLong):
		return store.ErrAttachedTooLarge.Error()
	case errors.Is(err, store.ErrAttachedChanged):
		return "the attached file changed since this page was drawn. Check it, then try again"
	case errors.Is(err, store.ErrAttachedName), errors.Is(err, store.ErrAttachedType),
		errors.Is(err, store.ErrAttachedEmpty), errors.Is(err, store.ErrAttachedTooLarge):
		return err.Error()
	case errors.Is(err, store.ErrNotDurable):
		return store.ErrNotDurable.Error()
	}
	return "rolecall could not change the file in this Workspace"
}

// attach is POST /files/attach?app=&document=&was=: it keeps a copy of the one file sent,
// in place of the one there.
func (a *app) attach(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		query := q.URL.Query()
		say := func(message string) { draw(w, t, "feedback", feedback{Message: message}) }
		r, ok := a.chosen(query.Get(paramApp))
		if !ok {
			say(gone)
			return
		}
		document := query.Get("document")
		slot, err := store.ApplicationSlot(r.Folder, document)
		if err != nil {
			say(gone)
			return
		}
		filename, part, err := uploadedFile(q)
		id := a.id(r.Folder)
		done := documentLabels[document] + " attached"
		if query.Get("was") != "" {
			done = documentLabels[document] + " replaced"
		}
		// The write and its Undo are recorded together, so another tab's change in between
		// cannot leave the button naming the wrong one.
		var undo *undoAction
		if err == nil {
			undo = a.undoLog.change(func() (string, undoFunc) {
				if _, err = a.session.Attach(slot, filename, part, query.Get("was")); err != nil && !unfinished(err) {
					return "", nil
				}
				return name(id, r) + " · " + done, a.undoFile(id)
			})
		}
		if unfinished(err) {
			done += " · " + err.Error()
		} else if err != nil {
			if errors.Is(err, store.ErrAttachedChanged) {
				a.changedNow(id)
			}
			say(name(id, r) + " · Not attached: " + refusedFile(err) + ".")
			return
		}
		a.changedNow(id)
		draw(w, t, "feedback", feedback{Message: done, Undo: undo})
	}
}

// undoFile takes back the Session's last change, an attached file's.
func (a *app) undoFile(id string) undoFunc {
	var moved error
	return func() (string, error) {
		// The Session forgets a change it could not undo, so it is not asked twice.
		if moved != nil {
			return "", moved
		}
		res, err := a.session.Undo()
		if unfinished(err) {
			a.changedNow(id)
			return "", err
		}
		if err != nil {
			return "", errors.New("rolecall could not put the file back")
		}
		for _, u := range res.Items {
			if u.Changed || u.Gone {
				moved = errors.New("the file changed since, so it was left as it is")
				return "", moved
			}
		}
		a.changedNow(id)
		return "", nil
	}
}

type removeView struct {
	Title, Text, Action string
	Actions             dialogActions
}

// removing is the question, or false when there is nothing to remove.
func (a *app) removing(q *http.Request) (removeView, store.Application, store.Slot, bool) {
	query := q.URL.Query()
	r, ok := a.chosen(query.Get(paramApp))
	if !ok {
		return removeView{}, r, store.Slot{}, false
	}
	document := query.Get("document")
	slot, err := store.ApplicationSlot(r.Folder, document)
	if err != nil {
		return removeView{}, r, slot, false
	}
	label := documentLabels[document]
	text := "This file will be detached from " + r.CompanyLabel() + "."
	if held, err := a.workspace.Attached(slot); err == nil && held != nil {
		text = held.Name + " will be detached from " + r.CompanyLabel() + "."
	}
	return removeView{Title: "Remove " + strings.ToLower(label) + "?", Text: text + " Your original file stays on this device.",
		Action:  a.dialogHref("/files/remove", a.id(r.Folder), "document", document, "was", query.Get("was")),
		Actions: dialogActions{Commit: "Remove file"}}, r, slot, true
}

// removeDialog asks before a file goes: GET /files/remove?app=&document=&was=.
func (a *app) removeDialog(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		v, _, _, ok := a.removing(q)
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		draw(w, t, "record-remove", v)
	}
}

// removeFile is POST /files/remove: it deletes the Workspace's copy.
func (a *app) removeFile(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		v, r, slot, ok := a.removing(q)
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		id := a.id(r.Folder)
		done := documentLabels[slot.Document()] + " removed"
		// The write and its Undo are recorded together, as a move's are (undo.go).
		var err error
		undo := a.undoLog.change(func() (string, undoFunc) {
			if err = a.session.RemoveAttached(slot, q.URL.Query().Get("was")); err != nil && !unfinished(err) {
				if errors.Is(err, store.ErrAttachedChanged) || errors.Is(err, os.ErrNotExist) {
					err = store.ErrAttachedChanged
					a.changedNow(id)
				}
				return "", nil
			}
			return name(id, r) + " · " + done, a.undoFile(id)
		})
		if unfinished(err) {
			done += " · " + err.Error()
		} else if err != nil {
			v.Actions.Error = "Not removed: " + refusedFile(err) + "."
			draw(w, t, "record-remove", v)
			return
		}
		a.changedNow(id)
		draw(w, t, "feedback", feedback{Message: done, Undo: undo})
	}
}

type fileRow struct {
	Label, State, History, Word string
	File                        fileLink
}

type allFilesView struct {
	Title                        string
	DownloadAll                  string
	Inputs, Documents, PDFs, Old []fileRow
}

// allFiles lists every file of the record: GET /files/all?app=.
func (a *app) allFiles(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		r, ok := a.chosen(q.URL.Query().Get(paramApp))
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		id := a.id(r.Folder)
		v := allFilesView{Title: "Files · " + r.CompanyLabel()}
		history := func(name string) string {
			if !a.workspace.Imported() {
				return ""
			}
			return a.dialogHref("/files/history", id, "name", name)
		}
		if a.hasHost() && len(r.PDFs) > 0 {
			v.DownloadAll = a.dialogHref(downloadAllPath, id)
		}
		markdown := func(label, name, state, missing string) fileRow {
			// A file that is not written yet still opens in the Editor: writing it is the
			// normal next step.
			open := a.openHref(id, editKindPage, name, "", 0)
			text, problem := a.readingText(r.Folder, name)
			if problem == "" && strings.TrimSpace(string(text)) == "" {
				return fileRow{Label: label, History: history(name), State: missing, File: fileLink{Open: open}}
			}
			return fileRow{Label: label, History: history(name), State: state, File: fileLink{Read: a.dialogHref("/files/read", id, "name", name), Open: open}}
		}
		for _, name := range []string{fileJD, fileFit, fileGaps} {
			v.Inputs = append(v.Inputs, markdown(name, name, "Ready", "Missing"))
		}
		for _, document := range []string{store.AttachedResume, store.AttachedCoverLetter} {
			needed := document == store.AttachedResume || !r.ResumeOnly
			missing := "Not written"
			if !needed {
				missing = "Not needed · Resume only"
			}
			name := documentFiles[document]
			row := markdown(documentLabels[document], name, "Written", missing)
			if row.File.Read != "" {
				row.Word = a.dialogHref(wordExportPath, id, fieldName, name)
			}
			v.Documents = append(v.Documents, row)
			pdfReady := r.ResumePDFReady()
			if document == store.AttachedCoverLetter {
				pdfReady = r.CoverLetterPDFReady()
			}
			if needed && !pdfReady && len(r.BuiltPDFs(document)) == 0 {
				v.PDFs = append(v.PDFs, fileRow{Label: documentLabels[document] + " PDF", State: "Not built yet. Your AI client builds it."})
			}
		}
		for _, pdf := range r.PDFs {
			v.PDFs = append(v.PDFs, fileRow{Label: pdf, History: history("out/" + pdf), File: a.pdfLink(id, pdf)})
		}
		if sent := a.sentCopy(r); sent != nil {
			for _, f := range sent.Files {
				v.Old = append(v.Old, fileRow{Label: strings.TrimPrefix(f.Path, "sent/"), File: a.sentLink(id, f)})
			}
		}
		names, err := a.workspace.VersionedFiles(r.Folder)
		if err != nil {
			http.Error(w, cannotDraw, http.StatusInternalServerError)
			return
		}
		for _, name := range names {
			switch name {
			case "prep.md", "follow-up.md", "answers.md":
				v.Documents = append(v.Documents, markdown(name, name, "Written", "Missing"))
			default:
				if strings.HasPrefix(name, "attached/") {
					v.Documents = append(v.Documents, fileRow{Label: historyLabel(name), History: history(name)})
				}
				if pdf, ok := strings.CutPrefix(name, "out/"); ok && !slices.Contains(r.PDFs, pdf) {
					v.PDFs = append(v.PDFs, fileRow{Label: pdf, State: "Missing", History: history(name)})
				}
			}
		}
		draw(w, t, "record-inventory", v)
	}
}

type readerView struct {
	Title string
	Doc   document
	Plain string // a text file, shown as it is
}

// readFile shows one file's text: GET /files/read?app= with name= for a Markdown file of
// the folder, document= for an attached file, or sent= for one in sent/.
func (a *app) readFile(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		query := q.URL.Query()
		r, ok := a.chosen(query.Get(paramApp))
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		var (
			title string
			text  []byte
			err   = os.ErrNotExist
		)
		switch file, sentFile, document := query.Get("name"), query.Get("sent"), query.Get("document"); {
		case slices.Contains(markdownFiles, file):
			title = file
			text, err = a.workspace.ReadText(r.Folder, file)
		case document != "":
			slot, slotErr := store.ApplicationSlot(r.Folder, document)
			if slotErr != nil {
				break
			}
			var held *store.Attached
			if held, err = a.workspace.Attached(slot); err != nil || held == nil || !readable(held.Name) {
				err = os.ErrNotExist
				break
			}
			if text, held, err = a.workspace.ReadAttachedText(slot); err == nil {
				title = held.Name
			}
		case sentFile != "":
			sent := a.sentCopy(r)
			if sent != nil && readable(sentFile) && slices.ContainsFunc(sent.Files, func(f store.SentFile) bool { return f.Path == sentFile }) {
				title = path.Base(sentFile)
				text, err = a.workspace.ReadText(r.Folder, sentFile)
			}
		}
		v := readerView{Title: title}
		switch {
		case errors.Is(err, store.ErrTextTooLarge):
			v = readerView{Title: "Too large", Doc: document{Empty: "This file is too large to show here. Download it instead."}}
		case err != nil:
			http.Error(w, gone, http.StatusNotFound)
			return
		case strings.EqualFold(filepath.Ext(title), ".txt"):
			v.Plain = string(text)
		default:
			v.Doc = document{HTML: prose(text)}
		}
		draw(w, t, "record-read", v)
	}
}
