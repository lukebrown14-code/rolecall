package store_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestBrokenFolders(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, "jobs", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	application := func(name, extra, status, jd string) {
		write("SWE/"+name+"/meta.yml", "schema: 1\ntitle: T\ncompany: C\ntrack: SWE\n"+extra+
			"status_log:\n  - {status: "+status+", at: 2026-01-01}\n")
		if jd != "" {
			write("SWE/"+name+"/jd.md", jd)
		}
	}
	application("fine", "fit: \"Good\"\n", "Lead", "The ad\n")
	application("empty", "", "Lead", "  \n")
	application("judged-blind", "fit: \"Strong\"\n", "Lead", "")
	application("shared-a", "url: https://jobs.example.test/1\n", "Lead", "The ad\n")
	application("shared-b", "url: https://jobs.example.test/1?utm_source=x\n", "Applied", "The ad\n")
	application("shared-c", "url: https://jobs.example.test/1\n", "Dismissed", "")
	application("search", "url: https://jobs.example.test/search?q=dev\n", "Lead", "The ad\n")
	write("SWE/orphan/jd.md", "The ad\n")
	write("SWE/.hidden/jd.md", "The ad\n")
	write("_archive/old/jd.md", "The ad\n")
	write("manual-sweeps/one/searches.json", "[]")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	got, err := s.BrokenFolders()

	if err != nil {
		t.Fatal(err)
	}
	want := []store.BrokenFolder{
		{Folder: "jobs/SWE/empty", Problem: "jd.md is empty"},
		{Folder: "jobs/SWE/judged-blind", Problem: "jd.md is empty but fit is Strong: the verdict never saw the ad"},
		{Folder: "jobs/SWE/orphan", Problem: "no meta.yml, so it is not an Application"},
		{Folder: "jobs/SWE/search", Problem: "url is a page of search results, not the ad"},
		{Folder: "jobs/SWE/shared-b", Problem: "same ad URL as jobs/SWE/shared-a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %+v\nwant %+v", got, want)
	}
}

// A track or Application folder that is a symlink is named, never followed: wherever it leads,
// it is not read, and an Application behind it would break the check if it were.
func TestBrokenFoldersNamesSymlinks(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	// Applications with no jd.md: followed, each would be reported as "jd.md is empty".
	for _, dir := range []string{
		filepath.Join(outside, "app"),                  // a linked Application folder
		filepath.Join(outside, "track", "app"),         // a linked track
		filepath.Join(root, "jobs", "SWE", "real"),     // a link that stays inside the Workspace
		filepath.Join(root, "jobs", "SWE", "stranger"), // a hidden-name link is skipped like any dot folder
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		meta := "schema: 1\ntitle: T\ncompany: C\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-01-01}\n"
		if err := os.WriteFile(filepath.Join(dir, "meta.yml"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, "jobs", name)); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
	}
	link(filepath.Join(outside, "app"), "SWE/linked")
	link(filepath.Join(root, "jobs", "SWE", "real"), "SWE/inside")
	link(filepath.Join(root, "jobs", "SWE", "stranger"), "SWE/.hidden")
	link(filepath.Join(outside, "track"), "Ext")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	got, err := s.BrokenFolders()

	if err != nil {
		t.Fatal(err)
	}
	want := []store.BrokenFolder{
		{Folder: "jobs/Ext", Problem: "symlink, not read"},
		{Folder: "jobs/SWE/inside", Problem: "symlink, not read"},
		{Folder: "jobs/SWE/linked", Problem: "symlink, not read"},
		{Folder: "jobs/SWE/real", Problem: "jd.md is empty"},
		{Folder: "jobs/SWE/stranger", Problem: "jd.md is empty"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %+v\nwant %+v", got, want)
	}
}

// A jobs/ that is a symlink is one finding naming it, and what it leads to is not read:
// the Applications behind it would otherwise be checked as if they were in the Workspace.
func TestBrokenFoldersNamesASymlinkedJobsFolder(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	app := filepath.Join(outside, "SWE", "app")
	if err := os.MkdirAll(app, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "meta.yml"), []byte("schema: 1\ntitle: T\ncompany: C\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-01-01}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "jobs")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	got, err := s.BrokenFolders()

	if err != nil {
		t.Fatal(err)
	}
	if want := []store.BrokenFolder{{Folder: "jobs", Problem: "symlink, not read"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("findings = %+v\nwant %+v", got, want)
	}
}
