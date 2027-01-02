package screens_test

import (
	"database/sql"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func managedWorkspace(t *testing.T) (*store.Store, string) {
	t.Helper()
	root := restartWorkspace(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, filepath.Join(root, "jobs", restartID)
}

func TestManagedDraft(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	writer := s.KeepingPrevious(nil)
	for _, text := range []string{"first", "second", "third"} {
		if err := writer.WriteDocument(folder, "resume.md", []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	versions, err := s.DocumentHistory(folder, "resume.md")
	if err != nil || len(versions) != 3 || versions[0].Actor != "Harness" {
		t.Fatal(versions, err)
	}
	if err = s.RestoreDocument(folder, "resume.md", versions[2].ID, versions[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := restartFile(t, folder, "resume.md"); got != "first" {
		t.Fatal(got)
	}
	versions, err = s.DocumentHistory(folder, "resume.md")
	if err != nil || len(versions) != 4 || versions[0].Actor != "Owner" {
		t.Fatal(versions, err)
	}
	if err = os.WriteFile(filepath.Join(folder, "resume.md"), []byte("editor"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.RestoreDocument(folder, "resume.md", versions[1].ID, versions[0].ID); err == nil {
		t.Fatal("overwrote editor")
	}
}

func TestManagedRegeneration(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	restartClient(t, s)("update_application", map[string]any{"id": restartID, "fields": map[string]any{"cover_letter_requirement": "omitted"}})
	const pdf = "Ada Resume.pdf"
	for _, v := range []string{"old", "new"} {
		if err := s.WriteDocument(folder, "resume.md", []byte(v)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PublishPDF(folder, pdf, []byte("PDF "+v)); err != nil {
			t.Fatal(err)
		}
		if v == "old" {
			if err := s.RecordSent(folder); err != nil {
				t.Fatal(err)
			}
		}
	}
	s = migratedStore(t, s.Root())
	versions, err := s.DocumentHistory(folder, "out/"+pdf)
	if err != nil || len(versions) != 2 {
		t.Fatal(versions, err)
	}
	if err = s.RestoreDocument(folder, "out/"+pdf, versions[1].ID, versions[0].ID); err != nil {
		t.Fatal(err)
	}
	a, err := s.Rescan(folder)
	if err != nil || !a.ResumeOutOfDate || a.Documents == store.DocsReady {
		t.Fatal("restored old export counted as fresh", err)
	}
	writeFile(t, filepath.Join(folder, "attached/resume/manual.pdf"), "%PDF-1.4\n%%EOF\n")
	a, err = s.Rescan(folder)
	if err != nil || !a.ResumeOutOfDate || !a.ResumeAttachedPDF || a.Documents != store.DocsReady {
		t.Fatal("valid manual Resume should satisfy readiness despite stale export", err)
	}
	if _, err = s.DocumentHistory(folder, "sent/out/"+pdf); err == nil {
		t.Fatal("accepted sent path")
	}
	for name, want := range map[string]string{"sent/out/" + pdf: "PDF old", "sent/resume.md": "old", "out/" + pdf: "PDF old", "resume.md": "new"} {
		if got := restartFile(t, folder, name); got != want {
			t.Fatal(name, got)
		}
	}
}

func TestManagedInterrupt(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	db, err := sql.Open("sqlite", filepath.Join(s.Root(), "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Interrupt after the atomic rename and before the SQLite acknowledgement.
	if _, err = db.Exec("CREATE TRIGGER interrupt BEFORE UPDATE ON document_versions BEGIN SELECT RAISE(ABORT,'interrupted'); END"); err != nil {
		t.Fatal(err)
	}
	if err = s.WriteDocument(folder, "resume.md", []byte("complete")); err == nil {
		t.Fatal("expected interruption")
	}
	if _, err = db.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}
	s = migratedStore(t, s.Root())
	history, err := s.DocumentHistory(folder, "resume.md")
	if err != nil || len(history) != 1 || history[0].Actor != "Owner" {
		t.Fatal(history, err)
	}
	// Refuse a write before the rename, leaving no phantom version.
	put(t, filepath.Join(folder, ".previous"), "blocked")
	if err = s.KeepingPrevious(nil).WriteDocument(folder, "resume.md", []byte("partial")); err == nil {
		t.Fatal("expected refusal")
	}
	history, err = migratedStore(t, s.Root()).DocumentHistory(folder, "resume.md")
	if err != nil || len(history) != 1 || restartFile(t, folder, "resume.md") != "complete" {
		t.Fatal(history, err)
	}
}

func TestManagedImport(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	writeFile(t, filepath.Join(folder, ".previous/gaps.md"), "earliest")
	put(t, filepath.Join(folder, "gaps.md"), "original")
	importWorkspace(t, root)
	put(t, filepath.Join(folder, "gaps.md"), "editor")
	s := migratedStore(t, root)
	h, err := s.DocumentHistory(folder, "gaps.md")
	if err != nil || len(h) != 3 {
		t.Fatal(h, err)
	}
	for i, want := range []string{"editor", "original", "earliest"} {
		b, err := s.ReadDocumentVersion(folder, "gaps.md", h[i].ID)
		if err != nil || string(b) != want {
			t.Fatal(string(b), err)
		}
	}
}

func TestManagedDesktopMCP(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	call := restartClient(t, s)
	for _, text := range []string{"first", "latest"} {
		call("write_document", map[string]any{"id": restartID, "kind": "resume", "markdown": text})
	}
	result := call("document_history", map[string]any{"id": restartID, "file": "resume", "version": 1})
	if got := result.Content[0].(*sdk.TextContent).Text; !strings.Contains(got, "first") || !strings.Contains(got, "Harness") {
		t.Fatal(got)
	}
	editor := new(recordingEditor)
	m := signedInMover(t, startWithStore(t, migratedStore(t, s.Root()), screens.WithExternal(editor.external())), s.Root())
	all := m.get("/files/all?app=SWE%2Ffern")
	history := m.get(strings.TrimPrefix(address(t, all, "hx-get", "history?app=SWE%2Ffern&name=resume.md"), m.base))
	says(t, history, "Harness", "Compare")
	compare := m.get(strings.TrimPrefix(address(t, history, "hx-get", "version=1"), m.base))
	says(t, compare, "first", "latest", "Restore", "Download", "First difference on line 1")
	downloads := addresses(compare, "href", "/files/version")
	if len(downloads) != 2 || m.get(strings.TrimPrefix(downloads[1], m.base)) != "first\n" {
		t.Fatal(downloads)
	}
	actions := addresses(compare, "hx-post", "/files/open-version")
	if len(actions) != 4 {
		t.Fatal(actions)
	}
	for _, action := range actions[2:] {
		says(t, m.post(strings.TrimPrefix(action, m.base), nil), "Opened a copy")
	}
	if len(editor.started) != 2 {
		t.Fatal(editor.started)
	}
	args := editor.started[0].Args
	copyPath := args[len(args)-1]
	if filepath.Base(copyPath) != "resume.md" || restartFile(t, filepath.Dir(copyPath), "resume.md") != "first\n" {
		t.Fatal(copyPath)
	}
	put(t, copyPath, "external change")

	says(t, m.post(strings.TrimPrefix(address(t, compare, "hx-post", "/files/restore"), m.base), nil), "Restored")
	if got := restartFile(t, folder, "resume.md"); got != "first\n" {
		t.Fatal(got)
	}
}

func TestManagedEditorSaves(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	events := startLiveWithStore(t, s).stream()
	events.next("refresh")
	for _, text := range []string{"editor one", "editor two"} {
		put(t, filepath.Join(folder, "gaps.md"), text)
		events.next("changed")
	}
	versions, err := s.DocumentHistory(folder, "gaps.md")
	if err != nil || len(versions) != 2 {
		t.Fatal(versions, err)
	}
}

func TestManagedMissingDraft(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	if err := s.WriteDocument(folder, "resume.md", []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(folder, "resume.md"), filepath.Join(folder, "moved.md")); err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, s), s.Root())
	history := m.get("/files/history?app=SWE%2Ffern&name=resume.md")
	says(t, history, "Restore as new version")
	says(t, m.post(strings.TrimPrefix(address(t, history, "hx-post", "/files/restore"), m.base), nil), "Restored")
	if got := restartFile(t, folder, "resume.md"); got != "original" {
		t.Fatal(got)
	}
}

func TestManagedInventory(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	if err := s.WriteDocument(folder, "answers.md", []byte("answer")); err != nil {
		t.Fatal(err)
	}
	pdf, err := s.PublishPDF(folder, "Ada Resume.pdf", []byte("export"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(pdf, filepath.Join(folder, "moved.pdf")); err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, s), s.Root())
	all := m.get("/files/all?app=SWE%2Ffern")
	says(t, all, "answers.md", "Ada Resume.pdf")
	history := m.get(strings.TrimPrefix(address(t, all, "hx-get", "out%2FAda+Resume.pdf"), m.base))
	says(t, m.post(strings.TrimPrefix(address(t, history, "hx-post", "/files/restore"), m.base), nil), "Restored")
	if got := restartFile(t, folder, "out/Ada Resume.pdf"); got != "export" {
		t.Fatal(got)
	}
}

func TestManagedRenamedExport(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	for _, name := range []string{"First Resume.pdf", "Second Resume.pdf"} {
		if err := s.WriteDocument(folder, "resume.md", []byte(name)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PublishPDF(folder, name, []byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	a, err := s.Rescan(folder)
	if err != nil || a.ResumeOutOfDate {
		t.Fatal("old filename hides fresh build", err)
	}
}

func TestManagedUpgrade(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	writeFile(t, filepath.Join(folder, ".previous/gaps.md"), "previous")
	put(t, filepath.Join(folder, "gaps.md"), "current")
	importWorkspace(t, root)
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A version-1 database from before Document history (ADR-0018).
	if _, err := db.Exec("DROP TABLE document_versions; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		h, err := migratedStore(t, root).DocumentHistory(folder, "gaps.md")
		if err != nil || len(h) != 2 {
			t.Fatal(h, err)
		}
	}
}

func attachApplicationFile(t *testing.T, s *store.Store, slot store.Slot, name, content string) *store.Attached {
	t.Helper()
	old, err := s.Attached(slot)
	if err != nil {
		t.Fatal(err)
	}
	upload, err := store.ReadUpload(name, strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	_, current, err := s.Attach(slot, upload, old.Version())
	if err != nil {
		t.Fatal(err)
	}
	return current
}

func TestAttachedPDFHistory(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	slot, err := store.ApplicationSlot(folder, store.AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	const first = "%PDF-1.7\nfirst\n%%EOF"
	const second = "%PDF-1.7\nsecond\n%%EOF"
	attachApplicationFile(t, s, slot, "Original.PDF", first)
	if err = s.RecordSent(folder); err != nil {
		t.Fatal(err)
	}
	current := attachApplicationFile(t, s, slot, "Another.pdf", second)
	if _, err = s.RemoveAttached(slot, current.Version()); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openProduction(t, root)
	const name = "attached/resume.pdf"
	m := signedInMover(t, startWithStore(t, s), root)
	all := m.get("/files/all?app=SWE%2Ffern")
	history := m.get(strings.TrimPrefix(address(t, all, "hx-get", "history?app=SWE%2Ffern&name=attached%2Fresume.pdf"), m.base))
	says(t, history, "Restore", "Download")
	if err = s.WriteDocument(folder, name, []byte("invalid")); err == nil {
		t.Fatal("wrote to virtual attachment path")
	}
	versions, err := s.DocumentHistory(folder, name)
	if err != nil || len(versions) != 2 || versions[0].Current {
		t.Fatal(versions, err)
	}
	if err = s.RestoreDocument(folder, name, versions[0].ID, 0); err != nil {
		t.Fatal(err)
	}
	if restartFile(t, folder, "attached/resume/Another.pdf") != second || restartFile(t, folder, "sent/attached/resume/Original.PDF") != first {
		t.Fatal("incorrect restored or sent bytes")
	}
	versions, err = s.DocumentHistory(folder, name)
	if err != nil || len(versions) != 3 || !versions[0].Current {
		t.Fatal(versions, err)
	}
	if err = s.RestoreDocument(folder, name, versions[2].ID, 0); err == nil {
		t.Fatal("stale restore replaced current PDF")
	}
	if err = s.RestoreDocument(folder, name, versions[2].ID, versions[0].ID); err != nil {
		t.Fatal(err)
	}
	if restartFile(t, folder, "attached/resume/Original.PDF") != first {
		t.Fatal("wrong original")
	}
}

func TestAttachedPDFSource(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"upload", "legacy", "upgrade"} {
		t.Run(mode, func(t *testing.T) {
			root := restartWorkspace(t)
			folder := filepath.Join(root, "jobs", restartID)
			draft := filepath.Join(folder, "resume.md")
			put(t, draft, "first")
			const pdf = "%PDF-1.7\nfirst\n%%EOF"
			if mode == "upgrade" {
				ws, err := store.OpenWorkspace(root)
				if err != nil {
					t.Fatal(err)
				}
				if err = ws.Close(); err != nil {
					t.Fatal(err)
				}
				db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("ALTER TABLE document_versions DROP COLUMN attachment_name; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1"); err != nil {
					t.Fatal(err)
				}
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "upload" {
				put(t, filepath.Join(folder, "attached/resume/manual.pdf"), pdf)
			}
			s := openProduction(t, root)
			slot, err := store.ApplicationSlot(folder, store.AttachedResume)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "upload" {
				attachApplicationFile(t, s, slot, "manual.pdf", pdf)
			}
			letter, err := store.ApplicationSlot(folder, store.AttachedCoverLetter)
			if err != nil {
				t.Fatal(err)
			}
			attachApplicationFile(t, s, letter, "Letter.pdf", pdf)
			request := store.SubmissionRequest{Action: "prepare", AttachedResume: true, AttachedLetter: true}
			packet, err := s.BrowserSubmission(folder, request)
			if err != nil {
				t.Fatal(err)
			}
			current, err := s.Attached(slot)
			if err != nil {
				t.Fatal(err)
			}
			put(t, draft, "second")
			if err = os.Chtimes(draft, current.At, current.At); err != nil {
				t.Fatal(err)
			}
			s = openProduction(t, root)
			checkStale := func() {
				t.Helper()
				a, err := s.Rescan(folder)
				if err != nil || !a.ResumeAttachmentOutOfDate || a.Documents == store.DocsReady {
					t.Error("stale PDF marked ready", err)
				}
			}
			checkStale()
			if _, err = s.BrowserSubmission(folder, store.SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: testenv.ReviewedForm(t, s, folder)}); err == nil {
				t.Fatal("approved stale packet")
			}
			if _, err = s.BrowserSubmission(folder, store.SubmissionRequest{Action: "cancel", Attempt: packet.Attempt}); err != nil {
				t.Fatal(err)
			}
			if _, err = s.BrowserSubmission(folder, request); err == nil {
				t.Fatal("prepared stale PDF")
			}
			attachApplicationFile(t, s, slot, "second.pdf", "%PDF-1.7\nsecond\n%%EOF")
			a, err := s.Rescan(folder)
			if err != nil || a.Documents != store.DocsReady {
				t.Fatal("fresh attachment not ready", err)
			}
			versions, err := s.DocumentHistory(folder, "attached/resume.pdf")
			if err != nil || len(versions) != 2 {
				t.Fatal(versions, err)
			}
			if err = s.RestoreDocument(folder, "attached/resume.pdf", versions[1].ID, versions[0].ID); err != nil {
				t.Fatal(err)
			}
			checkStale()
		})
	}
}

func TestImportedStaleLetterStaysStaleAfterRestore(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	letter := filepath.Join(folder, "attached/cover-letter/letter.pdf")
	draft := filepath.Join(folder, "cover-letter.md")
	put(t, letter, "%PDF-1.7\nletter\n%%EOF")
	put(t, draft, "edited")
	at := time.Now().Add(-time.Minute)
	if err := os.Chtimes(letter, at, at); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(draft, at.Add(time.Second), at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	s := openProduction(t, root)
	check := func() {
		t.Helper()
		a, err := s.Rescan(folder)
		if err != nil || a.CoverLetterPDFReady() || !a.CoverLetterAttachmentOutOfDate {
			t.Fatal("old letter counted as ready", err)
		}
	}
	check()
	slot, err := store.ApplicationSlot(folder, store.AttachedCoverLetter)
	if err != nil {
		t.Fatal(err)
	}
	attachApplicationFile(t, s, slot, "new.pdf", "%PDF-1.7\nnew\n%%EOF")
	const name = "attached/cover-letter.pdf"
	versions, err := s.DocumentHistory(folder, name)
	if err != nil || len(versions) != 2 {
		t.Fatal(versions, err)
	}
	if err = s.RestoreDocument(folder, name, versions[1].ID, versions[0].ID); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestAttachedNonPDFHistory(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	slot, err := store.ApplicationSlot(folder, store.AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(folder, "attached/resume/Imported.doc"), "original")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	const name = "attached/resume.pdf"
	history, err := s.DocumentHistory(folder, name)
	if err != nil || len(history) != 1 || history[0].Reason != "Imported" {
		t.Fatal(history, err)
	}
	files := []string{"Imported.doc", "Updated.DOCX", "Later.odt", "Another.rtf", "Notes.txt", "Draft.md", "Final.markdown"}
	content := []string{"original", "docx", "odt", "rtf", "text", "draft", "final text"}
	var current *store.Attached
	for i, file := range files[1:] {
		current = attachApplicationFile(t, s, slot, file, content[i+1])
	}
	if _, err = s.RemoveAttached(slot, current.Version()); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openProduction(t, root)
	history, err = s.DocumentHistory(folder, name)
	if err != nil || len(history) != len(files) || history[0].Current {
		t.Fatal(history, err)
	}
	m := signedInMover(t, startWithStore(t, s), root)
	all := m.get("/files/all?app=SWE%2Ffern")
	page := m.get(strings.TrimPrefix(address(t, all, "hx-get", "history?app=SWE%2Ffern&name=attached%2Fresume.pdf"), m.base))
	says(t, page, "Imported.doc", "Updated.DOCX", "Final.markdown", "final text")
	browser := signed{m.run, m.cookie}
	res, data := browser.fetch(address(t, page, "href", "/files/version"))
	_, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
	if err != nil || params["filename"] != "Final.markdown" || data != "final text" {
		t.Fatal(params, data, err)
	}
	copyPath, err := s.VersionCopy(folder, name, history[0].ID)
	if err != nil || filepath.Base(copyPath) != "Final.markdown" {
		t.Fatal(copyPath, err)
	}
	var expected int64
	for i, v := range history {
		j := len(files) - 1 - i
		if err = s.RestoreDocument(folder, name, v.ID, expected); err != nil {
			t.Fatal(err)
		}
		if got := restartFile(t, folder, "attached/resume/"+files[j]); got != content[j] {
			t.Fatalf("%s restored as %q", files[j], got)
		}
		a, err := s.Rescan(folder)
		if err != nil || a.ResumePDFReady() || a.Documents == store.DocsReady {
			t.Fatalf("%s satisfied PDF readiness or scan failed: %v", files[j], err)
		}
		versions, err := s.DocumentHistory(folder, name)
		if err != nil || len(versions) != len(files)+i+1 || !versions[0].Current {
			t.Fatal(versions, err)
		}
		expected = versions[0].ID
	}
}
