package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// An edit at any step of the import, or while it is stopped there, is imported or the Owner is
// told of the file. The new text is in the file either way.
func TestAnEditDuringTheImportIsImportedOrNamed(t *testing.T) {
	const line = "Typed during the import"
	stop := errors.New("the computer stopped")
	for _, stopped := range []bool{false, true} {
		for _, step := range store.OpeningSteps() {
			name := step
			if stopped {
				name += ", then a stop"
			}
			t.Run(name, func(t *testing.T) {
				root := filepath.Join(t.TempDir(), "workspace")
				if err := os.CopyFS(root, os.DirFS("../../fixtures/old-releases/v0.7.4")); err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(root, "profile", "master-profile.md")
				before, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				edited := string(before) + line + "\n"
				done := false
				hook(filepath.Dir(root), store.OpeningHooks{Step: func(_, at string) error {
					if at != step || done {
						return nil
					}
					done = true
					if err := os.WriteFile(file, []byte(edited), 0o600); err != nil {
						return err
					}
					if stopped {
						return stop
					}
					return nil
				}})
				s, err := store.OpenWorkspace(root)
				if stopped && done {
					if err == nil || !strings.Contains(err.Error(), stop.Error()) {
						t.Fatalf("err = %v, want the stop", err)
					}
					s, err = store.OpenWorkspace(root)
				}
				if now, readErr := os.ReadFile(file); readErr != nil || done && string(now) != edited {
					t.Errorf("the new text is not kept: %v", readErr)
				}
				if err != nil {
					// The import is ready, and of the earlier text.
					if !strings.Contains(err.Error(), "profile/master-profile.md") || !strings.Contains(err.Error(), "Your new text is still in it") {
						t.Fatalf("err = %v, want one that names the file", err)
					}
					return
				}
				defer func() { _ = s.Close() }()
				if !done {
					return // an import does not take this step
				}
				doc, err := s.ReadMasterProfile()
				if err != nil {
					t.Fatal(err)
				}
				imported := strings.Contains(string(doc.Bytes()), line)
				named := slices.ContainsFunc(s.ChangedOldRecords(), func(r store.OldRecord) bool { return r.Path == "profile/master-profile.md" })
				if imported == named {
					t.Errorf("imported = %v, named = %v", imported, named)
				}
			})
		}
	}
}

// An import that a stop left ready says what to do about each kind of change, and that works.
func TestAReadyImportSaysWhatToDoAboutEachChange(t *testing.T) {
	const name = "profile/master-profile.md"
	for how, test := range map[string]struct {
		change, follow func(file, kept string) error
		name           string
		want, not      string
	}{
		"edited": {
			change: func(file, _ string) error { return os.WriteFile(file, []byte("New text\n"), 0o600) },
			follow: copyFile, name: name, want: "Your new text is still in it", not: "was removed",
		},
		"added": {
			change: func(file, _ string) error { return os.WriteFile(file, []byte("New text\n"), 0o600) },
			follow: func(file, _ string) error {
				return os.Rename(file, filepath.Join(filepath.Dir(file), "..", "..", "kept.md"))
			},
			name: "profile/added.md", want: "Move it to another folder", not: "put the file back",
		},
		"removed": {
			change: func(file, _ string) error { return os.Remove(file) },
			follow: copyFile, name: name, want: "Put it back from the copy", not: "still in it",
		},
	} {
		t.Run(how, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.CopyFS(root, os.DirFS("../../fixtures/old-releases/v0.7.4")); err != nil {
				t.Fatal(err)
			}
			stop := errors.New("the computer stopped")
			hook(filepath.Dir(root), store.OpeningHooks{Step: func(_, at string) error {
				if at == "recovery folder published" {
					return stop
				}
				return nil
			}})
			if _, err := store.OpenWorkspace(root); !errors.Is(err, stop) {
				t.Fatalf("err = %v", err)
			}
			hook(filepath.Dir(root), store.OpeningHooks{})
			file := filepath.Join(root, filepath.FromSlash(test.name))
			kept := filepath.Join(root, ".rolecall-original", filepath.FromSlash(test.name))
			if err := test.change(file, kept); err != nil {
				t.Fatal(err)
			}
			_, err := store.OpenWorkspace(root)
			if err == nil || !strings.Contains(err.Error(), test.name) || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), test.not) {
				t.Fatalf("err = %v", err)
			}
			if err := test.follow(file, kept); err != nil {
				t.Fatal(err)
			}
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatalf("after doing as it says: %v", err)
			}
			_ = s.Close()
		})
	}
}

func copyFile(to, from string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o600)
}
