package screens

import (
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestSafeDownloadNameAndAttachmentHeaderMatch(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"Sam résumé.pdf", "Sam résumé.pdf"},
		{"../escape.pdf", "_escape.pdf"},
		{`..\escape.pdf`, "_escape.pdf"},
		{"a/b/c.pdf", "a_b_c.pdf"},
		{".hidden.pdf", "hidden.pdf"},
		{"...dots.pdf", "dots.pdf"},
		{"..", "download"},
		{"   ", "download"},
		{"", "download"},
		{"cv\u202efdp.pdf", "cvfdp.pdf"},
		{`bad:name*with?"<>|chars.pdf`, "bad_name_with_____chars.pdf"},
		{"line\nbreak\x00.pdf", "line break.pdf"},
	}
	for _, tc := range cases {
		got := safeDownloadName(tc.raw)
		if got != tc.want {
			t.Errorf("safeDownloadName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if strings.ContainsAny(got, `/\`) || strings.HasPrefix(got, ".") {
			t.Errorf("safeDownloadName(%q) = %q is unsafe", tc.raw, got)
		}
		disp, params, err := mime.ParseMediaType(attachmentHeader(tc.raw))
		if err != nil || disp != "attachment" || params["filename"] != got {
			t.Errorf("attachmentHeader(%q) = %q (params=%v, err=%v), want filename %q", tc.raw, attachmentHeader(tc.raw), params, err, got)
		}
	}
}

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
	_, _, _, err := copyToDownloads(dir, "Resume.pdf", &failingReader{prefix: []byte("%PDF-partial"), err: boom}, downloadAsk)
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
	_, _, _, err = copyToDownloads(dir, "Resume.pdf", &failingReader{prefix: []byte("PARTIAL"), err: boom}, downloadReplace)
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

func TestRevealRegistryIsBoundedAndDefensive(t *testing.T) {
	reg := newRevealRegistry()
	if tok := reg.register(); tok != "" {
		t.Fatalf("empty register returned %q", tok)
	}
	tokens := make([]string, 0, revealMaxEntries+5)
	for i := range revealMaxEntries + 5 {
		tokens = append(tokens, reg.register("/tmp/file-"+strconv.Itoa(i)+".pdf"))
	}
	for i := range 5 {
		if _, ok := reg.lookup(tokens[i]); ok {
			t.Errorf("evicted token %d still resolved", i)
		}
	}
	latest := tokens[len(tokens)-1]
	paths, ok := reg.lookup(latest)
	if !ok || !slices.Equal(paths, []string{"/tmp/file-" + strconv.Itoa(revealMaxEntries+4) + ".pdf"}) {
		t.Fatalf("latest lookup = (%v, %v)", paths, ok)
	}
	paths[0] = "/tmp/mutated"
	again, _ := reg.lookup(latest)
	if again[0] == "/tmp/mutated" {
		t.Error("lookup did not return a defensive copy")
	}
	var _ io.Reader = &failingReader{}
}

func TestDownloadBatchRegistryIsBoundedAndSingleUse(t *testing.T) {
	reg := newDownloadBatchRegistry()
	if tok := reg.put(nil); tok != "" {
		t.Fatalf("nil batch put returned %q", tok)
	}
	if _, ok := reg.take(""); ok {
		t.Fatal("empty token resolved")
	}
	if _, ok := reg.take("unknown"); ok {
		t.Fatal("unknown token resolved")
	}
	tokens := make([]string, 0, batchMaxEntries+4)
	for i := range batchMaxEntries + 4 {
		tokens = append(tokens, reg.put(&downloadBatch{index: i}))
	}
	for i := range 4 {
		if _, ok := reg.take(tokens[i]); ok {
			t.Errorf("evicted batch token %d still resolved", i)
		}
	}
	latest := tokens[len(tokens)-1]
	b, ok := reg.take(latest)
	if !ok || b.index != batchMaxEntries+3 {
		t.Fatalf("latest take = (%+v, %v)", b, ok)
	}
	if _, again := reg.take(latest); again {
		t.Error("batch token resolved twice after take")
	}
}

func TestBatchSummaryMessage(t *testing.T) {
	cases := []struct {
		saved, replaced, skipped []string
		stopped                  bool
		want                     string
	}{
		{saved: []string{"A.pdf", "B.pdf"}, want: "Saved A.pdf, B.pdf"},
		{saved: []string{"A.pdf"}, skipped: []string{"B.pdf"}, want: "Saved A.pdf · Skipped B.pdf"},
		{saved: []string{"B.pdf"}, replaced: []string{"A.pdf"}, skipped: []string{"C.pdf"}, want: "Saved B.pdf · Replaced A.pdf · Skipped C.pdf"},
		{saved: []string{"A.pdf"}, stopped: true, want: "Saved A.pdf · Stopped"},
		{stopped: true, want: "Stopped · No files copied"},
		{skipped: []string{"A.pdf", "B.pdf"}, want: "Skipped A.pdf, B.pdf"},
	}
	for _, tc := range cases {
		if got := batchSummaryMessage(tc.saved, tc.replaced, tc.skipped, tc.stopped); got != tc.want {
			t.Errorf("batchSummaryMessage(%v, %v, %v, %v) = %q, want %q", tc.saved, tc.replaced, tc.skipped, tc.stopped, got, tc.want)
		}
	}
}
