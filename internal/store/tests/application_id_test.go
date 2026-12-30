package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func idWorkspace(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root, outside = filepath.Join(base, "workspace"), filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "jobs", "SWE", "acme"), filepath.Join(root, "jobs", "SWE", "bare"), filepath.Join(root, "profile"), outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{filepath.Join(root, "jobs", "SWE", "acme", "meta.yml"), filepath.Join(root, "profile", "meta.yml"), filepath.Join(outside, "meta.yml")} {
		if err := os.WriteFile(file, []byte("schema: 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, outside
}

func TestResolveApplicationID(t *testing.T) {
	t.Parallel()
	root, _ := idWorkspace(t)
	folder, err := store.ResolveApplicationID(root, "SWE/acme")
	if err != nil || folder != filepath.Join(root, "jobs", "SWE", "acme") {
		t.Fatalf("SWE/acme = %q, %v", folder, err)
	}
	for id, want := range map[string]store.PathProblem{
		"": store.PathInvalid, "/etc/passwd": store.PathInvalid, `SWE\acme`: store.PathInvalid,
		"SWE": store.PathInvalid, "SWE/acme/more": store.PathInvalid, "../profile": store.PathInvalid,
		"SWE/..": store.PathInvalid, "SWE/.": store.PathInvalid, "SWE//": store.PathInvalid,
		"SWE/nothing": store.PathMissing, "SWE/bare": store.PathMissing, "SWE/ac\x00me": store.PathUnreadable,
	} {
		folder, err := store.ResolveApplicationID(root, id)
		var problem *store.PathError
		if folder != "" || !errors.As(err, &problem) || problem.Problem != want && runtime.GOOS != "windows" {
			t.Errorf("%q = %q, %v; want refused with problem %d", id, folder, err, want)
		}
	}
}

func TestNoLinkLeadsAnIDOutsideJobs(t *testing.T) {
	t.Parallel()
	root, outside := idWorkspace(t)
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, "jobs", "SWE", name)); err != nil {
			t.Skip("this system makes no symlinks:", err)
		}
	}
	link(outside, "out")
	link(filepath.Join(root, "profile"), "profile")
	for _, id := range []string{"SWE/out", "SWE/profile"} {
		if folder, err := store.ResolveApplicationID(root, id); err == nil {
			t.Errorf("%s resolves to %q", id, folder)
		}
	}

	acme := filepath.Join(root, "jobs", "SWE", "acme")
	if !store.MetaInJobs(root, acme) {
		t.Error("a plain meta.yml is not in jobs/")
	}
	if err := os.Remove(filepath.Join(acme, "meta.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "meta.yml"), filepath.Join(acme, "meta.yml")); err != nil {
		t.Fatal(err)
	}
	if store.MetaInJobs(root, acme) {
		t.Error("a meta.yml linked from outside counts as in jobs/")
	}
}
