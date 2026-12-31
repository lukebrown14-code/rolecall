//go:build unix

package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func unreadableToAll(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, info.Mode().Perm()) })
}

func TestSaveBackupNamesWhatItCannotHold(t *testing.T) {
	root := copyOf(t, lastRelease)
	openAndClose(t, root)
	outside := filepath.Join(t.TempDir(), "elsewhere.pdf")
	putText(t, outside, "elsewhere")
	if err := os.Symlink(outside, filepath.Join(root, "linked.pdf")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	putText(t, filepath.Join(root, "locked.txt"), "locked")
	unreadableToAll(t, filepath.Join(root, "locked.txt"))
	putText(t, filepath.Join(root, "shut", "inside.txt"), "inside")
	unreadableToAll(t, filepath.Join(root, "shut"))

	backup, note := saveBackup(t, root)
	list := listOf(t, backup)
	reasons := map[string]string{
		"linked.pdf": "it is a link to " + outside,
		"pipe":       "it is not a file, folder or link",
		"locked.txt": "it could not be read",
		"shut":       "it could not be read",
	}
	for name, why := range reasons {
		if !strings.Contains(note, name+" ("+why) {
			t.Errorf("note = %q, want %s and why", note, name)
		}
		if !strings.Contains(list, `"`+name+`"`) || !strings.Contains(list, why) {
			t.Errorf("the list in the backup does not name %s: %s", name, list)
		}
	}
	if strings.Contains(note, ".rolecall-lock") {
		t.Errorf("note names Rolecall's lock: %q", note)
	}
	report, err := store.RestoreBackupReport(backup, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(report.NotHeld); len(got) != len(reasons) {
		t.Errorf("restore names %q", got)
	}
}

func TestSaveBackupRefusesWhatOfRolecallsItCannotHold(t *testing.T) {
	for name, c := range map[string]struct {
		harm  func(t *testing.T, root string)
		wants []string
	}{
		"a link out of the folder": {
			wants: []string{"profile/linked.md", "Put the file or folder it leads to in its place"},
			harm: func(t *testing.T, root string) {
				outside := filepath.Join(t.TempDir(), "elsewhere.md")
				putText(t, outside, "elsewhere")
				if err := os.Symlink(outside, filepath.Join(root, "profile", "linked.md")); err != nil {
					t.Fatal(err)
				}
			},
		},
		"a file that cannot be read": {
			wants: []string{"profile/locked.md", "Give your account permission to read it"},
			harm: func(t *testing.T, root string) {
				putText(t, filepath.Join(root, "profile", "locked.md"), "locked")
				unreadableToAll(t, filepath.Join(root, "profile", "locked.md"))
			},
		},
		"a folder that cannot be read": {
			wants: []string{"profile/shut", "Give your account permission to read it"},
			harm: func(t *testing.T, root string) {
				putText(t, filepath.Join(root, "profile", "shut", "a.md"), "a")
				unreadableToAll(t, filepath.Join(root, "profile", "shut"))
			},
		},
		"a special file": {
			wants: []string{"profile/pipe", "Move it out of the Workspace folder"},
			harm: func(t *testing.T, root string) {
				if err := syscall.Mkfifo(filepath.Join(root, "profile", "pipe"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := copyOf(t, lastRelease)
			s := openAndClose(t, root)
			c.harm(t, root)
			parent := t.TempDir()
			_, err := s.BackupReport(filepath.Join(parent, "backup"))
			if err == nil {
				t.Fatal("saved a backup without a file of Rolecall's")
			}
			for _, want := range c.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want %q", err, want)
				}
			}
			if left, _ := os.ReadDir(parent); len(left) > 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

// A link beside the Workspace that leads into it does not get a backup inside it.
func TestSaveBackupRefusesALinkIntoTheWorkspace(t *testing.T) {
	root := copyOf(t, lastRelease)
	s := openAndClose(t, root)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BackupReport(filepath.Join(link, "backup")); err == nil || !strings.Contains(err.Error(), "outside the Workspace") {
		t.Errorf("err = %v", err)
	}
}
