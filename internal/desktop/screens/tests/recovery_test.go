package screens_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestRecoveryBrowserAttempt(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	const chosen = "%PDF-1.7\nchosen\n%%EOF"
	put(t, filepath.Join(folder, "attached/resume/Selected.pdf"), chosen)
	put(t, filepath.Join(folder, "out/Cover Letter.pdf"), "%PDF-1.7\nletter\n%%EOF")
	ws := openProduction(t, root)
	packet, err := ws.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare", AttachedResume: true})
	if err != nil {
		t.Fatal(err)
	}
	approve := store.SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: testenv.ReviewedForm(t, ws, folder)}
	if _, err = ws.BrowserSubmission(folder, approve); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	put(t, packet.Resume, "damaged")
	if err = ws.Backup(backup); err == nil {
		t.Fatal("accepted damaged upload awaiting confirmation")
	}
	put(t, packet.Resume, chosen)
	if err = ws.Backup(backup); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err = store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	restored := openProduction(t, dest)
	folder = filepath.Join(dest, "jobs", restartID)
	desktop := signedInMover(t, startWithStore(t, restored), dest)
	says(t, desktop.get("/leads?app=SWE%2Ffern"), "Check the submission with your AI client")
	call := restartClient(t, openProduction(t, dest))
	status := eventOutput[store.Submission](t, call("browser_submission", map[string]any{"id": restartID, "action": "status"}).StructuredContent)
	if status.State != store.SubmissionVerify || status.Attempt != packet.Attempt {
		t.Fatal(status)
	}
	if _, err = restored.BrowserSubmission(folder, approve); !errors.Is(err, store.ErrSubmission) {
		t.Fatal("replayed approval", err)
	}
	call("browser_submission", map[string]any{"id": restartID, "action": "confirm", "attempt": packet.Attempt, "confirmed": true, "receipt": "Synthetic receipt"})
	if got := restartFile(t, folder, "sent/out/Resume.pdf"); got != chosen {
		t.Fatal(got)
	}
}

func TestRecoveryInterruptedDocument(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	ws := openProduction(t, root)
	restartClient(t, ws)("update_application", map[string]any{"id": restartID, "fields": map[string]any{"cover_letter_requirement": "omitted"}})
	if err := ws.WriteDocument(folder, "resume.md", []byte("original")); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.PublishPDF(folder, "Resume.pdf", []byte("original PDF")); err != nil {
		t.Fatal(err)
	}
	if err := ws.RecordSent(folder); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Fail both the acknowledgement after rename and the first startup reconciliation.
	if _, err = db.Exec("CREATE TRIGGER interrupt BEFORE UPDATE ON document_versions BEGIN SELECT RAISE(ABORT,'interrupted'); END"); err != nil {
		t.Fatal(err)
	}
	if err = ws.WriteDocument(folder, "resume.md", []byte("revised")); err == nil {
		t.Fatal("write not interrupted")
	}
	if opened, err := store.OpenWorkspace(root); err == nil {
		opened.Close()
		t.Fatal("opened despite interrupted recovery")
	}
	if _, err = db.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}
	recovered := openProduction(t, root)
	if err = recovered.WriteDocument(folder, "resume.md", []byte("revised")); err != nil {
		t.Fatal(err)
	}
	a, err := recovered.Rescan(folder)
	if err != nil || !a.ResumeOutOfDate || a.Documents == store.DocsReady {
		t.Fatal("obsolete PDF after retry", err)
	}
	if restartFile(t, folder, "sent/out/Resume.pdf") != "original PDF" || restartFile(t, folder, "sent/resume.md") != "original" {
		t.Fatal("changed submitted files")
	}
	history, err := recovered.DocumentHistory(folder, "resume.md")
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
	for i, want := range []string{"revised", "original"} {
		data, err := recovered.ReadDocumentVersion(folder, "resume.md", history[i].ID)
		if err != nil || string(data) != want {
			t.Fatal(string(data), err)
		}
	}
}

func TestRecoveryPopulatedWorkspace(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	put(t, filepath.Join(root, "profile/master-profile.md"), "## Experience\nBuilt bridges\n")
	ws := openProduction(t, root)
	owner := signedInMover(t, startWithStore(t, ws), root)
	says(t, owner.post("/profile/section?section=Experience", url.Values{"was": {editorWas(t, owner.get("/profile?section=Experience&edit=1"))}, "text": {"Designed bridges"}}), "Experience saved")
	call := restartClient(t, openProduction(t, root))
	write := func(text string) {
		call("write_document", map[string]any{"id": restartID, "kind": "resume", "markdown": text})
	}
	write("Sent draft")
	const selected = "%PDF-1.7\nselected\n%%EOF"
	const attachment = "attached/resume/Selected.pdf"
	put(t, filepath.Join(folder, attachment), selected)
	if _, err := ws.Move(folder, store.StatusApplied, time.Now()); err != nil {
		t.Fatal(err)
	}
	write("Later draft")
	event := eventOutput[store.ApplicationEvent](t, call("save_application_event", map[string]any{"id": restartID, "event": map[string]any{"kind": "interview", "title": "Initial round"}}).StructuredContent)
	call("save_application_event", map[string]any{"id": restartID, "event_id": event.ID, "revision": event.Revision, "event": map[string]any{"kind": "interview", "title": "Revised round"}})
	versions, err := ws.DocumentHistory(folder, "resume.md")
	if err != nil || len(versions) != 2 {
		t.Fatal(versions, err)
	}
	verify := func(workspace string) map[string]string {
		t.Helper()
		s := openProduction(t, workspace)
		desktop := signedInMover(t, startWithStore(t, s), workspace)
		says(t, desktop.get("/profile?view=document"), "Designed bridges", "Built bridges")
		says(t, desktop.get("/applications?app=SWE%2Ffern"), "Revised round")
		says(t, desktop.get("/record/event?app=SWE%2Ffern&event="+strconv.FormatInt(event.ID, 10)), "Initial round", "Revised round")
		client := restartClient(t, openProduction(t, workspace))
		history := eventOutput[struct {
			Versions []store.DocumentVersion
			Text     string
		}](t, client("document_history", map[string]any{"id": restartID, "file": "resume", "version": versions[1].ID}).StructuredContent)
		if !reflect.DeepEqual(history.Versions, versions) || history.Text != "Sent draft\n" {
			t.Fatal(history)
		}
		events := eventOutput[struct{ Events []store.ApplicationEvent }](t, client("list_application_events", map[string]any{"id": restartID}).StructuredContent).Events
		if len(events) != 1 || events[0].Title != "Revised round" || len(events[0].History) != 1 || events[0].History[0].Title != "Initial round" {
			t.Fatal(events)
		}
		browser := signed{desktop.run, desktop.cookie}
		entries := readPortableDownload(t, browser, browser.get("/settings?page=backup-and-export", ""))
		for name, want := range map[string]string{attachment: selected, "sent/" + attachment: selected, "resume.md": "Later draft\n", "sent/resume.md": "Sent draft\n"} {
			path := "jobs/" + restartID + "/" + name
			if restartFile(t, workspace, path) != want || entries["documents/"+path] != want {
				t.Fatal(path)
			}
		}
		var apps []struct {
			Folder, Status string
			Events         []store.ApplicationEvent
		}
		if err := json.Unmarshal([]byte(entries["applications.json"]), &apps); err != nil || len(apps) != 1 || apps[0].Folder != "jobs/"+restartID || apps[0].Status != "Applied" || !reflect.DeepEqual(apps[0].Events, events) {
			t.Fatal(apps, err)
		}
		for name, data := range entries {
			if strings.Contains(data, root) || strings.Contains(data, workspace) {
				t.Fatal("absolute reference in", name)
			}
		}
		return entries
	}
	before := verify(root)
	backup := filepath.Join(t.TempDir(), "backup")
	if err = ws.Backup(backup); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err = store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(before, verify(dest)) {
		t.Fatal("portable contents changed after restore")
	}
}

// Earlier Rolecalls renamed the staged folder to sent/, so a crash can leave it published while the attempt still needs confirmation.
func TestRecoveryPublishedBrowserAttempt(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	const resume, letter = "%PDF-1.7\nchosen\n%%EOF", "%PDF-1.7\nletter\n%%EOF"
	put(t, filepath.Join(folder, "out/Resume.pdf"), resume)
	put(t, filepath.Join(folder, "out/Cover Letter.pdf"), letter)
	ws := openProduction(t, root)
	packet, err := ws.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ws.BrowserSubmission(folder, store.SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: testenv.ReviewedForm(t, ws, folder)}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Every release that renamed the folder listed each PDF with its size.
	manifest := fmt.Sprintf("schema: 1\nat: 2026-09-25T00:30:00Z\napplication_id: \"Synthetic receipt\"\nfiles:\n"+
		"  - {path: \"out/Resume.pdf\", bytes: %d}\n  - {path: \"out/Cover Letter.pdf\", bytes: %d}\n", len(resume), len(letter))
	put(t, filepath.Join(folder, ".submission-"+packet.Attempt, "manifest.yml"), manifest)
	pin := sha256.Sum256([]byte(manifest))
	if _, err = db.Exec("UPDATE browser_submissions SET manifest=?", pin[:]); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(folder, ".submission-"+packet.Attempt), filepath.Join(folder, "sent")); err != nil {
		t.Fatal(err)
	}
	confirm := store.SubmissionRequest{Action: "confirm", Attempt: packet.Attempt, Confirmed: true, Receipt: "Synthetic receipt"}
	backup := filepath.Join(t.TempDir(), "backup")
	if err = ws.Backup(backup); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err = store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	recovered := openProduction(t, dest)
	folder = filepath.Join(dest, "jobs", restartID)
	if _, err = recovered.BrowserSubmission(folder, confirm); err != nil {
		t.Fatal(err)
	}
	if _, err = recovered.BrowserSubmission(folder, confirm); !errors.Is(err, store.ErrSubmission) {
		t.Fatal("replayed confirmation", err)
	}
	a, err := recovered.Rescan(folder)
	if err != nil || a.Status != store.StatusApplied || len(a.StatusLog) != 2 || restartFile(t, folder, "sent/out/Resume.pdf") != resume || restartFile(t, folder, "sent/manifest.yml") != manifest {
		t.Fatal("expected one Applied entry and unchanged submitted files", err)
	}
}
