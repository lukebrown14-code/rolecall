package downloads

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type failingReader struct {
	prefix []byte
	sent   bool
	err    error
}

func (f *failingReader) Read(p []byte) (int, error) {
	if !f.sent {
		f.sent = true
		n := copy(p, f.prefix)
		return n, nil
	}
	return 0, f.err
}

func TestCopyToDownloadsIsAtomicOnReadError(t *testing.T) {
	dir := t.TempDir()
	boom := errors.New("disk read failed")

	// Failing copy to a brand-new destination leaves no partial file and no temp file.
	_, _, _, err := Copy(dir, "Resume.pdf", &failingReader{prefix: []byte("%PDF-partial"), err: boom}, Ask)
	if !errors.Is(err, boom) {
		t.Fatalf("new file copy error = %v, want %v", err, boom)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("failed copy left files in %s: %v", dir, entries)
	}

	// Failing replace leaves the existing file byte-for-byte intact and leaves no temp file.
	existing := filepath.Join(dir, "Resume.pdf")
	if err := os.WriteFile(existing, []byte("ORIGINAL BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = Copy(dir, "Resume.pdf", &failingReader{prefix: []byte("PARTIAL"), err: boom}, Replace)
	if !errors.Is(err, boom) {
		t.Fatalf("replace copy error = %v, want %v", err, boom)
	}
	got, err := os.ReadFile(existing)
	if err != nil || string(got) != "ORIGINAL BYTES" {
		t.Fatalf("existing file after failed replace = %q (%v), want ORIGINAL BYTES", got, err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "Resume.pdf" {
		t.Fatalf("unexpected leftover files after failed replace: %v", entries)
	}
}

// Without hard links the name is still taken exclusively, so nothing is replaced.
func TestCopyWithoutHardLinksNeverReplaces(t *testing.T) {
	was := link
	t.Cleanup(func() { link = was })
	dir := t.TempDir()
	dst := filepath.Join(dir, "Resume.pdf")

	link = func(string, string) error { return errors.New("not supported") }
	if _, _, outcome, err := Copy(dir, "Resume.pdf", strings.NewReader("first"), Ask); err != nil || outcome != Saved {
		t.Fatalf("outcome = %v, %v", outcome, err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	// A file that appears after the first check.
	link = func(string, string) error {
		if err := os.WriteFile(dst, []byte("theirs"), 0o600); err != nil {
			t.Fatal(err)
		}
		return errors.New("not supported")
	}
	if _, _, outcome, err := Copy(dir, "Resume.pdf", strings.NewReader("second"), Ask); err != nil || outcome != Clash {
		t.Fatalf("outcome = %v, %v", outcome, err)
	}
	got, err := os.ReadFile(dst)
	entries, listErr := os.ReadDir(dir)
	if err != nil || listErr != nil || string(got) != "theirs" || len(entries) != 1 {
		t.Fatalf("after clash: %q, %v (%v, %v)", got, entries, err, listErr)
	}
}
