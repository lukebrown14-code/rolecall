//go:build !windows

package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Neither way to publish replaces what has the name already, whatever that is.
func TestPublishingReplacesNothing(t *testing.T) {
	t.Parallel()
	for way, publish := range map[string]func(from, to string) error{
		"with the system's operation": publishNew, "without it": publishWithoutRenameNew,
	} {
		for _, kind := range []string{"file", "folder"} {
			for name, take := range map[string]func(to string) error{
				"nothing":  nil,
				"file":     func(to string) error { return os.WriteFile(to, []byte("theirs"), 0o600) },
				"folder":   func(to string) error { return os.MkdirAll(filepath.Join(to, "theirs"), 0o700) },
				"empty":    func(to string) error { return os.Mkdir(to, 0o700) },
				"dangling": func(to string) error { return os.Symlink("nowhere", to) },
			} {
				t.Run(way+"/"+kind+"/"+name, func(t *testing.T) {
					dir := t.TempDir()
					from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
					body := from
					if kind == "folder" {
						if err := os.Mkdir(from, 0o700); err != nil {
							t.Fatal(err)
						}
						body = filepath.Join(from, "a")
					}
					if err := os.WriteFile(body, []byte("ours"), 0o600); err != nil {
						t.Fatal(err)
					}
					if take == nil {
						if err := publish(from, to); err != nil {
							t.Fatal(err)
						}
						if _, err := os.Lstat(from); !errors.Is(err, fs.ErrNotExist) {
							t.Errorf("the old name is still there: %v", err)
						}
						return
					}
					if err := take(to); err != nil {
						t.Fatal(err)
					}
					was, err := os.Lstat(to)
					if err != nil {
						t.Fatal(err)
					}
					if err := publish(from, to); !errors.Is(err, fs.ErrExist) {
						t.Errorf("err = %v, want one that says it exists", err)
					}
					if is, err := os.Lstat(to); err != nil || !os.SameFile(was, is) {
						t.Errorf("what was there was replaced: %v", err)
					}
					if b, err := os.ReadFile(body); err != nil || string(b) != "ours" {
						t.Errorf("ours is gone: %q, %v", b, err)
					}
				})
			}
		}
	}
}

// A crash between the two halves of the way without the system's operation leaves the database
// with two names. The next open takes the first away.
func TestADatabaseWithTwoNamesLosesTheFirst(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	database, staged := filepath.Join(root, databaseName), filepath.Join(root, originalDir, databaseName)
	if err := os.Mkdir(filepath.Dir(staged), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(database, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Store{root: root}
	if err := os.WriteFile(staged, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.finishLink(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(staged); err != nil {
		t.Errorf("another file with the same text was taken away: %v", err)
	}
	if err := errors.Join(os.Remove(staged), os.Link(database, staged), s.finishLink()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(staged); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
	if b, err := os.ReadFile(database); err != nil || string(b) != "one" {
		t.Errorf("the database = %q, %v", b, err)
	}
}

// One entry reached by two paths is not two names: taking one away would lose the file.
func TestAFileKeepsItsOnlyName(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	file, other, alias := filepath.Join(root, "file"), filepath.Join(root, "other"), filepath.Join(root, "alias")
	if err := errors.Join(os.WriteFile(file, []byte("one"), 0o600), os.WriteFile(other, []byte("one"), 0o600)); err != nil {
		t.Fatal(err)
	}
	pairs := [][2]string{{file, file}, {file, other}, {file, filepath.Join(root, "gone")}}
	if err := os.Symlink(".", alias); err == nil {
		pairs = append(pairs, [2]string{filepath.Join(alias, "file"), file}, [2]string{file, filepath.Join(alias, "file")})
	}
	for _, pair := range pairs {
		if err := dropName(pair[0], pair[1]); err == nil {
			t.Errorf("%s was taken away, with %s to keep", pair[0], pair[1])
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != "one" {
			t.Fatalf("the file = %q, %v", b, err)
		}
	}
}
