package mcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const browserPDF = "%PDF-1.7\nSynthetic resume\n%%EOF"

func browserWorkspace(t *testing.T) (*store.Store, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs/SWE/fern")
	if err := os.MkdirAll(filepath.Join(folder, "out"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"Resume.pdf": browserPDF, "Cover Letter.pdf": "%PDF-1.4\nLetter\n%%EOF", "extra.pdf": "private"} {
		if err := os.WriteFile(filepath.Join(folder, "out", name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, s)
	t.Cleanup(func() { _ = s.Close() })
	return s, folder
}
func TestBrowserSubmission(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	session := connect(t, mcp.Tools(s, defaultDays))
	args := map[string]any{"id": "SWE/fern", "action": "prepare"}
	run := func(action string, success bool) map[string]any {
		t.Helper()
		args["action"] = action
		result := callTool(t, session, "browser_submission", args)
		if result.IsError == success {
			t.Fatalf("%s: %s", action, errorText(t, result))
		}
		if !success {
			return nil
		}
		return result.StructuredContent.(map[string]any)
	}
	packet := run("prepare", true)
	args["attempt"] = packet["attempt"]
	data, err := os.ReadFile(packet["resume"].(string))
	if err != nil || string(data) != browserPDF {
		t.Fatal("wrong upload", err)
	}
	run("approve", false)
	run("cancel", true)
	args["approved"] = true
	run("approve", false)
	delete(args, "attempt")
	delete(args, "approved")
	packet = run("prepare", true)
	args["attempt"] = packet["attempt"]
	args["approved"] = true
	run("approve", false)
	args["form_revision"] = testenv.ReviewedForm(t, s, folder)
	run("approve", true)
	delete(args, "approved")
	delete(args, "form_revision")
	run("approve", false)
	run("prepare", false)
	run("cancel", false)
	run("confirm", false)
	a, err := s.Rescan(folder)
	if err != nil || !a.Unsent() || a.HasSent {
		t.Fatal("unconfirmed submission recorded", err)
	}
	if err := os.WriteFile(filepath.Join(folder, "out/Resume.pdf"), []byte("new draft"), 0600); err != nil {
		t.Fatal(err)
	}
	args["confirmed"] = true
	args["receipt"] = "SIM-42"
	run("confirm", true)
	run("confirm", false)
	a, err = s.Rescan(folder)
	if err != nil || a.Status != store.StatusApplied {
		t.Fatal("missing Applied", err)
	}
	data, err = os.ReadFile(filepath.Join(folder, "sent/out/Resume.pdf"))
	if err != nil || string(data) != browserPDF {
		t.Fatal("wrong sent bytes", err)
	}
	data, err = os.ReadFile(filepath.Join(folder, "sent/manifest.yml"))
	if err != nil || !strings.Contains(string(data), "SIM-42") || strings.Contains(string(data), "extra.pdf") {
		t.Fatal("wrong manifest", err)
	}
}

func TestBrowserSubmissionTimeout(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	packet, err := s.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	approve := store.SubmissionRequest{Attempt: packet.Attempt, Action: "approve", Approved: true, FormRevision: testenv.ReviewedForm(t, s, folder)}
	if _, err = s.BrowserSubmission(folder, approve); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenWorkspace(s.Root())
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, reopened)
	defer reopened.Close()
	session := connect(t, mcp.Tools(reopened, defaultDays))
	got := callTool(t, session, "get_application", map[string]any{"id": "SWE/fern"}).StructuredContent.(map[string]any)
	if got["submission_state"] != "verify" {
		t.Error("timeout not flagged")
	}
	if _, err = reopened.Move(folder, store.StatusApplied, time.Now()); err == nil {
		t.Fatal("manual move bypassed reconciliation")
	}
	if _, err = reopened.BrowserSubmission(folder, approve); err == nil {
		t.Fatal("duplicate approval")
	}
	reconcile := store.SubmissionRequest{Action: "not_received", Attempt: packet.Attempt}
	if _, err = reopened.BrowserSubmission(folder, reconcile); err == nil {
		t.Fatal("unverified retry")
	}
	reconcile.Confirmed = true
	if _, err = reopened.BrowserSubmission(folder, reconcile); err != nil {
		t.Fatal(err)
	}
	next, err := reopened.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare"})
	if err != nil || next.Attempt == packet.Attempt {
		t.Fatal("expected fresh attempt", err)
	}
	if _, err = reopened.BrowserSubmission(folder, approve); err == nil {
		t.Fatal("replayed approval")
	}
	if _, err = reopened.BrowserSubmission(folder, store.SubmissionRequest{Action: "cancel", Attempt: next.Attempt}); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.Move(folder, store.StatusApplied, time.Now()); err != nil {
		t.Fatal("manual submission failed", err)
	}
}

func TestBrowserSubmissionRejectsUnexpectedFiles(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	packet, err := s.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	revision := testenv.ReviewedForm(t, s, folder)
	if err = os.WriteFile(filepath.Join(filepath.Dir(packet.Resume), "private.pdf"), []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.BrowserSubmission(folder, store.SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: revision}); err == nil {
		t.Fatal("accepted an unreviewed file")
	}
}

func TestBrowserSubmissionNeedsFreshResumeAfterRevision(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	session := connect(t, mcp.Tools(s, defaultDays))
	const id = "SWE/fern"
	pdf := filepath.Join(folder, "out", "Resume.pdf")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(pdf, old, old); err != nil {
		t.Fatal(err)
	}
	result := callTool(t, session, "write_document", map[string]any{"id": id, "kind": "resume", "markdown": "## Revised Resume\n"})
	if result.IsError {
		t.Fatal(errorText(t, result))
	}
	args := map[string]any{"id": id, "action": "prepare"}
	if !callTool(t, session, "browser_submission", args).IsError {
		t.Fatal("staged a PDF from before the revision")
	}
	const fresh = "%PDF-1.7\nRevised resume\n%%EOF"
	if _, err := s.PublishPDF(folder, "Resume.pdf", []byte(fresh)); err != nil {
		t.Fatal(err)
	}
	result = callTool(t, session, "browser_submission", args)
	if result.IsError {
		t.Fatal(errorText(t, result))
	}
	data, err := os.ReadFile(result.StructuredContent.(map[string]any)["resume"].(string))
	if err != nil || string(data) != fresh {
		t.Fatalf("wrong revised upload: %v", err)
	}
}

// The Owner sent a prepared form that took only a resume.
func TestBrowserSubmissionOwnerSubmitted(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	session := connect(t, mcp.Tools(s, defaultDays))
	const id = "SWE/fern"
	packet := callTool(t, session, "browser_submission", map[string]any{"id": id, "action": "prepare"}).StructuredContent.(map[string]any)
	args := map[string]any{"id": id, "action": "owner_submitted", "attempt": packet["attempt"], "sent": []string{"resume"}}
	if !callTool(t, session, "browser_submission", args).IsError {
		t.Fatal("recorded without the Owner's word")
	}
	args["confirmed"] = true
	for range 2 {
		result := callTool(t, session, "browser_submission", args)
		if result.IsError {
			t.Fatal(errorText(t, result))
		}
		if got := result.StructuredContent.(map[string]any)["state"]; got != "applied" {
			t.Fatalf("state = %v", got)
		}
	}
	a, err := s.Rescan(folder)
	if err != nil || a.Status != store.StatusApplied {
		t.Fatalf("Status = %s, %v", a.Status, err)
	}
	files, err := os.ReadDir(filepath.Join(folder, "sent/out"))
	if err != nil || len(files) != 1 {
		t.Fatalf("sent/out holds %v, %v", files, err)
	}
	data, err := os.ReadFile(filepath.Join(folder, "sent/out", files[0].Name()))
	if err != nil || string(data) != browserPDF {
		t.Fatalf("wrong sent bytes: %v", err)
	}
}

// Whatever goes wrong, the client is told not to submit the form again.
func TestBrowserSubmissionOwnerSubmittedErrorForbidsResubmitting(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	session := connect(t, mcp.Tools(s, defaultDays))
	packet, err := s.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(packet.Letter, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	for why, id := range map[string]string{"damaged file": "SWE/fern", "unknown Application": "SWE/none"} {
		result := callTool(t, session, "browser_submission", map[string]any{
			"id": id, "action": "owner_submitted", "attempt": packet.Attempt, "confirmed": true, "sent": []string{"resume"}})
		if !result.IsError || !strings.Contains(errorText(t, result), "do not approve or submit it again") {
			t.Errorf("%s: %s", why, errorText(t, result))
		}
	}
}

// The client is given the name of a changed sent copy that was kept, to tell the Owner.
func TestBrowserSubmissionNamesTheCopySetAside(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	const kept = "sent.unfinished-2026-10-01"
	if err := os.Mkdir(filepath.Join(folder, kept), 0o700); err != nil {
		t.Fatal(err)
	}
	result := callTool(t, connect(t, mcp.Tools(s, defaultDays)), "browser_submission", map[string]any{"id": "SWE/fern", "action": "status"})
	if result.IsError {
		t.Fatal(errorText(t, result))
	}
	if got := result.StructuredContent.(map[string]any)["set_aside"]; got != kept {
		t.Errorf("set_aside = %v, want %s", got, kept)
	}
}
