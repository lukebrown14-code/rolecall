package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// halfTraded is a Workspace of which every file named is between the two renames of a trade, which goes
// on after a moment.
func halfTraded(t *testing.T, paths ...string) (finished func()) {
	t.Helper()
	type trade struct{ dir, path string }
	var trades []trade
	for _, path := range paths {
		dir := filepath.Join(filepath.Dir(path), holdPrefix+"7")
		at := filepath.Join(dir, filepath.Base(path))
		next := filepath.Join(dir, incomingDir, filepath.Base(path))
		if err := errors.Join(os.MkdirAll(filepath.Dir(next), privateDirMode), os.Rename(path, at), os.WriteFile(next, []byte("the new text"), privateFileMode)); err != nil {
			t.Fatal(err)
		}
		trades = append(trades, trade{dir, path})
	}
	done := make(chan error, 1)
	go func() {
		const moment = 100 * time.Millisecond
		time.Sleep(moment)
		var err error
		for _, tr := range trades {
			err = errors.Join(err,
				whileInUse(func() error { return os.Rename(filepath.Join(tr.dir, incomingDir, filepath.Base(tr.path)), tr.path) }),
				whileInUse(func() error { return os.RemoveAll(tr.dir) }))
		}
		done <- err
	}()
	return func() {
		t.Helper()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

// A reader has no lock, so it can come between the two renames. It never says that the file is missing.
func TestAReaderWaitsForAHalfMadeReplacement(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	slot, err := ApplicationSlot(folder, AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	attached := filepath.Join(folder, attachedDir, AttachedResume, "Mine.pdf")
	pdf := filepath.Join(folder, outDir, "Alex Resume.pdf")
	cv := filepath.Join(s.root, cvDir, "general.md")
	all := []string{attached, pdf, cv, filepath.Join(folder, resumeFile)}
	if was, err := s.Attached(slot); err != nil {
		t.Fatal(err)
	} else if was != nil {
		if err := os.Remove(filepath.Join(filepath.Dir(attached), was.Name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range all {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), privateDirMode), os.WriteFile(path, []byte("the old text"), privateFileMode)); err != nil {
			t.Fatal(err)
		}
	}
	for name, read := range map[string]func() (found bool, err error){
		"scan": func() (bool, error) {
			a, err := s.ScanFolder(folder)
			return a != nil && a.HasResume && a.ResumeHasText && a.AttachedResume != nil && a.ResumeBuilt, err
		},
		"attached file": func() (bool, error) { a, err := s.Attached(slot); return a != nil, err },
		"Document": func() (bool, error) {
			b, err := s.ReadDocument(folder, resumeFile)
			return len(b) > 0, err
		},
		"build input": func() (bool, error) {
			b, err := s.ReadBuildFile(filepath.Join(folder, resumeFile))
			return len(b) > 0, err
		},
		"download": func() (bool, error) {
			f, _, err := s.OpenKept(folder, outDir+"/"+filepath.Base(pdf))
			if err == nil {
				err = f.Close()
			}
			return err == nil, err
		},
		"CVs": func() (bool, error) { cvs, err := s.CVs(); return len(cvs) == 1, err },
	} {
		finished := halfTraded(t, all...)
		if found, err := read(); err != nil || !found {
			t.Errorf("%s: found %v, %v", name, found, err)
		}
		finished()
	}
}

// What a stopped program left holds no reader up for good.
func TestAReaderDoesNotWaitForAStoppedReplacement(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	incoming := filepath.Join(folder, holdPrefix+"7", incomingDir)
	old := time.Now().Add(-2 * longestTrade)
	if err := errors.Join(os.MkdirAll(incoming, privateDirMode), os.Chtimes(incoming, old, old)); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if _, err := s.ScanFolder(folder); err != nil {
		t.Error(err)
	}
	if _, err := s.ReadDocument(folder, "none.md"); !os.IsNotExist(err) {
		t.Errorf("ReadDocument = %v, want none", err)
	}
	if took := time.Since(began); took > longestTrade/2 {
		t.Errorf("the reader waited %v", took)
	}
	if got := strings.Join(holdsLeft(t, folder), ""); got == "" {
		t.Error("a reader changed the folder")
	}
}

// Only the file that is on its way holds up a reader that asks for it.
func TestAReaderOfAnotherFileDoesNotWait(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	for name, files := range map[string]map[string]string{
		"nothing on its way":      {},
		"another file on its way": {holdPrefix + "7/incoming/gaps.md": "new"},
	} {
		if err := os.MkdirAll(filepath.Join(folder, holdPrefix+"7", incomingDir), privateDirMode); err != nil {
			t.Fatal(err)
		}
		writeUnder(t, folder, files)
		began := time.Now()
		if _, err := s.ReadDocument(folder, "none.md"); !os.IsNotExist(err) {
			t.Errorf("%s: ReadDocument = %v, want none", name, err)
		}
		if len(files) == 0 {
			if _, err := s.ScanFolder(folder); err != nil {
				t.Error(err)
			}
		}
		if took := time.Since(began); took > longestTrade/2 {
			t.Errorf("%s: the reader waited %v", name, took)
		}
		if err := os.RemoveAll(filepath.Join(folder, holdPrefix+"7")); err != nil {
			t.Fatal(err)
		}
	}
}

// Nor does a replacement of one CV hold up a reader that asks for another by name.
func TestAReaderOfAnotherCVDoesNotWait(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	for _, name := range []string{"general", "other"} {
		if _, err := s.WriteCV(name, []byte("my CV"), true); err != nil {
			t.Fatal(err)
		}
	}
	writeUnder(t, filepath.Join(s.root, cvDir), map[string]string{holdPrefix + "7/incoming/general.md": "new"})
	began := time.Now()
	if err := s.CheckCVSpelling("other"); err != nil {
		t.Error(err)
	}
	if took := time.Since(began); took > longestTrade/2 {
		t.Errorf("the reader waited %v", took)
	}
}

// A trade can end just after a listing that has no file yet. That listing agrees with the one before it,
// but only because the trade was still under way then.
func TestAListingFromDuringATradeIsNotTheLast(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "general.md")
	hold := filepath.Join(dir, holdPrefix+"7")
	next := filepath.Join(hold, incomingDir, "general.md")
	if err := errors.Join(os.MkdirAll(filepath.Dir(next), privateDirMode), os.WriteFile(next, []byte("the new text"), privateFileMode)); err != nil {
		t.Fatal(err)
	}
	listings := 0
	got, err := listBetweenTrades(dir, "", func(dir string) ([]string, error) {
		names, err := fileNames(dir)
		if listings++; listings == 2 {
			err = errors.Join(err, os.Rename(next, path))
		}
		return names, err
	}, slices.Clone[[]string])
	if err != nil || !slices.Contains(got, "general.md") {
		t.Errorf("after %d listings: %q, %v; want general.md", listings, got, err)
	}
}
