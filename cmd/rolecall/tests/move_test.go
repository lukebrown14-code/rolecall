package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// moveWorkspace is a scratch copy of the fixture Workspace, so a move writes nothing real.
func moveWorkspace(t *testing.T) string {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.CopyFS(ws, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	// Use complete records. The general scanner fixture deliberately contains
	// broken records, unrecognised keys and folders without an Application.
	for _, name := range []string{"orbit", "docs-partial"} {
		rel := filepath.Join("jobs", "SWE", name)
		if err := os.CopyFS(filepath.Join(ws, rel), os.DirFS(filepath.Join("../../../fixtures/workspace", rel))); err != nil {
			t.Fatal(err)
		}
	}
	meta := filepath.Join(ws, "jobs/SWE/docs-partial/meta.yml")
	text := strings.Replace(readFile(t, meta), "legacy_key: \"kept\" # unknown\n", "", 1)
	if err := os.WriteFile(meta, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "jobs/SWE/fern/jd.md"), []byte("Ad"), 0o600); err != nil {
		t.Fatal(err)
	}
	return ws
}

func runMove(t *testing.T, ws string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(buildRolecall(t), append([]string{"move", "--dir", ws}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// buildPDFs puts both built PDFs in folder's out/, making it Ready.
func buildPDFs(t *testing.T, folder string) {
	t.Helper()
	out := filepath.Join(folder, "out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Owner Resume Role.pdf", "Owner Role Cover Letter.pdf"} {
		if err := os.WriteFile(filepath.Join(out, name), []byte("%PDF-1.4\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIMoveToAppliedAppendsStatusAndSavesSent(t *testing.T) {
	ws := moveWorkspace(t)
	folder := filepath.Join(ws, "jobs", "SWE", "fern")
	before := readFile(t, filepath.Join(folder, "meta.yml"))
	buildPDFs(t, folder)
	out, err := runMove(t, ws, "jobs/SWE/fern", "applied")
	if err != nil || out != "Applied: jobs/SWE/fern (sent/ saved)\n" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	s, err := store.Open(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.Rescan(folder)
	if err != nil || a == nil || a.Status != "Applied" || len(a.StatusLog) != 2 {
		t.Fatalf("reopened Application: %+v %v", a, err)
	}
	if readFile(t, filepath.Join(folder, "meta.yml")) != before {
		t.Error("move overwrote original metadata")
	}
	for _, path := range []string{"jd.md", "out/Owner Resume Role.pdf"} {
		if _, err := os.Stat(filepath.Join(folder, "sent", path)); err != nil {
			t.Errorf("sent/%s not saved: %v", path, err)
		}
	}
}

// A not-Ready Application goes to Applied only with --force, as the TUI asks first
// (ADR-0004): without it nothing is written and the message says what is missing.
func TestCLIMoveNotReadyToAppliedNeedsForce(t *testing.T) {
	ws := moveWorkspace(t)
	folder := filepath.Join(ws, "jobs", "SWE", "fern")
	meta := filepath.Join(folder, "meta.yml")
	before := readFile(t, meta)
	out, err := runMove(t, ws, "jobs/SWE/fern", "applied")
	if err == nil || !strings.Contains(out, "not Ready (Resume PDF and Cover Letter PDF not built)") || !strings.Contains(out, "--force") {
		t.Fatalf("out = %q, err = %v; want a refusal naming --force", out, err)
	}
	if readFile(t, meta) != before {
		t.Error("meta.yml changed on a refused move")
	}
	if _, err := os.Lstat(filepath.Join(folder, "sent")); !os.IsNotExist(err) {
		t.Errorf("sent/ made by a refused move: %v", err)
	}
	out, err = runMove(t, ws, "--force", "jobs/SWE/fern", "applied")
	if err != nil || out != "Applied: jobs/SWE/fern (sent/ saved)\n" {
		t.Fatalf("--force: out = %q, err = %v", out, err)
	}
}

func TestCLIMoveAcceptsBareNameAndAbsolutePath(t *testing.T) {
	ws := moveWorkspace(t)
	if out, err := runMove(t, ws, "fern", "Interviewing"); err != nil || out != "Interviewing: jobs/SWE/fern\n" {
		t.Fatalf("bare name: out = %q, err = %v", out, err)
	}
	if out, err := runMove(t, ws, filepath.Join(ws, "jobs", "SWE", "fern"), "OFFER"); err != nil || out != "Offer: jobs/SWE/fern\n" {
		t.Fatalf("absolute: out = %q, err = %v", out, err)
	}
}

func TestCLIMoveToInterviewingCreatesNoSent(t *testing.T) {
	ws := moveWorkspace(t)
	folder := filepath.Join(ws, "jobs", "SWE", "fern")
	out, err := runMove(t, ws, "jobs/SWE/fern", "Interviewing")
	if err != nil || out != "Interviewing: jobs/SWE/fern\n" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(folder, "sent")); !os.IsNotExist(err) {
		t.Errorf("sent/ exists after a move to Interviewing: %v", err)
	}
}

func TestCLIMoveToCurrentStatusIsNoOp(t *testing.T) {
	ws := moveWorkspace(t)
	meta := filepath.Join(ws, "jobs", "SWE", "orbit", "meta.yml")
	before := readFile(t, meta)
	out, err := runMove(t, ws, "jobs/SWE/orbit", "applied")
	if err != nil || out != "Already Applied: jobs/SWE/orbit\n" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	if readFile(t, meta) != before {
		t.Error("meta.yml changed on a no-op move")
	}
}

func TestCLIMoveRefusesUnknownStatus(t *testing.T) {
	ws := moveWorkspace(t)
	meta := filepath.Join(ws, "jobs", "SWE", "fern", "meta.yml")
	before := readFile(t, meta)
	out, err := runMove(t, ws, "jobs/SWE/fern", "hired")
	if err == nil || !strings.Contains(out, `unknown Status "hired"`) {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	if readFile(t, meta) != before {
		t.Error("meta.yml changed on a refused move")
	}
}

func TestCLIMoveRefusesBadFolder(t *testing.T) {
	ws := moveWorkspace(t)
	for _, folder := range []string{"jobs/SWE/nowhere", "jobs/SWE/not-an-application"} {
		out, err := runMove(t, ws, folder, "applied")
		if err == nil || strings.TrimSpace(out) == "" {
			t.Errorf("%s: out = %q, err = %v; want a failure with a message", folder, out, err)
		}
	}
}

// --application-id lands in the manifest; where no new sent/ would hold it, the move is
// refused, and a move past an earlier sent/ warns.
func TestCLIMoveRecordsTheApplicationID(t *testing.T) {
	ws := moveWorkspace(t)
	folder := filepath.Join(ws, "jobs", "SWE", "fern")
	buildPDFs(t, folder)
	if out, err := runMove(t, ws, "--application-id", "ACME-4821", "jobs/SWE/fern", "interviewing"); err == nil ||
		!strings.Contains(out, "only on a move to Applied") {
		t.Fatalf("ID with Interviewing: %q %v", out, err)
	}
	if out, err := runMove(t, ws, "--application-id", "ACME-4821", "jobs/SWE/fern", "applied"); err != nil {
		t.Fatalf("move: %q %v", out, err)
	}
	if got := readFile(t, filepath.Join(folder, "sent", "manifest.yml")); !strings.Contains(got, `application_id: "ACME-4821"`) {
		t.Errorf("manifest.yml:\n%s", got)
	}
	if out, err := runMove(t, ws, "--application-id", "OTHER", "jobs/SWE/fern", "applied"); err == nil ||
		!strings.Contains(out, "cannot be recorded") {
		t.Errorf("second ID: %q %v", out, err)
	}
	if out, err := runMove(t, ws, "jobs/SWE/fern", "withdrawn"); err != nil {
		t.Fatalf("withdraw: %q %v", out, err)
	}
	out, err := runMove(t, ws, "jobs/SWE/fern", "applied")
	if err != nil || !strings.Contains(out, "warning: sent/ was already there") {
		t.Errorf("re-apply: %q %v", out, err)
	}
}

func TestCLIMoveToAppliedFreezesAttachedFiles(t *testing.T) {
	ws := moveWorkspace(t)
	if out, err := runMove(t, ws, "--force", "docs-partial", "Applied"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	folder := filepath.Join(ws, "jobs", "SWE", "docs-partial")
	const file = "attached/cover-letter/Letter to Fictional Labs.md"
	if got, want := readFile(t, filepath.Join(folder, "sent", file)), readFile(t, filepath.Join(folder, file)); got != want {
		t.Errorf("sent/%s = %q, want %q", file, got, want)
	}
	if manifest := readFile(t, filepath.Join(folder, "sent", "manifest.yml")); !strings.Contains(manifest, file) {
		t.Errorf("manifest = %s", manifest)
	}
}

// A resume rewritten after its PDF was built is not sent unasked, and the refusal says so.
func TestCLIMoveWithAnOutOfDatePDFNeedsForce(t *testing.T) {
	ws := moveWorkspace(t)
	folder := filepath.Join(ws, "jobs", "SWE", "fern")
	buildPDFs(t, folder)
	resume := filepath.Join(folder, "resume.md")
	if err := os.WriteFile(resume, []byte("newer text"), 0o600); err != nil {
		t.Fatal(err)
	}
	built := time.Date(2026, time.October, 1, 9, 0, 0, 0, time.UTC)
	for path, at := range map[string]time.Time{
		filepath.Join(folder, "out", "Owner Resume Role.pdf"):       built,
		filepath.Join(folder, "out", "Owner Role Cover Letter.pdf"): built,
		resume: built.Add(time.Hour),
	} {
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runMove(t, ws, "fern", "applied")
	if err == nil || !strings.Contains(out, "Resume PDF out of date, so the AI client should build it again") || !strings.Contains(out, "--force") {
		t.Fatalf("out = %q, err = %v; want a refusal naming the PDF and --force", out, err)
	}
	if out, err = runMove(t, ws, "--force", "fern", "applied"); err != nil || out != "Applied: jobs/SWE/fern (sent/ saved)\n" {
		t.Fatalf("--force: out = %q, err = %v", out, err)
	}
}
