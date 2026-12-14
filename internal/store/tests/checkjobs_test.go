package store_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestBrokenFolders(t *testing.T) {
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
