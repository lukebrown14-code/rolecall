package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A folder that is not an Application is not a write target: every folder-scoped
// method refuses it before touching anything.
func TestApplicationGateRefusesFolderWithoutMetadata(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, "../../../fixtures/workspace")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	// A folder made after the import has no record, so it is not an Application.
	folder := filepath.Join(root, "jobs/SWE/not-an-application")
	mkdir(t, folder)
	writeText(t, filepath.Join(folder, "notes.md"), "notes\n")
	if _, err := s.ReadDocument(folder, "notes.md"); err == nil {
		t.Fatal("ReadDocument accepted a folder without meta.yml")
	}
	if err := s.WriteDocument(folder, "jd.md", []byte("x")); err == nil {
		t.Fatal("WriteDocument accepted a folder without meta.yml")
	}
	if err := s.EnsureNotes(folder); err == nil {
		t.Fatal("EnsureNotes accepted a folder without meta.yml")
	}
	if err := s.RecordSent(folder); err == nil {
		t.Fatal("RecordSent accepted a folder without meta.yml")
	}
	if err := s.Patch(folder, map[string]string{"fit": "Good"}); err == nil {
		t.Fatal("Patch accepted a folder without meta.yml")
	}
	if _, err := s.AppendStatus(folder, "Offer", time.Now()); err == nil {
		t.Fatal("AppendStatus accepted a folder without meta.yml")
	}
}

// A malformed Application is still an Application, but its write methods refuse it.
func TestApplicationGateRefusesMalformedFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs/SWE/fern")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := setColumn(t, s, folder, "fit", "nonsense"); err != nil {
		t.Fatal(err)
	}
	if a := rescan(t, s, folder); a.Malformed == nil {
		t.Fatal("the record is not malformed")
	}
	if err := s.WriteDocument(folder, "jd.md", []byte("x")); err == nil {
		t.Fatal("WriteDocument accepted a malformed Application")
	}
	if err := s.EnsureNotes(folder); err == nil {
		t.Fatal("EnsureNotes accepted a malformed Application")
	}
	if err := s.RecordSent(folder); err == nil {
		t.Fatal("RecordSent accepted a malformed Application")
	}
}

// Every write routed through the injected filesystem fails when the filesystem does.
func TestFailureInjectionCoversEveryWrite(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"write", "rename"} {
		for _, tc := range []struct {
			name string
			run  func(t *testing.T, s *store.Store, root string) error
		}{
			{"write document", func(t *testing.T, s *store.Store, root string) error {
				return s.WriteDocument(filepath.Join(root, "jobs/SWE/orbit"), "resume.md", []byte("draft"))
			}},
			{"ensure notes", func(t *testing.T, s *store.Store, root string) error {
				return s.EnsureNotes(filepath.Join(root, "jobs/SWE/orbit"))
			}},
			{"record sent", func(t *testing.T, s *store.Store, root string) error {
				return s.RecordSent(filepath.Join(root, "jobs/SWE/orbit"))
			}},
		} {
			t.Run(stage+"/"+tc.name, func(t *testing.T) {
				root := t.TempDir()
				if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
					t.Fatal(err)
				}
				out := filepath.Join(root, "jobs/SWE/orbit", "out")
				if err := os.MkdirAll(out, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(out, "Resume.pdf"), []byte("%PDF-1.4\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				s, err := openFS(t, root, failingFS{stage})
				if err != nil {
					t.Fatal(err)
				}
				if err := tc.run(t, s, root); err == nil || !strings.Contains(err.Error(), "injected") {
					t.Fatalf("err = %v, want the injected failure", err)
				}
			})
		}
	}
}

// Initialize writes through the same seam.
func TestFailureInjectionCoversInitialize(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"write", "rename"} {
		t.Run(stage, func(t *testing.T) {
			root := t.TempDir()
			if err := store.InitializeWorkspace(root, nil, nil, store.SearchArea{}, failingFS{stage}); err == nil {
				t.Fatal("expected injected failure")
			}
		})
	}
}

// Folder creation is injectable too: a failing Mkdir fails both Create and Initialize,
// so no test path reaches the real OS for a folder a write needs.
func TestFailureInjectionCoversFolderCreation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	s, err := openFS(t, root, failingFS{"mkdir"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(store.CreateFields{Title: "New", Company: "New", Track: "SWE"}, time.Now()); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("Create = %v, want the injected folder failure", err)
	}
	if err := store.InitializeWorkspace(t.TempDir(), nil, nil, store.SearchArea{}, failingFS{"mkdir"}); err == nil {
		t.Fatal("InitializeWorkspace ignored a failed folder creation")
	}
}
