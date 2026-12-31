package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFileCacheDetectsInPlaceRewriteAndCachesSettledFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, jdFile)
	s, err := openFolder(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("first"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	info1, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	has1, sum1, err := s.docInfo(path, info1)
	if err != nil || !has1 {
		t.Fatalf("first docInfo = %v, %v", has1, err)
	}

	// Same-length in-place overwrite within the settle window must not read stale bytes.
	if err := os.WriteFile(path, []byte("other"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	info2, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	has2, sum2, err := s.docInfo(path, info2)
	if err != nil || !has2 || sum2 == sum1 {
		t.Fatalf("in-place rewrite returned stale digest: has=%v same=%v err=%v", has2, sum2 == sum1, err)
	}

	// Once settled (older than fileCacheSettle), the cached digest is reused.
	old := time.Now().Add(-time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	info3, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	has3, sum3, err := s.docInfo(path, info3)
	if err != nil || !has3 || sum3 != sum2 {
		t.Fatalf("settled docInfo = %v, %v", has3, err)
	}
	s.cache.mu.RLock()
	cached := s.cache.files[path]
	s.cache.mu.RUnlock()
	if !fileMatches(cached.info, info3) {
		t.Fatal("expected settled file to match cache")
	}
}
