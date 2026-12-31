package store

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These tests hold what ends a stopped change to one rule: it deletes no whole file, and gives a name
// back only where the hold proves that Rolecall had taken it.

func writeUnder(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), privateDirMode), os.WriteFile(path, []byte(text), privateFileMode)); err != nil {
			t.Fatal(err)
		}
	}
}

func textsUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	texts := map[string]string{}
	for path, data := range filesUnder(t, dir) {
		rel, _ := filepath.Rel(dir, path)
		texts[filepath.ToSlash(rel)] = string(data)
	}
	return texts
}

func TestSettlingAHoldLosesNothing(t *testing.T) {
	t.Parallel()
	const hold = holdPrefix + "7/"
	kept := func(name, text string) string {
		return previousDir + "/" + keptDir + "/" + besideName(name, []byte(text), 1)
	}
	for name, c := range map[string]struct {
		files, want map[string]string
		told        string
	}{
		"a folder of the Owner's with such a name": {
			files: map[string]string{holdPrefix + "personal/memo.txt": "memo", holdPrefix + "personal/.meta-draft.md": "draft"},
			want:  map[string]string{holdPrefix + "personal/memo.txt": "memo", holdPrefix + "personal/.meta-draft.md": "draft"},
		},
		"a number that Rolecall does not write": {
			files: map[string]string{holdPrefix + "07/memo.txt": "memo"},
			want:  map[string]string{holdPrefix + "07/memo.txt": "memo"},
		},
		"more files than a change leaves": {
			files: map[string]string{hold + "memo.txt": "memo", hold + ".meta-12": "draft"},
			want:  map[string]string{hold + "memo.txt": "memo", hold + ".meta-12": "draft"},
			told:  strings.TrimSuffix(hold, "/"),
		},
		"a file with a name like a temporary one": {
			files: map[string]string{"out/" + hold + ".meta-Resume.pdf": "a PDF"},
			want:  map[string]string{"out/" + kept(".meta-Resume.pdf", "a PDF"): "a PDF"},
			told:  keptDir,
		},
		"a file that was half written": {
			files: map[string]string{hold + ".meta-0007": "perhaps whole"},
			want:  map[string]string{kept(".meta-0007", "perhaps whole"): "perhaps whole"},
			told:  keptDir,
		},
		"a file that Rolecall does not manage": {
			files: map[string]string{hold + "memo.txt": "memo"},
			want:  map[string]string{hold + "memo.txt": "memo"},
			told:  strings.TrimSuffix(hold, "/"),
		},
		"a folder that Rolecall does not manage": {
			files: map[string]string{"mine/" + hold + "gaps.md": "one", "mine/" + hold + "incoming/gaps.md": "two"},
			want:  map[string]string{"mine/" + hold + "gaps.md": "one", "mine/" + hold + "incoming/gaps.md": "two"},
			told:  "mine/" + strings.TrimSuffix(hold, "/"),
		},
		"one that was deleted, or not yet in use": {
			files: map[string]string{hold + "gaps.md": "one"},
			want:  map[string]string{kept("gaps.md", "one"): "one"},
			told:  keptDir,
		},
		"one that was replaced": {
			files: map[string]string{hold + "gaps.md": "old", "gaps.md": "new"},
			want:  map[string]string{kept("gaps.md", "old"): "old", "gaps.md": "new"},
			told:  keptDir,
		},
		"a name that was taken and not filled": {
			files: map[string]string{hold + "gaps.md": "old", hold + "incoming/gaps.md": "new"},
			want:  map[string]string{"gaps.md": "old", kept("gaps.md", "new"): "new"},
			told:  keptDir,
		},
		"a name that was taken, and filled by another program": {
			files: map[string]string{hold + "gaps.md": "old", hold + "incoming/gaps.md": "new", "gaps.md": "theirs"},
			want:  map[string]string{"gaps.md": "theirs", kept("gaps.md", "old"): "old", kept("gaps.md", "new"): "new"},
			told:  keptDir,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, _ := sqliteFern(t)
			folder := filepath.Join(s.root, jobsSegment, "SWE", "new")
			writeUnder(t, folder, c.files)
			s.settleAllHolds()
			if got := textsUnder(t, folder); !maps.Equal(got, c.want) {
				t.Errorf("the folder has %v, want %v", got, c.want)
			}
			notes := s.NewPrivacyNotes()
			if c.told == "" && len(notes) > 0 || c.told != "" && !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, c.told+"/`") }) {
				t.Errorf("the Owner is told %q, want %q named", notes, c.told)
			}
		})
	}
}

// A disk that does not rename the file back at the next opening either gets a copy under its name.
func TestSettlingCopiesAFileBack(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	path := filepath.Join(folder, gapsFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	writeUnder(t, folder, map[string]string{holdPrefix + "7/gaps.md": "old", holdPrefix + "7/incoming/gaps.md": "new"})
	s.files = brokenDisk{says: func(step, at string) error {
		if step == "rename" && at == path {
			return errDiskFailed
		}
		return nil
	}}
	s.settleHolds(folder)
	holdsText(t, path, "old")
	if len(filesHolding(t, folder, "old")) != 2 || len(filesHolding(t, folder, "new")) != 1 {
		t.Errorf("the folder has %v, want both versions kept too", textsUnder(t, folder))
	}
}

// A file that stayed in a hold does not come back as a Document that the Owner has deleted.
func TestSettlingRevivesNoDeletedDocument(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	if err := writeResume("old resume")(t, s, folder); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(folder, previousDir)
	if err := errors.Join(os.RemoveAll(blocked), os.WriteFile(blocked, nil, privateFileMode)); err != nil {
		t.Fatal(err)
	}
	s.files = &gapDisk{t: t, gap: 1}
	if err := writeResume("new resume")(t, s, folder); err == nil || !Made(err) || !strings.Contains(err.Error(), holdPrefix) {
		t.Fatalf("WriteDocument = %v, want the version in the hold named", err)
	}
	s.files = nil
	history, err := s.DocumentHistory(folder, resumeFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDocument(folder, resumeFile, history[0].ID); err != nil {
		t.Fatal(err)
	}
	check := func(s *Store) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(folder, resumeFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("resume.md: %v, want it to stay deleted", err)
		}
		if len(filesHolding(t, s.root, outsideText)) != 1 {
			t.Error("the other version is gone")
		}
	}
	reopen := func(s *Store) *Store {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		again, err := OpenWorkspace(s.root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = again.Close() })
		check(again)
		return again
	}
	s = reopen(s)
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	s = reopen(s)
	if left := holdsLeft(t, s.root); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

// Every place where Rolecall replaces files is settled, and a sent copy never is.
func TestEveryManagedPlaceIsSettled(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	const hold = holdPrefix + "7/"
	settled := []string{
		gitignoreFile, "cv/new.md", "cv/attached/Any name.docx", "cv/out/sent/A.pdf", "jobs/manual-sweeps/2027-01-01-0a.json",
		"jobs/sent/role/notes.md", "jobs/SWE/new/jd.md", "jobs/SWE/new/out/A.pdf", "jobs/SWE/new/attached/resume/A.pdf",
	}
	for _, name := range settled {
		dir, base := filepath.Split(filepath.Join(s.root, filepath.FromSlash(name)))
		writeUnder(t, dir, map[string]string{hold + base: "one"})
	}
	sent := filepath.Join(folder, sentUndonePrefix+"2027-01-01")
	writeUnder(t, sent, map[string]string{hold + "resume.md": "one"})
	s.settleAllHolds()
	if left := holdsLeft(t, s.root); len(left) != 1 || filepath.Dir(left[0]) != sent {
		t.Errorf("left %v, want only the one in the sent copy", left)
	}
	if kept := filesHolding(t, s.root, "one"); len(kept) != len(settled)+1 {
		t.Errorf("%d files are left: %v", len(kept), kept)
	}
}
