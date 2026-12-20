package screens_test

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const projectsFile = "# Projects\n\n## One\n\nbody\n"

var profileFileNames = []string{"projects.md", "writing-preferences.md", "phrasing-bank.md"}

// fileForm opens the editor for one Profile file: its POST address, the revision it read, and
// the page.
func fileForm(t *testing.T, s signed, name string) (action, was, page string) {
	t.Helper()
	page = s.get("/profile/file?file="+url.QueryEscape(name), "")
	return address(t, page, "hx-post", "/profile/file"), hiddenValue(t, page, "was"), page
}

// textareaText is what the editor's textarea holds once a browser has parsed it: the one
// newline right after the opening tag is dropped.
func textareaText(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<textarea[^>]*name="text"[^>]*>(.*?)</textarea>`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the page has no textarea: %s", page)
	}
	return html.UnescapeString(strings.TrimPrefix(m[1], "\n"))
}

func profileFile(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "profile", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProfileFilesEachHaveAnEditButtonAndTheCVsAndMasterDoNotGainOne(t *testing.T) {
	t.Parallel()
	files := map[string]string{"cv/general.md": "# Sam\n"}
	for _, name := range profileFileNames[:2] {
		files["profile/"+name] = "# " + name + "\n"
	}
	root := profileWorkspace(t, contactMaster, files)
	s := startLists(t, root)
	for _, name := range profileFileNames[:2] {
		page := s.get("/profile?file="+name, "")
		if !strings.Contains(page, `hx-get="`+s.base+`/profile/file?file=`+name+`"`) || !strings.Contains(page, ">Edit</button>") {
			t.Errorf("%s has no Edit button: %s", name, page)
		}
	}
	// A file that is not there yet is in the directory and can be made.
	page := s.get("/profile?file=phrasing-bank.md", "")
	if !strings.Contains(page, ">Create</button>") || !strings.Contains(page, `file?file=phrasing-bank.md`) {
		t.Errorf("a missing file has no Create button: %s", page)
	}
	if got := profileEntries(t, page)["phrasing-bank.md"]; got != "○" {
		t.Errorf("a missing file's mark = %q, want ○", got)
	}
	// The CV and the master profile are not made editable by this.
	if cv := s.get("/profile?cv=general", ""); strings.Contains(cv, "/profile/file") {
		t.Error("a CV is editable as a Profile file")
	}
	if master := s.get("/profile?file=master-profile.md", ""); strings.Contains(master, "/profile/file") {
		t.Error("master-profile.md is offered to the file editor")
	}
}

func TestProfileFileEditorHoldsTheWholeFileWithDiscardAndCancel(t *testing.T) {
	t.Parallel()
	text := "\n\n# Projects  \n\n\ttabbed <b>&amp;</b>\n\n\n"
	root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": text})
	s := startLists(t, root)
	_, _, page := fileForm(t, s, "projects.md")
	if got := textareaText(t, page); got != text {
		t.Errorf("the textarea holds %q, want the whole file %q", got, text)
	}
	for _, want := range []string{"Edit projects.md", ">Save file</button>", ">Cancel</button>", "Discard changes?", "data-discard", "Keep editing"} {
		if !strings.Contains(page, want) {
			t.Errorf("the editor does not show %q", want)
		}
	}
	if strings.Contains(page, "<b>&amp;</b>") {
		t.Error("the file's text is not escaped in the textarea")
	}
	// The newline after the opening tag is the parser's to drop, so a file that starts with
	// blank lines keeps them.
	if !strings.Contains(page, ">\n\n\n# Projects") {
		t.Errorf("the textarea does not protect a leading newline: %s", page)
	}
}

func TestProfileFileSaveIsByteExactAndUndoRestoresTheExactBytes(t *testing.T) {
	t.Parallel()
	for name, was := range map[string]string{
		"LF":       "# Projects\n\nOld.\n",
		"CRLF":     "# Projects\r\n\r\nOld.\r\n",
		"no final": "Old",
	} {
		t.Run(name, func(t *testing.T) {
			root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": was})
			s := startLists(t, root)
			action, rev, _ := fileForm(t, s, "projects.md")
			// A browser sends every break as CRLF and drops nothing else.
			typed := "# Projects\r\n\r\nNew  \r\n\r\n\ttabbed\r\n\r\n"
			done := s.form(action, url.Values{"text": {typed}, "was": {rev}})
			if !strings.Contains(done, "projects.md saved") || !strings.Contains(done, "Undo") {
				t.Fatalf("the answer: %s", done)
			}
			eol := "\n"
			if strings.Contains(was, "\r\n") {
				eol = "\r\n"
			}
			want := strings.ReplaceAll("# Projects\n\nNew  \n\n\ttabbed\n\n", "\n", eol)
			if got := profileFile(t, root, "projects.md"); got != want {
				t.Fatalf("projects.md = %q, want %q", got, want)
			}
			if got := masterProfile(t, root); got != contactMaster {
				t.Error("master-profile.md changed")
			}
			if b, err := os.ReadFile(filepath.Join(root, "profile", ".previous", "projects.md")); err != nil || string(b) != was {
				t.Errorf("the copy of what was replaced = %q, %v; want %q", b, err, was)
			}
			// Undo puts the exact bytes back, through the shared holder.
			undone := s.form(address(t, done, "hx-post", "/undo"), nil)
			if !strings.Contains(undone, "Profile · projects.md saved") {
				t.Errorf("the Undo answer: %s", undone)
			}
			if got := profileFile(t, root, "projects.md"); got != was {
				t.Fatalf("after Undo projects.md = %q, want %q", got, was)
			}
		})
	}
}

func TestProfileFileSaveOfTheSameTextWritesNothing(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": "a\nb\n"})
	s := startLists(t, root)
	action, rev, _ := fileForm(t, s, "projects.md")
	done := s.form(action, url.Values{"text": {"a\r\nb\r\n"}, "was": {rev}})
	if !strings.Contains(done, "No changes to projects.md") || strings.Contains(done, "Undo") {
		t.Errorf("the answer: %s", done)
	}
	if _, err := os.Lstat(filepath.Join(root, "profile", ".previous")); err == nil {
		t.Error("a save with no change kept a copy")
	}
}

func TestProfileFileUndoRefusesAFileThatChangedSince(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": "one\n"})
	s := startLists(t, root)
	action, rev, _ := fileForm(t, s, "projects.md")
	done := s.form(action, url.Values{"text": {"two\n"}, "was": {rev}})
	writeFile(t, filepath.Join(root, "profile", "projects.md"), "three, by hand\n")
	undone := s.form(address(t, done, "hx-post", "/undo"), nil)
	if !strings.Contains(undone, "Not undone") || !strings.Contains(undone, "profile/projects.md changed since") {
		t.Errorf("the Undo answer: %s", undone)
	}
	if got := profileFile(t, root, "projects.md"); got != "three, by hand\n" {
		t.Errorf("Undo overwrote a later change: %q", got)
	}
}

func TestProfileFileSaveRefusesAChangedFileAndKeepsTheDraft(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": projectsFile})
	s := startLists(t, root)
	action, rev, _ := fileForm(t, s, "projects.md")
	writeFile(t, filepath.Join(root, "profile", "projects.md"), projectsFile+"edited by hand\n")
	answer := s.form(action, url.Values{"text": {"my careful draft <&>"}, "was": {rev}})
	if !strings.Contains(answer, "profile/projects.md changed since you opened this") {
		t.Errorf("the refusal does not name the problem: %s", answer)
	}
	if got := textareaText(t, answer); got != "my careful draft <&>" {
		t.Errorf("the refusal keeps %q, not the draft", got)
	}
	if !strings.Contains(answer, `aria-invalid="true"`) || !strings.Contains(answer, "data-draft") {
		t.Error("the refused draft is not marked, so Cancel would not ask first")
	}
	if got := profileFile(t, root, "projects.md"); got != projectsFile+"edited by hand\n" {
		t.Fatalf("the changed file was overwritten: %q", got)
	}
	// A file that went, and one that appeared since the editor read none, are changes too.
	if err := os.Remove(filepath.Join(root, "profile", "projects.md")); err != nil {
		t.Fatal(err)
	}
	if answer := s.form(action, url.Values{"text": {"x"}, "was": {rev}}); !strings.Contains(answer, "changed since you opened this") {
		t.Errorf("a file that went: %s", answer)
	}
	if _, err := os.Lstat(filepath.Join(root, "profile", "projects.md")); err == nil {
		t.Error("a save for a file that went made it")
	}
}

func TestProfileFileEditorOnlyReachesTheThreeFilesByName(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{
		"cv/general.md": "# Sam\n", "profile/form-answers.yml": "schema: 1\n", "profile/other.md": "keep\n",
	})
	outside := filepath.Join(filepath.Dir(root), "escaped.md")
	s := startLists(t, root)
	_, rev, _ := fileForm(t, s, "projects.md")
	before := masterProfile(t, root)
	for _, name := range []string{
		"master-profile.md", "form-answers.yml", "other.md", "../cv/general.md", "../../escaped.md", outside,
		"/etc/passwd", "projects.md/", "./projects.md", `..\projects.md`, "PROJECTS.md", "projects.md%00",
		"projects.md\n", "", "%2e%2e%2fcv%2fgeneral.md", ".previous/projects.md", "<script>alert(1)</script>",
	} {
		get, page := s.fetch(s.base + "/profile/file?file=" + url.QueryEscape(name))
		if get.StatusCode != http.StatusOK || strings.Contains(page, "<textarea") || strings.Contains(page, "alert(1)") {
			t.Errorf("GET file=%q: %d %s", name, get.StatusCode, page)
		}
		res, page := s.post(s.base+"/profile/file?file="+url.QueryEscape(name), "application/x-www-form-urlencoded",
			strings.NewReader(url.Values{"text": {"pwned\n"}, "was": {rev}}.Encode()))
		if res.StatusCode != http.StatusNotFound || strings.Contains(page, "alert(1)") {
			t.Errorf("POST file=%q: %d %s", name, res.StatusCode, page)
		}
	}
	if _, err := os.Lstat(outside); err == nil {
		t.Error("a file was written outside the Workspace")
	}
	for name, want := range map[string]string{"cv/general.md": "# Sam\n", "profile/form-answers.yml": "schema: 1\n", "profile/other.md": "keep\n"} {
		if b, _ := os.ReadFile(filepath.Join(root, name)); string(b) != want {
			t.Errorf("%s was changed: %q", name, b)
		}
	}
	if got := masterProfile(t, root); got != before {
		t.Error("master-profile.md was written through the file editor")
	}
	if _, err := os.Lstat(filepath.Join(root, "profile", "projects.md")); err == nil {
		t.Error("projects.md was made by a request that named another file")
	}
	// A file parameter given twice is the first one, so a second name rides on nothing.
	res, _ := s.post(s.base+"/profile/file?file=nope.md&file=projects.md", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"text": {"x"}, "was": {rev}}.Encode()))
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("a doubled name: %d", res.StatusCode)
	}
}

func TestProfileFileEditorRefusesALinkAndNamesThePath(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	writeFile(t, outside, "not yours\n")
	root := profileWorkspace(t, contactMaster, nil)
	if err := os.Symlink(outside, filepath.Join(root, "profile", "projects.md")); err != nil {
		t.Fatal(err)
	}
	s := startLists(t, root)
	page := s.get("/profile/file?file=projects.md", "")
	if strings.Contains(page, "<textarea") || !strings.Contains(page, "profile/projects.md is a link") {
		t.Errorf("a linked file opens in the editor: %s", page)
	}
	res, answer := s.post(s.base+"/profile/file?file=projects.md", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"text": {"mine\n"}, "was": {""}}.Encode()))
	if res.StatusCode != http.StatusOK || !strings.Contains(answer, "profile/projects.md is a link") {
		t.Errorf("a save through a link: %d %s", res.StatusCode, answer)
	}
	if !strings.Contains(answer, "mine") {
		t.Error("the refusal does not keep the draft")
	}
	if b, _ := os.ReadFile(outside); string(b) != "not yours\n" {
		t.Errorf("the file behind the link changed: %q", b)
	}
}

func TestProfileFileEditorCreatesAMissingFileAndUndoRemovesIt(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, nil)
	s := startLists(t, root)
	action, rev, page := fileForm(t, s, "writing-preferences.md")
	if rev != "" || !strings.Contains(page, "Create writing-preferences.md") || !strings.Contains(page, ">Create file</button>") {
		t.Errorf("the editor for a missing file: rev %q %s", rev, page)
	}
	done := s.form(action, url.Values{"text": {"# Writing\r\n\r\nPlain.\r\n"}, "was": {rev}})
	if !strings.Contains(done, "writing-preferences.md created") {
		t.Fatalf("the answer: %s", done)
	}
	if got := profileFile(t, root, "writing-preferences.md"); got != "# Writing\n\nPlain.\n" {
		t.Errorf("the new file = %q", got)
	}
	if entries := profileEntries(t, s.get("/profile?file=writing-preferences.md", "")); entries["writing-preferences.md"] != "" {
		t.Errorf("the directory still marks the file as missing: %v", entries)
	}
	s.form(address(t, done, "hx-post", "/undo"), nil)
	if _, err := os.Lstat(filepath.Join(root, "profile", "writing-preferences.md")); !os.IsNotExist(err) {
		t.Errorf("Undo left the file the save made: %v", err)
	}
}

func TestProfileFileEditorRefusesWhatItCannotKeepExactly(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{
		"profile/projects.md": "a\r\nb\nc\n", "profile/writing-preferences.md": "a\xffb\n",
	})
	s := startLists(t, root)
	if page := s.get("/profile/file?file=projects.md", ""); strings.Contains(page, "<textarea") || !strings.Contains(page, "mixes LF and CRLF") {
		t.Errorf("a file of mixed endings opens: %s", page)
	}
	if page := s.get("/profile/file?file=writing-preferences.md", ""); strings.Contains(page, "<textarea") || !strings.Contains(page, "profile/writing-preferences.md has to be plain UTF-8") {
		t.Errorf("a non-UTF-8 file opens: %s", page)
	}
	// Text with a NUL is refused, and nothing is written.
	action, rev, _ := fileForm(t, s, "phrasing-bank.md")
	answer := s.form(action, url.Values{"text": {"a\x00b"}, "was": {rev}})
	if !strings.Contains(answer, "has to be plain UTF-8") {
		t.Errorf("text with a NUL is not refused: %s", answer)
	}
	if _, err := os.Lstat(filepath.Join(root, "profile", "phrasing-bank.md")); err == nil {
		t.Error("text with a NUL was written")
	}
}

func TestProfileFileSaveWithNoTextOrAnOversizedBodyWritesNothing(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": "keep\n"})
	s := startLists(t, root)
	action, rev, _ := fileForm(t, s, "projects.md")
	// No text field at all is not an empty file.
	res, _ := s.post(action, "application/x-www-form-urlencoded", strings.NewReader(url.Values{"was": {rev}}.Encode()))
	if res.StatusCode == http.StatusOK {
		t.Error("a save with no text was accepted")
	}
	// Past the body limit the form cannot be read: that is refused, not saved as empty.
	res, _ = s.post(action, "application/x-www-form-urlencoded", strings.NewReader("was="+rev+"&text="+strings.Repeat("a", 2<<20)))
	if res.StatusCode == http.StatusOK {
		t.Error("an oversized save was accepted")
	}
	// Text over the file limit but inside the body limit is refused with the draft kept.
	big := strings.Repeat("a", 300<<10)
	answer := s.form(action, url.Values{"text": {big}, "was": {rev}})
	if !strings.Contains(answer, "256 KiB") || !strings.Contains(answer, big[:100]) {
		t.Errorf("an over-long text is not refused with its draft: %.300s", answer)
	}
	if got := profileFile(t, root, "projects.md"); got != "keep\n" {
		t.Errorf("projects.md = %q", got)
	}
}

func TestProfileFileHostileContentIsEscapedEverywhere(t *testing.T) {
	t.Parallel()
	hostile := "# <script>alert(1)</script>\n\n</textarea><img src=x onerror=alert(2)>\n\n[x](javascript:alert(3))\n"
	root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": hostile})
	s := startLists(t, root)
	if strings.Contains(s.get("/profile?file=projects.md", ""), "javascript:") {
		t.Error("a javascript: link is drawn")
	}
	for _, page := range []string{s.get("/profile?file=projects.md", ""), s.get("/profile/file?file=projects.md", "")} {
		for _, bad := range []string{"<script>alert", "<img src=x", `href="javascript:`} {
			if strings.Contains(page, bad) {
				t.Errorf("the page draws %q raw", bad)
			}
		}
	}
	_, _, page := fileForm(t, s, "projects.md")
	if got := textareaText(t, page); got != hostile {
		t.Errorf("the editor does not hold the hostile file as text: %q", got)
	}
}
