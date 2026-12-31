package store

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Another process replaces the file after each listing and before the file listed is looked at,
// many times running. The Slot is never empty, so it must not read as empty.
func TestAFileReplacedWhileItIsListedIsStillFound(t *testing.T) {
	t.Parallel()
	for _, replacements := range []int{1, 4, 5, 6, 30} {
		dir := t.TempDir()
		file := func(n int) string { return filepath.Join(dir, fmt.Sprintf("File %d.pdf", n)) }
		if err := os.WriteFile(file(0), []byte("x"), privateFileMode); err != nil {
			t.Fatal(err)
		}
		done := 0
		held, err := listAttached(dir, func(dir string) ([]string, error) {
			names, err := fileNames(dir)
			if done < replacements {
				done++
				if err := os.WriteFile(file(done), []byte("x"), privateFileMode); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(file(done - 1)); err != nil {
					t.Fatal(err)
				}
			}
			return names, err
		})
		if err != nil || len(held) != 1 || held[0].Name != filepath.Base(file(replacements)) {
			t.Errorf("after %d replacements: %v, %v", replacements, held, err)
		}
	}
}

// A name that is listed and never there does not hold a reader up for long, or hide the file beside it.
func TestANameThatIsNeverThereIsLeftOut(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Real.pdf"), []byte("x"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	listings := 0
	held, err := listAttached(dir, func(string) ([]string, error) {
		listings++
		return []string{"Gone.pdf", "Real.pdf"}, nil
	})
	if err != nil || len(held) != 1 || held[0].Name != "Real.pdf" || listings > 100 {
		t.Errorf("%v, %v after %d listings", held, err, listings)
	}
}

// The file is replaced between being looked up and being opened.
func TestOpeningAFileThatIsReplacedOpensTheNewOne(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "Resume.pdf")
	replace := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, ".new"), []byte(text), privateFileMode); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(dir, ".new"), path); err != nil {
			t.Fatal(err)
		}
	}
	replace("old")
	done := 0
	f, _, err := openNewest(func() ([]*Attached, string, error) {
		held, err := attachedFiles(dir)
		if done < 10 {
			done++
			replace(fmt.Sprintf("new %d", done))
		}
		return held, dir, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if b, err := io.ReadAll(f); err != nil || string(b) != "new 10" {
		t.Errorf("read %q, %v", b, err)
	}
}

// Directory enumeration can straddle a rename and miss both names.
func TestConfirmEmptyAttachmentListing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Resume.pdf"), []byte("whole"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	first := true
	held, err := listAttached(dir, func(dir string) ([]string, error) {
		if first {
			first = false
			return nil, nil
		}
		return fileNames(dir)
	})
	if err != nil || len(held) != 1 {
		t.Fatal(held, err)
	}
}
