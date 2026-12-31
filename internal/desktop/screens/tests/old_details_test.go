package screens_test

import (
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const oldDetailsHeading = "Old details Rolecall does not use (from meta.yml)"

func recordPage(folder string) string {
	return "/search?app=" + url.QueryEscape(strings.TrimPrefix(folder, "jobs/"))
}

// The Application page shows the old lines as plain text, word for word (#636).
func TestAnApplicationShowsItsOldDetails(t *testing.T) {
	t.Parallel()
	cases := []string{testenv.UnknownKeys, testenv.OddFollowUp}
	root := testenv.OldDetailsWorkspace(t, "../../../../fixtures", cases...)
	s := startLists(t, root)
	for folder, lines := range testenv.OldLines(cases...) {
		page := s.get(recordPage(folder), "")
		_, after, found := strings.Cut(page, oldDetailsHeading)
		_, after, opened := strings.Cut(after, `<pre class="prose plain old-details" hx-disable>`)
		text, _, closed := strings.Cut(after, "</pre>")
		if !found || !opened || !closed {
			t.Fatalf("%s: no old details on the page", folder)
		}
		if strings.Contains(text, "<") {
			t.Errorf("%s: a line is drawn as HTML: %q", folder, text)
		}
		if got, want := html.UnescapeString(text), strings.Join(lines, "\n"); got != want {
			t.Errorf("%s: shows %q, want %q", folder, got, want)
		}
	}
	plain := s.get(recordPage("jobs/Platform/thornwick-rail-maintenance-planner-2026-12-30"), "")
	if strings.Contains(plain, oldDetailsHeading) {
		t.Error("a record with no old details has the heading")
	}
}

func TestOldDetailsThatCannotBeReadAreSaidSo(t *testing.T) {
	t.Parallel()
	root := testenv.OldDetailsWorkspace(t, "../../../../fixtures", testenv.UnknownKeys)
	s := startLists(t, root)
	meta := filepath.Join(root, filepath.FromSlash(testenv.UnknownKeysFolder), "meta.yml")
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(meta, 0o700); err != nil {
		t.Fatal(err)
	}
	if page := html.UnescapeString(s.get(recordPage(testenv.UnknownKeysFolder), "")); !strings.Contains(page, "meta.yml can’t be read") {
		t.Error("the page does not say the old details cannot be read")
	}
}

// The first-open notice names a Track the import added, each folder it left out and each
// file with lines Rolecall does not use.
func TestTheFirstOpenNoticeNamesAddedTracksAndFoldersLeftOut(t *testing.T) {
	t.Parallel()
	root := testenv.OldDetailsWorkspace(t, "../../../../fixtures", testenv.UnlistedOnly, testenv.NoRecord, testenv.UnknownKeys)
	s := startLists(t, root)
	page := html.UnescapeString(s.get("/search", ""))
	for _, want := range []string{"Rolecall added these Tracks", "<code>" + testenv.UnlistedTrack + "</code>", "<li><code>" + testenv.NoRecordFolder + "</code></li>",
		"<li><code>" + testenv.UnknownKeysFolder + "/meta.yml</code></li>"} {
		if !strings.Contains(page, want) {
			t.Errorf("the notice does not say %q", want)
		}
	}
}

// A notice names 20 files and keeps the rest behind one line that opens them.
func TestTheFirstOpenNoticeListsEveryFile(t *testing.T) {
	t.Parallel()
	root := testenv.OldDetailsWorkspace(t, "../../../../fixtures")
	for i := range 22 {
		folder := filepath.Join(root, "jobs", "Platform", fmt.Sprintf("note-%02d", i))
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	page := html.UnescapeString(startLists(t, root).get("/search", ""))
	_, more, found := strings.Cut(page, "<details><summary>There are 2 more</summary>")
	more, _, _ = strings.Cut(more, "</details>")
	if !found || !strings.Contains(more, "jobs/Platform/note-21") {
		t.Errorf("the notice does not list the rest: %q", more)
	}
}
