package store

import (
	"errors"
	"go/ast"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

func rehearsed(t *testing.T, s *Store, change func(*Store) error) (wrote bool, err error) {
	t.Helper()
	if lockErr := s.Exclusively(t.Context(), func(s *Store) error {
		wrote, err = s.Rehearse(t.Context(), change)
		return nil
	}); lockErr != nil {
		t.Fatal(lockErr)
	}
	return wrote, err
}

func TestARehearsalStopsAtTheFirstWrite(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	tracks, err := s.Tracks()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rehearsed(t, s, func(s *Store) error { return s.AddTrack("Rehearsed") }); !WouldWrite(err) {
		t.Errorf("a database write = %v, want it refused", err)
	}
	if wrote, err := rehearsed(t, s, func(s *Store) error { return s.WriteDocument(folder, "resume.md", []byte("# Rehearsed\n")) }); !wrote && !WouldWrite(err) {
		t.Errorf("a file write = %v, %v, want it refused", wrote, err)
	}
	if wrote, err := rehearsed(t, s, func(s *Store) error { _, err := s.RenameTrack("Nowhere", "Elsewhere"); return err }); wrote || err == nil || WouldWrite(err) {
		t.Errorf("a Track not there = %v, %v, want the change's own error", wrote, err)
	}
	if wrote, err := rehearsed(t, s, func(s *Store) error { _, err := s.Tracks(); return err }); wrote || err != nil {
		t.Errorf("a read = %v, %v", wrote, err)
	}
	if after, err := s.Tracks(); err != nil || !slices.Equal(after, tracks) {
		t.Errorf("Tracks = %v, %v; want %v", after, err, tracks)
	}
	if _, err := os.Stat(filepath.Join(folder, "resume.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("resume.md: %v, want none", err)
	}
	if err := s.AddTrack("Real"); err != nil {
		t.Errorf("a write after a rehearsal: %v", err)
	}
	if _, err := s.Rehearse(t.Context(), func(*Store) error { return nil }); err == nil {
		t.Error("rehearsed without the Workspace lock")
	}
}

// writeAround are the functions that change the disk through the os package, so a rehearsal
// does not stop them. None is reached by a client's change under a Guardrail before a write
// that a rehearsal refuses.
var writeAround = []string{
	// renameFree and renameWithALook are the FileSystem's own.
	// Making, importing, opening, backing up and restoring a whole Workspace.
	"backup", "InitializeStarterWorkspace", "createDatabaseFile", "cutover", "makeWorkspaceDirs", "markImported",
	"prepareOriginal", "publishCopy", "putAside", "copyHashed", "copyListed", "makeCopyFolder", "holdSeal", "emptyBut", "copyDatabase", "databaseDigest", "dropName", "publishWithoutRenameNew", "renameFree", "renameWithALook", "withdrawFromLog", "writeNew", "checkCopy", "publishImportedVersions", "copyWorkspaceFiles", "RestoreBackupReport", "tightenModes", "finishStagedDatabase", "keepSealNameFree",
	// Retention runs only when the Desktop app saves an update backup.
	"retireOne",
	// A copy for the Owner to open, the activity log, and feedback, which is everyday work.
	"VersionCopy", "appendLine", "appendFeedback",
	// These date or sync a file that the FileSystem made just before.
	"dateFile", "stamp", "syncFile",
	// Puts back a file that the FileSystem has moved, when it cannot.
	"copyNew",
	// Opens read-only: it changes nothing.
	"FetchedAd",
}

func TestOnlyTheseWriteAroundTheFileSystem(t *testing.T) {
	t.Parallel()
	p := parseStore(t)
	for _, name := range slices.Sorted(maps.Keys(p.funcs)) {
		direct := false
		ast.Inspect(p.funcs[name].body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				called, pkg := calledName(call.Fun)
				direct = direct || called == "publishNew" || pkg == "os" && slices.Contains(append([]string{"MkdirTemp"}, osCalls...), called)
			}
			return !direct
		})
		if listed := slices.Contains(writeAround, name); direct != listed {
			t.Errorf("%s changes the disk through os = %v, listed = %v: use s.fs(), or list why a rehearsal never runs it", name, direct, listed)
		}
	}
}

// A rehearsal runs before the Owner is asked, so no program may start in one. runProgram is
// what refuses it.
func TestOnlyRunProgramStartsAProgram(t *testing.T) {
	t.Parallel()
	p := parseStore(t)
	for _, name := range slices.Sorted(maps.Keys(p.funcs)) {
		if name == "runProgram" {
			continue
		}
		ast.Inspect(p.funcs[name].body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if called, pkg := calledName(call.Fun); pkg == "process" {
					t.Errorf("%s calls process.%s: use s.runProgram, which a rehearsal refuses", name, called)
				}
			}
			return true
		})
	}
	s, _ := sqliteFern(t)
	marker := filepath.Join(t.TempDir(), "started")
	job := process.Job{Name: "sh", Args: []string{"-c", "echo started > \"$0\"", marker}}
	wrote, err := rehearsed(t, s, func(s *Store) error { return s.runProgram(t.Context(), job, io.Discard) })
	if !wrote || !WouldWrite(err) {
		t.Errorf("a program in a rehearsal = %v, %v; want it refused", wrote, err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the program ran: %v", err)
	}
	if err := s.runProgram(t.Context(), job, io.Discard); err != nil {
		t.Errorf("a program outside a rehearsal: %v", err)
	}
}
