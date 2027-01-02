package screens_test

import (
	"bytes"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// upload sends one file as the browser's form does, under exactly the name given.
func (s signed) upload(target, filename string, content []byte) string {
	s.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	part, err := w.CreatePart(header)
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		s.t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		s.t.Fatal(err)
	}
	res, page := s.post(target, w.FormDataContentType(), &buf)
	if res.StatusCode != http.StatusOK {
		s.t.Fatalf("upload: status %d: %s", res.StatusCode, page)
	}
	return page
}

// files is the names in a folder, or nil when it is not there.
func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// attachAt is where the draft's Document takes a file, read from the page as it is now.
func attachAt(t *testing.T, s signed, document string) string {
	t.Helper()
	for _, a := range addresses(s.get("/drafts", ""), "hx-post", "/files/attach") {
		if strings.Contains(a, "document="+document) {
			return a
		}
	}
	t.Fatalf("no place to attach a %s", document)
	return ""
}

func TestAttachReplaceRemoveAndUndo(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	slot := filepath.Join(root, "jobs", "SWE", "fern", "attached", "resume")
	held := func() (string, string) {
		names := files(t, slot)
		if len(names) == 0 {
			return "", ""
		}
		b, err := os.ReadFile(filepath.Join(slot, names[0]))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(names, ","), string(b)
	}
	s := startLists(t, root)
	if page := s.get("/drafts", ""); !strings.Contains(page, `aria-label="0 files of 2 Documents to send"`) || !strings.Contains(page, "your AI client builds it") {
		t.Fatal("an empty record does not say what is missing")
	}

	first := attachAt(t, s, "resume")
	done := s.upload(first, "Sam résumé.md", []byte("# One\n"))
	if name, text := held(); name != "Sam résumé.md" || text != "# One\n" {
		t.Fatalf("attached %q %q", name, text)
	}
	if !strings.Contains(done, "Resume attached") || !strings.Contains(done, "Fern Systems · Resume attached") {
		t.Errorf("the answer: %s", done)
	}
	if page := s.get("/drafts", ""); !strings.Contains(page, `aria-label="1 file of 2 Documents to send"`) {
		t.Error("the attached file is not counted")
	}
	// The page that drew the empty slot is out of date now.
	if stale := s.upload(first, "Other.md", []byte("x")); !strings.Contains(stale, "changed since this page was drawn") {
		t.Errorf("a stale attach: %s", stale)
	}

	replaced := s.upload(attachAt(t, s, "resume"), "Two.txt", []byte("two"))
	if name, _ := held(); name != "Two.txt" {
		t.Fatalf("after replace %q", name)
	}
	s.form(address(t, replaced, "hx-post", "/undo"), nil)
	if name, text := held(); name != "Sam résumé.md" || text != "# One\n" {
		t.Errorf("undo of replace gives %q %q", name, text)
	}

	_, question := s.fetch(address(t, s.get("/drafts", ""), "hx-get", "/files/remove"))
	if !strings.Contains(question, "Sam résumé.md will be detached from Fern Systems.") {
		t.Errorf("the question: %s", question)
	}
	removed := s.form(address(t, question, "hx-post", "/files/remove"), nil)
	if name, _ := held(); name != "" {
		t.Fatalf("not removed: %q", name)
	}
	undo := address(t, removed, "hx-post", "/undo")
	if page := s.get("/drafts", ""); !strings.Contains(page, html.EscapeString("Fern Systems · Resume removed")) {
		t.Error("the Undo is not kept in the spine")
	}
	s.form(undo, nil)
	if name, text := held(); name != "Sam résumé.md" || text != "# One\n" {
		t.Errorf("undo of remove gives %q %q", name, text)
	}

	// Undo of the first attach takes the file away, unless it changed since.
	again := s.upload(attachAt(t, s, "cover-letter"), "Letter.txt", []byte("hello"))
	letter := filepath.Join(root, "jobs", "SWE", "fern", "attached", "cover-letter")
	writeFile(t, filepath.Join(letter, "Letter.txt"), "edited by hand, longer than before")
	if answer := s.form(address(t, again, "hx-post", "/undo"), nil); !strings.Contains(answer, "changed since") {
		t.Errorf("undo over a changed file: %s", answer)
	}
	if !slices.Equal(files(t, letter), []string{"Letter.txt"}) {
		t.Error("the changed file was taken away")
	}
}

func TestUploadsThatAreRefused(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s := startLists(t, root)
	to := attachAt(t, s, "resume")
	for _, c := range []struct {
		name, filename string
		content        []byte
		why            string
	}{
		{"a path", "../../../escape.pdf", []byte("x"), "it holds one of"},
		{"a Windows path", `..\escape.pdf`, []byte("x"), "it holds one of"},
		{"a hidden name", ".profile.pdf", []byte("x"), "it starts with a dot"},
		{"a disguised ending", "cv\u202efdp.pdf", []byte("x"), "cannot be seen"},
		{"markup", "<img src=x onerror=alert(1)>.pdf", []byte("x"), "it holds one of"},
		{"a program", "resume.exe", []byte("x"), "only PDF, Word"},
		{"nothing", "resume.pdf", nil, "the file is empty"},
		{"a byte too many", "resume.pdf", make([]byte, store.MaxAttachedSize+1), "larger than 20 MB"},
		{"far too many", "resume.pdf", make([]byte, store.MaxAttachedSize+(2<<20)), "larger than 20 MB"},
	} {
		answer := s.upload(to, c.filename, c.content)
		if !strings.Contains(answer, "Not attached: ") || !strings.Contains(html.UnescapeString(answer), c.why) {
			t.Errorf("%s: %s", c.name, answer)
		}
		if strings.Contains(answer, "<img") {
			t.Errorf("%s: the name is drawn as markup", c.name)
		}
	}
	// What opening the Workspace made (the database, its lock, the copy of the original
	// files) is not an upload.
	var made []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".rolecall-original" {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() != "meta.yml" && d.Name() != "workspace.json" && d.Name() != ".rolecall-lock" && !strings.HasPrefix(d.Name(), "rolecall.sqlite") {
			made = append(made, path)
		}
		return nil
	})
	if err != nil || len(made) != 0 {
		t.Errorf("a refused upload left %v (%v)", made, err)
	}
}

func TestDownloadsAreFilesAndOnlyListedOnes(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", `title: Platform Engineer
company: Fern Systems
track: SWE
status_log:
  - {status: Applied, at: 2026-10-03T01:00:00Z}
`, map[string]string{
		"attached/resume/Sam résumé.txt":      "attached",
		"attached/cover-letter/page.md":       "<script>alert(1)</script>",
		"out/Sam Resume Fern.pdf":             "%PDF built",
		"out/Sam Fern Cover Letter.pdf":       "%PDF letter",
		"sent/manifest.yml":                   "schema: 1\nat: 2026-10-03T01:00:00Z\n",
		"sent/attached/resume/Sam résumé.txt": "attached",
		"sent/resume.md":                      "# sent\n",
		"notes.md":                            "private",
	}})
	s := startLists(t, root)
	// A Workspace opens only when its folders hold no links, so this one comes after.
	outside := filepath.Join(t.TempDir(), "outside.pdf")
	writeFile(t, outside, "OUTSIDE")
	folder := filepath.Join(root, "jobs", "SWE", "fern")
	if err := os.Symlink(outside, filepath.Join(folder, "out", "Linked Resume.pdf")); err != nil {
		t.Fatal(err)
	}
	record := pane(t, s.get("/pipeline", ""))
	for _, want := range []string{"Submitted files", "Sent 3 Oct", "Read only", "Working files"} {
		if !strings.Contains(record, want) {
			t.Errorf("the record lacks %q", want)
		}
	}
	if strings.Count(record, "Read only") != 1 {
		t.Error("the submitted files should have a single Read only label")
	}
	recent := between(t, record, `<ol class="history recent-history">`, "</ol>")
	says(t, recent, `class="history-date">3 Oct</span>`, "<strong>Submitted files</strong>", "Sam résumé.txt")
	says(t, record, `aria-label="Download Sam résumé.txt, submitted"`)

	_, all := s.fetch(address(t, record, "hx-get", "/files/all"))
	got := map[string]string{}
	for _, link := range append(addresses(record, "href", "/files/download"), addresses(all, "href", "/files/download")...) {
		res, content := s.fetch(link)
		if strings.Contains(link, "Linked") {
			if res.StatusCode != http.StatusNotFound || strings.Contains(content, "OUTSIDE") {
				t.Errorf("a linked PDF is served: %d", res.StatusCode)
			}
			continue
		}
		disposition, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
		if res.StatusCode != http.StatusOK || err != nil || disposition != "attachment" {
			t.Fatalf("%s: status %d, disposition %q", link, res.StatusCode, res.Header.Get("Content-Disposition"))
		}
		if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%s: headers %v", link, res.Header)
		}
		got[params["filename"]] = content
	}
	for name, content := range map[string]string{"Sam résumé.txt": "attached", "Sam Resume Fern.pdf": "%PDF built",
		"Sam Fern Cover Letter.pdf": "%PDF letter", "page.md": "<script>alert(1)</script>", "resume.md": "# sent\n"} {
		if got[name] != content {
			t.Errorf("%s downloads %q", name, got[name])
		}
	}

	// An attached Markdown file is read as a document, never run.
	_, read := s.fetch(s.base + "/files/read?app=SWE%2Ffern&document=cover-letter")
	if strings.Contains(read, "<script") || !strings.Contains(read, "&lt;script&gt;") {
		t.Errorf("reading an attached file: %s", read)
	}

	// Nothing but what a listing holds can be named.
	for _, q := range []string{
		"kind=pdf&name=..%2Fnotes.md", "kind=pdf&name=notes.md", "kind=sent&file=notes.md", "kind=sent&file=sent%2F..%2Fnotes.md",
		"kind=sent&file=sent%2Fmanifest.yml", "kind=attached&document=..", "kind=attached&document=", "kind=other&name=notes.md",
	} {
		if res, content := s.fetch(s.base + "/files/download?app=SWE%2Ffern&" + q); res.StatusCode != http.StatusNotFound || strings.Contains(content, "private") {
			t.Errorf("%s: status %d", q, res.StatusCode)
		}
	}
	if res, _ := s.fetch(s.base + "/files/read?app=SWE%2Ffern&name=meta.yml"); res.StatusCode != http.StatusNotFound {
		t.Errorf("meta.yml can be read: %d", res.StatusCode)
	}
}

func TestAnIDOutsideJobsOpensNothing(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	elsewhere := t.TempDir()
	writeFile(t, filepath.Join(elsewhere, "meta.yml"), "schema: 1\n"+draftMeta)
	writeFile(t, filepath.Join(elsewhere, "out", "Away Resume.pdf"), "AWAY")
	s := startLists(t, root)
	// A Workspace opens only when its folders hold no links, so this one comes after.
	if err := os.Symlink(elsewhere, filepath.Join(root, "jobs", "SWE", "away")); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"SWE/away", "../..", "SWE/../..", "/etc", "SWE/fern/out", "_archive/x", `SWE\fern`} {
		q := "app=" + url.QueryEscape(id)
		for _, target := range []string{"/files/download?kind=pdf&name=Away+Resume.pdf&", "/files/all?", "/files/read?name=jd.md&", "/record/ad?", "/record/note?"} {
			if res, content := s.fetch(s.base + target + q); res.StatusCode != http.StatusNotFound || strings.Contains(content, "AWAY") {
				t.Errorf("%s with %q: status %d", target, id, res.StatusCode)
			}
		}
		s.upload(s.base+"/files/attach?document=resume&"+q, "x.pdf", []byte("x"))
		res, _ := s.post(s.base+"/record/note?"+q, "application/x-www-form-urlencoded", io.NopCloser(strings.NewReader("note=x")))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("a note for %q: status %d", id, res.StatusCode)
		}
	}
	if got := files(t, elsewhere); !slices.Equal(got, []string{"meta.yml", "out"}) {
		t.Errorf("written outside jobs/: %v", got)
	}
}

func TestWorkingFilesCollapseWithAnOlderBuild(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/sample", bulkMeta("Applied", "Acme"), map[string]string{
		"out/Ada Resume Role.pdf":        "older",
		"out/resume-acme.pdf":            "resume",
		"sent/out/resume-acme.pdf":       "resume",
		"out/cover-letter-acme.pdf":      "letter",
		"sent/out/cover-letter-acme.pdf": "letter",
		"sent/manifest.yml":              "schema: 1\nat: 2026-10-03T01:00:00Z\n",
	}})
	at := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, "jobs", "SWE", "sample", "out", "Ada Resume Role.pdf"), at, at); err != nil {
		t.Fatal(err)
	}
	s := startLists(t, root)
	says(t, pane(t, s.get("/pipeline", "")), "Same as submitted")
}

func TestWorkingFilesCollapseOnlyForVerifiedMatches(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, letter, contents string
		match                  bool
	}{
		{"same", "attached/cover-letter/Letter.pdf", "sent", true},
		{"edited", "attached/cover-letter/Letter.pdf", "new", false},
		{"mixed-edited", "out/Ada Cover Letter Role.pdf", "edit", false},
		{"mixed-same", "out/Ada Cover Letter Role.pdf", "sent", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"attached/resume/Resume.pdf":      "resume",
				"sent/attached/resume/Resume.pdf": "resume",
				"sent/manifest.yml":               "schema: 1\nat: 2026-10-03T01:00:00Z\n",
				"sent/" + tc.letter:               "sent",
				tc.letter:                         tc.contents,
			}
			root := workspaceWith(t, record{"SWE/sample", bulkMeta("Applied", "Fictional Employer"), files})
			s := startLists(t, root)
			page := pane(t, s.get("/pipeline", ""))
			says(t, page, "Working files", "Submitted files")
			if strings.Contains(page, `id="working-files"`) != tc.match || strings.Contains(page, "Same as submitted") != tc.match {
				t.Errorf("expected collapsed working files = %v", tc.match)
			}
		})
	}
}
