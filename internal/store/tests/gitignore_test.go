package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func gitignoreLines(t *testing.T, root string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// A new Workspace keeps its lock file and the kept copies out of its git repository.
func TestInitWritesAGitignoreForTheLockAndKeptCopies(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "ws")
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}

	lines := gitignoreLines(t, root)

	for _, want := range []string{"*", ".rolecall-lock", ".rolecall-update-use", ".rolecall-update-id", ".previous/"} {
		if !slices.Contains(lines, want) {
			t.Errorf(".gitignore = %q, want a %q line", lines, want)
		}
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		info, err := os.Stat(filepath.Join(root, ".gitignore"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf(".gitignore: %v, %v, want a private file", info, err)
		}
	})
}

// For a Workspace made before that, the lines are appended: nothing the Owner wrote goes,
// a missing final newline is not run into, and a second call adds nothing.
func TestIgnoreLockAndKeptAppendsToAnExistingGitignore(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, ".gitignore")
	mine := "# mine\nout/\n*.swp"
	if err := os.WriteFile(path, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	added, err := s.IgnoreLockAndKept()

	if err != nil || !slices.Equal(added, []string{".rolecall-lock", ".rolecall-update-use", ".rolecall-update-id", ".previous/"}) {
		t.Fatalf("added = %q, %v", added, err)
	}
	got, _ := os.ReadFile(path)
	if want := mine + "\n.rolecall-lock\n.rolecall-update-use\n.rolecall-update-id\n.previous/\n"; string(got) != want {
		t.Errorf(".gitignore = %q, want %q", got, want)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o644 {
			t.Errorf("mode = %04o, want the Owner's 0644 kept", info.Mode().Perm())
		}
	})
	again, err := s.IgnoreLockAndKept()
	if err != nil || len(again) != 0 {
		t.Errorf("second call added %q, %v; want nothing", again, err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(got) {
		t.Errorf("second call changed the file: %q", after)
	}
}

// A line the Owner already wrote, in another spelling, is not added again; a Workspace
// with no .gitignore gets one.
func TestIgnoreLockAndKeptCountsTheOwnersSpelling(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, ".gitignore")
	mine := "/.rolecall-lock\n/.rolecall-update-use\n**/.rolecall-update-id\n**/.previous\n"
	if err := os.WriteFile(path, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if added, err := s.IgnoreLockAndKept(); err != nil || len(added) != 0 {
		t.Errorf("added = %q, %v; want nothing", added, err)
	}
	if got, _ := os.ReadFile(path); string(got) != mine {
		t.Errorf(".gitignore = %q, want it untouched", got)
	}

	bare := t.TempDir()
	bs, err := store.Open(bare)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bs.Close() })
	if added, err := bs.IgnoreLockAndKept(); err != nil || len(added) != 4 {
		t.Fatalf("added = %q, %v", added, err)
	}
	if lines := gitignoreLines(t, bare); !slices.Contains(lines, ".rolecall-lock") || !slices.Contains(lines, ".previous/") {
		t.Errorf(".gitignore = %q", lines)
	}
}

// An anchored .previous/ names only the top folder, so the copies under profile/ are
// still not ignored and the line is added.
func TestIgnoreLockAndKeptWantsKeptCopiesIgnoredAtEveryDepth(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("/.previous/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	added, err := s.IgnoreLockAndKept()
	if err != nil || !slices.Contains(added, ".previous/") {
		t.Errorf("added = %q, %v; want .previous/", added, err)
	}
}

// A .gitignore that is a link is not written through.
func TestIgnoreLockAndKeptRefusesALinkedGitignore(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(outside, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".gitignore")); err != nil {
		t.Skip("no symlinks:", err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	_, err = s.IgnoreLockAndKept()

	if !errors.Is(err, store.ErrLinked) {
		t.Errorf("err = %v, want ErrLinked", err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "x\n" {
		t.Errorf("the link's target changed: %q", got)
	}
}
