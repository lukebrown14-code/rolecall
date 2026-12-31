package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestFetchedAdsIgnoreThemselvesAndAreReadBounded(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, "../../../fixtures/workspace")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ref, err := s.SaveFetchedAd([]byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, store.FetchedAdsDir)
	ignore, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil || string(ignore) != "*\n" {
		t.Errorf(".gitignore = %q, %v", ignore, err)
	}
	if data, err := s.FetchedAd(ref); err != nil || string(data) != "{}" {
		t.Errorf("FetchedAd = %q, %v", data, err)
	}

	path := filepath.Join(dir, ref)
	if err := os.WriteFile(path, make([]byte, store.MaxFetchedAd+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FetchedAd(ref); !errors.Is(err, store.ErrNoFetchedAd) {
		t.Errorf("an oversized file: %v", err)
	}

	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if data, err := s.FetchedAd(ref); err == nil {
		t.Errorf("read %q through a link", data)
	}
}
