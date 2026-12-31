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
			files: map[string]string{hold + ".meta-Resume.pdf": "a PDF"},
			want:  map[string]string{kept(".meta-Resume.pdf", "a PDF"): "a PDF"},
			told:  keptDir,
		},
		"a file that was half written": {
			files: map[string]string{hold + ".meta-12": "hal"},
			want:  map[string]string{},
		},
		"one that was deleted, or not yet in use": {
			files: map[string]string{hold + "a.md": "one"},
			want:  map[string]string{kept("a.md", "one"): "one"},
			told:  keptDir,
		},
		"one that was replaced": {
			files: map[string]string{hold + "a.md": "old", "a.md": "new"},
			want:  map[string]string{kept("a.md", "old"): "old", "a.md": "new"},
			told:  keptDir,
		},
		"a name that was taken and not filled": {
			files: map[string]string{hold + "a.md": "old", hold + "incoming/a.md": "new"},
			want:  map[string]string{"a.md": "old", kept("a.md", "new"): "new"},
			told:  keptDir,
		},
		"a name that was taken, and filled by another program": {
			files: map[string]string{hold + "a.md": "old", hold + "incoming/a.md": "new", "a.md": "theirs"},
			want:  map[string]string{"a.md": "theirs", kept("a.md", "old"): "old", kept("a.md", "new"): "new"},
			told:  keptDir,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, _ := sqliteFern(t)
			folder := filepath.Join(s.root, cvDir, "x")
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

// Rolecall's version whose old name could not be taken away is one file with two names.
func TestASecondNameOfTheFileInUseGoes(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	writeUnder(t, folder, map[string]string{"x.md": "one", holdPrefix + "7/keep": ""})
	at := filepath.Join(folder, holdPrefix+"7")
	if err := errors.Join(os.Remove(filepath.Join(at, "keep")), os.Link(filepath.Join(folder, "x.md"), filepath.Join(at, "x.md"))); err != nil {
		t.Skip("this disk has no links: ", err)
	}
	s.settleHolds(folder)
	holdsText(t, filepath.Join(folder, "x.md"), "one")
	if left := holdsLeft(t, folder); len(left) > 0 || len(filesHolding(t, folder, "one")) != 1 {
		t.Errorf("left %v", left)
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

// Only an Application's sent copies are passed over: a Track and a CV can be called sent too.
func TestOnlySentCopiesArePassedOver(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	const hold = holdPrefix + "7/a.md"
	passed := filepath.Join(folder, sentUndonePrefix+"2027-01-01")
	settled := []string{filepath.Join(s.root, jobsSegment, sentDir, "role"), filepath.Join(s.root, cvDir, outDir, sentDir)}
	for _, dir := range append(settled, passed) {
		writeUnder(t, dir, map[string]string{hold: "one"})
	}
	s.settleAllHolds()
	for _, dir := range settled {
		if left := holdsLeft(t, dir); len(left) > 0 {
			t.Errorf("left %v", left)
		}
	}
	holdsText(t, filepath.Join(passed, filepath.FromSlash(hold)), "one")
}
