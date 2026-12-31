package store_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// requireEmptyHistoryLead reads folder, which must be a Lead with no Status date at all.
func requireEmptyHistoryLead(t *testing.T, s *store.Store, folder string) store.Application {
	t.Helper()
	a, err := s.Rescan(folder)
	if err != nil || a == nil || a.Malformed != nil {
		t.Fatalf("Rescan = %+v, %v", a, err)
	}
	if a.Status != store.StatusLead || len(a.StatusLog) != 0 || a.LastChange != nil || a.AppliedDate != nil {
		t.Fatalf("Status %s, history %+v, want a Lead with none", a.Status, a.StatusLog)
	}
	return *a
}

func TestAnEmptyStatusHistoryImportsAsALead(t *testing.T) {
	root := testenv.EmptyHistoryWorkspace(t, firstOpenFixtures)
	before := testenv.RecordBefore(t, root)
	s := openAndClose(t, root)
	testenv.RequireOneFullBackup(t, root, before)
	for rel := range testenv.EmptyHistories {
		folder := filepath.Join(s.Root(), filepath.FromSlash(rel))
		a := requireEmptyHistoryLead(t, s, folder)
		if a.Company != "Saltbush Works" || a.Fit != "Good" || a.NextStep == nil || len(a.Contacts) != 1 {
			t.Fatalf("fields lost: %+v", a)
		}
	}
}

func TestAnApplicationWithNoHistoryMovesUndoesAndSurvivesCopies(t *testing.T) {
	root := testenv.EmptyHistoryWorkspace(t, firstOpenFixtures)
	s := openAndClose(t, root)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	session := tracker.NewSession(s, func() time.Time { return now })
	folder := filepath.Join(s.Root(), "jobs", "Platform", "no-key")
	untouched := filepath.Join(s.Root(), "jobs", "Platform", "empty-list")

	// An edit that moves no Status leaves the history empty.
	if err := s.SetNextStep(folder, nil); err != nil {
		t.Fatal(err)
	}
	a := requireEmptyHistoryLead(t, s, folder)
	if _, err := session.Move(a, store.StatusShortlisted, tracker.MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if moved, err := s.Rescan(folder); err != nil || moved.Status != store.StatusShortlisted || len(moved.StatusLog) != 1 {
		t.Fatalf("moved = %+v, %v", moved, err)
	}
	if _, err := session.Undo(); err != nil {
		t.Fatal(err)
	}
	undone, err := s.Rescan(folder)
	if err != nil || undone.Status != store.StatusLead || len(undone.StatusLog) != 2 {
		t.Fatalf("undone = %+v, %v", undone, err)
	}

	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	again := openAndClose(t, restored)
	requireEmptyHistoryLead(t, again, filepath.Join(again.Root(), "jobs", "Platform", "empty-list"))
	requireEmptyHistoryLead(t, s, untouched)

	var out bytes.Buffer
	if err := s.WritePortableExport(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.Copy(&all, r); err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
	}
	if !strings.Contains(all.String(), "Engineer empty-list") {
		t.Fatal("the export leaves out an Application with no history")
	}

	// The record the import read is kept byte for byte.
	for rel, log := range testenv.EmptyHistories {
		for _, base := range []string{s.Root(), filepath.Join(s.Root(), ".rolecall-original")} {
			data, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(rel), "meta.yml"))
			if err != nil || !strings.HasSuffix(string(data), "sam.lee@example.test}\n"+log) {
				t.Errorf("%s/%s changed: %q, %v", base, rel, data, err)
			}
		}
	}
}

// Following the import's own advice opens the Workspace with the Status that was sent. Until
// then every read of the old files calls the record broken, never a Lead.
func TestSubmittedFilesWithNoHistoryAreNeverALead(t *testing.T) {
	for rel, log := range testenv.EmptyHistories {
		t.Run(filepath.Base(rel), func(t *testing.T) {
			root := testenv.EmptyHistoryWorkspace(t, firstOpenFixtures)
			folder := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.Mkdir(filepath.Join(folder, "sent"), 0o700); err != nil {
				t.Fatal(err)
			}
			old, err := store.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			requireEmptyHistoryLead(t, old, folder) // an empty folder says nothing
			putText(t, filepath.Join(folder, "sent", "resume.md"), "# Alex Quinn\n")

			if a, err := old.Rescan(folder); err != nil || a.Malformed == nil || !strings.Contains(a.Malformed.Error(), "submitted files") {
				t.Fatalf("read before import as %+v, %v", a, err)
			}
			apps, err := old.Scan()
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range apps {
				if a.Folder == folder && a.Malformed == nil {
					t.Fatal("Scan before import reads it as a Lead")
				}
			}

			broken, err := old.BrokenFolders()
			if err != nil || !slices.ContainsFunc(broken, func(b store.BrokenFolder) bool {
				return b.Folder == rel && strings.Contains(b.Problem, "submitted files")
			}) {
				t.Fatalf("doctor's folder check = %+v, %v", broken, err)
			}

			_, err = store.OpenWorkspace(root)
			if err == nil || !strings.Contains(err.Error(), `replace any status_log line with "status_log:" alone`) {
				t.Fatalf("import: %v", err)
			}
			meta := filepath.Join(folder, "meta.yml")
			data, err := os.ReadFile(meta)
			if err != nil {
				t.Fatal(err)
			}
			putText(t, meta, strings.TrimSuffix(string(data), log)+"status_log:\n  - {status: Applied, at: 2026-01-31}\n")
			s := openAndClose(t, root)
			if a, err := s.Rescan(folder); err != nil || a.Status != store.StatusApplied {
				t.Fatalf("after the advice = %+v, %v", a, err)
			}
		})
	}
}

func TestRecordSentNeverLeavesARecordBroken(t *testing.T) {
	s := openAndClose(t, testenv.EmptyHistoryWorkspace(t, firstOpenFixtures))
	folder := filepath.Join(s.Root(), "jobs", "Platform", "no-key")
	if err := s.RecordSent(folder); err == nil || !strings.Contains(err.Error(), "move it to Applied") {
		t.Fatalf("RecordSent = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(folder, "sent")); !os.IsNotExist(err) {
		t.Fatalf("sent/ was made: %v", err)
	}

	// Outside an import, a bad manifest is still named with its line and what to do.
	manifest := filepath.Join(folder, "sent", "manifest.yml")
	if err := os.Mkdir(filepath.Dir(manifest), 0o700); err != nil {
		t.Fatal(err)
	}
	putText(t, manifest, "files:\n  - nope\n")
	_, err := s.AppendStatus(folder, store.StatusApplied, time.Now())
	if err == nil || !strings.Contains(err.Error(), manifest+":2: ") || !strings.Contains(err.Error(), "Correct that line") {
		t.Fatalf("a move with a bad manifest = %v", err)
	}
	requireEmptyHistoryLead(t, s, folder)
	if err = os.RemoveAll(filepath.Dir(manifest)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Move(folder, store.StatusApplied, time.Now()); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Rescan(folder); err != nil || a.Status != store.StatusApplied || a.Malformed != nil {
		t.Fatalf("moved = %+v, %v", a, err)
	}
}

// The folder check goes to the AI client, so it does not name what is inside sent/.
func TestTheFolderCheckKeepsPrivateNamesOut(t *testing.T) {
	root := testenv.EmptyHistoryWorkspace(t, firstOpenFixtures)
	locked := filepath.Join(root, "jobs", "Platform", "no-key", "sent", "fictional-name")
	if err := os.MkdirAll(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("this account can read a folder with no permissions")
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	broken, err := s.BrokenFolders()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(broken, func(b store.BrokenFolder) bool { return b.Folder == "jobs/Platform/no-key" })
	if i < 0 || !strings.Contains(broken[i].Problem, "cannot be read") || strings.Contains(broken[i].Problem, "fictional-name") {
		t.Fatalf("folder check = %+v", broken)
	}
}
