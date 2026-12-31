package private

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestOpenFolderListsAFolderAndFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	folder, link := filepath.Join(dir, "folder"), filepath.Join(dir, "link")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	names, err := f.Readdirnames(-1)
	if closeErr := f.Close(); err != nil || closeErr != nil || !slices.Equal(names, []string{"file"}) {
		t.Fatalf("names = %q, %v, %v", names, err, closeErr)
	}

	if runtime.GOOS == "windows" { // a junction needs no special rights
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, folder).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
	} else if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, filepath.Join(folder, "file")} {
		if f, err := OpenFolder(path); err == nil {
			_ = f.Close()
			t.Errorf("%s was opened as a folder", filepath.Base(path))
		}
	}
	// Nothing is left open: Windows would refuse this.
	if err := os.Rename(folder, folder+"-moved"); err != nil {
		t.Error(err)
	}
}
