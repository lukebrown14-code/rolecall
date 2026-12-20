package screens_test

import (
	"html"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// profileWorkspace is a temp Workspace whose Profile is master, with the other files given.
// Files are written in name order, so a built PDF named after its CV is newer than it.
func profileWorkspace(t *testing.T, master string, files map[string]string) string {
	t.Helper()
	root := workspaceWith(t)
	if master != "" {
		writeFile(t, filepath.Join(root, "profile", "master-profile.md"), master)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), files[name])
	}
	return root
}

func masterProfile(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "profile", "master-profile.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const contactMaster = `# Me

## Contact

| Field | Value |
| :-- | :-- |
| Name | Sam Rivers |
| Email | sam@example.test |

## Experience

### One

### Two

## Key Skills keyword pool

Go, SQL, Docker

## Facts that are NOT available

- No Kubernetes
`

// profileEntries is the directory as name → mark or count.
func profileEntries(t *testing.T, page string) map[string]string {
	t.Helper()
	dir := between(t, page, `<nav class="directory"`, `</nav>`)
	re := regexp.MustCompile(`<span class="profile-entry-name">([^<]*)</span>\s*<span class="profile-entry-mark[^"]*">([^<]*)`)
	out := map[string]string{}
	for _, m := range re.FindAllStringSubmatch(dir, -1) {
		out[html.UnescapeString(m[1])] = html.UnescapeString(m[2])
	}
	return out
}

// sectionForm reads the edit form for a section: its POST action and the revision it read.
func sectionForm(t *testing.T, s signed, index string) (string, string) {
	t.Helper()
	form := s.get("/profile/section?section="+index, "")
	return address(t, form, "hx-post", "/profile/section"), hiddenValue(t, form, "was")
}

func TestProfileDirectoryListsSectionsCountsAndFiles(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{
		"profile/projects.md": "# Projects\n\n## One\n\nbody\n",
	})
	s := startLists(t, root)
	page := s.get("/profile", "")
	sheet := between(t, page, `<div class="desk-sheet">`, "</aside>")
	says(t, sheet, `id="profile-main"`, `aria-label="Profile files"`, `id="profile-rail"`, "<h2>Attachments</h2>")
	entries := profileEntries(t, page)
	for name, want := range map[string]string{
		"Contact": "✓", "Experience": "2", "Key Skills": "3", "Never claim": "1", "projects.md": "",
	} {
		if got := entries[name]; got != want {
			t.Errorf("%s mark = %q, want %q", name, got, want)
		}
	}
	if _, ok := entries["Facts that are NOT available"]; ok {
		t.Error("the long heading is not shortened in the directory")
	}
	// The content pane keeps the heading as written.
	if body := s.get("/profile?section=2", ""); !strings.Contains(body, "<h2>Key Skills keyword pool</h2>") {
		t.Error("the content pane does not keep the heading as written")
	}
	if !strings.Contains(page, "Refresh") {
		t.Error("Profile keeps no Rescan")
	}
}

func TestProfileDirectoryMarksTheDisplayedDestination(t *testing.T) {
	root := profileWorkspace(t, contactMaster, map[string]string{
		"profile/projects.md": "# Projects\n",
		"cv/general.md":       "# Sam\n",
	})
	importWorkspace(t, root)
	r := startWithStore(t, migratedSettings(t, root))
	s := signed{r, r.signIn()}
	currentLink := regexp.MustCompile(`<a[^>]*href="([^"]*)"[^>]*aria-current="page"[^>]*>`)
	for _, tc := range []struct{ query, current, heading string }{
		{"?view=onboarding", "?view=onboarding", "Build your Profile"},
		{"?view=evidence", "?view=evidence", "Professional evidence"},
		{"?view=answers", "?view=answers", "Reusable answers"},
		{"?view=private", "?view=private", "Private context"},
		{"?view=private&section=1", "?view=private", "Private context"},
		{"?view=document", "?view=document", "Profile history"},
		{"", "", "Contact"},
		{"?section=0", "", "Contact"},
		{"?section=1", "?section=1", "Experience"},
		{"?file=projects.md", "?file=projects.md", "projects.md"},
		{"?file=phrasing-bank.md", "?file=phrasing-bank.md", "phrasing-bank.md"},
		{"?cv=general", "?cv=general", "general.md"},
		{"?section=99", "", "Contact"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			page := s.get("/profile"+tc.query, "")
			nav := between(t, page, `<nav class="directory"`, `</nav>`)
			want := s.base + "/profile" + tc.current
			wide, narrow, _ := strings.Cut(nav, `<details id="profile-directory"`)
			wantToolsOpen := strings.HasPrefix(tc.current, "?view=")
			if toolsOpen := strings.Contains(wide, `<details class="profile-directory-tools" open>`); toolsOpen != wantToolsOpen {
				t.Errorf("setup and evidence is open = %v, want %v", toolsOpen, wantToolsOpen)
			}
			for _, version := range []string{wide, narrow} {
				matches := currentLink.FindAllStringSubmatch(version, -1)
				if len(matches) != 1 || html.UnescapeString(matches[0][1]) != want {
					t.Errorf("current links = %q, want only %q", matches, want)
				}
			}
			summary := between(t, narrow, "<summary>", "</summary>")
			if !strings.Contains(summary, `class="profile-directory-current"`) {
				t.Errorf("compact directory does not name the current destination")
			}
			if !strings.Contains(page, "<h2>"+tc.heading+"</h2>") {
				t.Errorf("Profile does not display %q", tc.heading)
			}
		})
	}
}

func TestProfileMissingShowsTheEmptyState(t *testing.T) {
	t.Parallel()
	s := startLists(t, workspaceWith(t))
	page := s.get("/profile", "")
	for _, want := range []string{"No Profile yet", "Add your name and email", "Add contact details"} {
		if !strings.Contains(page, want) {
			t.Errorf("the missing Profile does not say %q", want)
		}
	}
	if !strings.Contains(page, "Refresh") {
		t.Error("the missing Profile keeps no Rescan")
	}
}

func TestProfileContactMarkAndWarning(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Email | sam@example.test |\n", nil)
	s := startLists(t, root)
	page := s.get("/profile", "")
	if got := profileEntries(t, page)["Contact"]; got != "○" {
		t.Errorf("Contact mark = %q, want ○", got)
	}
	if !strings.Contains(page, "Contact is missing Name.") {
		t.Error("the content pane does not say why Contact is marked")
	}
}

func TestProfileSectionEditKeepsEveryOtherByte(t *testing.T) {
	t.Parallel()
	master := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Sam |\n| Email | sam@example.test |\n\n## Experience\n\n### One\n\n### Two\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	action, was := sectionForm(t, s, "1")
	done := s.form(action, url.Values{"text": {"### One\n\n### Three"}, "was": {was}})
	if !strings.Contains(done, "Experience saved") || !strings.Contains(done, "Undo") {
		t.Errorf("the answer: %s", done)
	}
	want := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Sam |\n| Email | sam@example.test |\n\n## Experience\n\n### One\n\n### Three\n"
	if got := masterProfile(t, root); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
	// Undo puts the file back.
	s.form(address(t, done, "hx-post", "/undo"), nil)
	if got := masterProfile(t, root); got != master {
		t.Fatalf("after Undo =\n%q\nwant\n%q", got, master)
	}
}

func TestProfileContactEditKeepsEveryOtherByte(t *testing.T) {
	t.Parallel()
	master := "# Me\n\nIntro.\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Old |\n| GitHub | github.com/old |\n| Website | old.test |\n\n## Experience\n\n- Job\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	form := s.get("/profile/contact", "")
	if !regexp.MustCompile(`<input id="profile-name"[^>]* autofocus>`).MatchString(form) {
		t.Error("the Contact form does not focus Name on opening")
	}
	action := address(t, form, "hx-post", "/profile/contact")
	done := s.form(action, url.Values{
		"name": {"New"}, "email": {"sam@example.test"}, "phone": {""}, "location": {""},
		"linkedin": {""}, "github": {"github.com/old"}, "work_rights": {""}, "was": {hiddenValue(t, form, "was")},
	})
	if !strings.Contains(done, "Contact saved") {
		t.Errorf("the answer: %s", done)
	}
	want := "# Me\n\nIntro.\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | New |\n| Email | sam@example.test |\n| GitHub | github.com/old |\n| Website | old.test |\n\n## Experience\n\n- Job\n"
	if got := masterProfile(t, root); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestProfileEditRefusesAChangedFileAndKeepsTheDraft(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, nil)
	s := startLists(t, root)
	action, was := sectionForm(t, s, "1")
	writeFile(t, filepath.Join(root, "profile", "master-profile.md"), strings.Replace(contactMaster, "### Two", "### Two edited by hand", 1))
	answer := s.form(action, url.Values{"text": {"mine"}, "was": {was}})
	if !strings.Contains(answer, "changed since you opened this") {
		t.Errorf("the refusal: %s", answer)
	}
	if !strings.Contains(answer, "mine") {
		t.Error("the refusal does not keep the typed draft")
	}
	if got := masterProfile(t, root); !strings.Contains(got, "edited by hand") || strings.Contains(got, "mine") {
		t.Fatalf("the file was written anyway: %q", got)
	}
}

func TestProfileEditTargetsDuplicateAndFencedHeadings(t *testing.T) {
	t.Parallel()
	master := "# Me\n\n## Summary\n\nFirst.\n\n## Notes\n\n```\n## Not a section\n```\n\n## Summary\n\nSecond.\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	entries := profileEntries(t, s.get("/profile", ""))
	if _, ok := entries["Not a section"]; ok {
		t.Fatal("a heading in fenced code is listed as a section")
	}
	// Two Summaries: the directory lists both, and the second is at index 2.
	nav := between(t, s.get("/profile", ""), `<nav class="directory"`, `</nav>`)
	wide, narrow, _ := strings.Cut(nav, `<details id="profile-directory"`)
	if strings.Count(wide, ">Summary<") != 2 || strings.Count(narrow, ">Summary<") != 2 {
		t.Error("the desktop and narrow directories must each list both duplicate headings")
	}
	action, was := sectionForm(t, s, "2")
	s.form(action, url.Values{"text": {"Second edited."}, "was": {was}})
	want := "# Me\n\n## Summary\n\nFirst.\n\n## Notes\n\n```\n## Not a section\n```\n\n## Summary\n\nSecond edited.\n"
	if got := masterProfile(t, root); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestProfileContactWithOddMarkdown(t *testing.T) {
	t.Parallel()
	master := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | **Sam Rivers** |\n| Email | `sam@example.test` |\n| Work rights | Citizen *(never printed)* |\n| Visa | 417 |\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	form := s.get("/profile/contact", "")
	if !strings.Contains(form, `value="Sam Rivers"`) || !strings.Contains(form, `value="sam@example.test"`) || !strings.Contains(form, `value="Citizen"`) {
		t.Errorf("the form does not show the cleaned Contact: %s", form)
	}
	action := address(t, form, "hx-post", "/profile/contact")
	s.form(action, url.Values{
		"name": {"Sam Rivers"}, "email": {"sam@example.test"}, "phone": {"+61 400 000 000"},
		"location": {""}, "linkedin": {""}, "github": {""}, "work_rights": {"Citizen"}, "was": {hiddenValue(t, form, "was")},
	})
	want := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Sam Rivers |\n| Email | sam@example.test |\n| Phone | +61 400 000 000 |\n| Work rights | Citizen |\n| Visa | 417 |\n"
	if got := masterProfile(t, root); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestProfileContactFormRequiresNameAndEmail(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, nil)
	s := startLists(t, root)
	form := s.get("/profile/contact", "")
	action := address(t, form, "hx-post", "/profile/contact")
	answer := s.form(action, url.Values{"name": {""}, "email": {"sam@example.test"}, "was": {hiddenValue(t, form, "was")}})
	if !strings.Contains(answer, "Enter a name and email address.") || !strings.Contains(answer, "Required.") {
		t.Errorf("the refusal: %s", answer)
	}
	answer = s.form(action, url.Values{"name": {"Sam Rivers"}, "email": {""}, "was": {hiddenValue(t, form, "was")}})
	if !regexp.MustCompile(`<input id="profile-email"[^>]* autofocus>`).MatchString(answer) || strings.Count(answer, " autofocus") != 1 {
		t.Error("a missing email does not receive the only autofocus on refusal")
	}
	if got := masterProfile(t, root); got != contactMaster {
		t.Errorf("an incomplete Contact was saved: %q", got)
	}
}

func TestProfileWriteRefusesASymlink(t *testing.T) {
	t.Parallel()
	// The file itself is a link.
	outside := filepath.Join(t.TempDir(), "master-profile.md")
	writeFile(t, outside, contactMaster)
	root := profileWorkspace(t, "", nil)
	if err := os.MkdirAll(filepath.Join(root, "profile"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "profile", "master-profile.md")); err != nil {
		t.Fatal(err)
	}
	s := startLists(t, root)
	page := s.get("/profile", "")
	if strings.Contains(page, "Sam Rivers") {
		t.Error("a symlinked Profile is drawn")
	}
	if !strings.Contains(page, "Profile could not be read") {
		t.Errorf("a symlinked Profile is not refused: %s", page)
	}

	// profile/ itself is a link.
	root = workspaceWith(t)
	linked := t.TempDir()
	writeFile(t, filepath.Join(linked, "master-profile.md"), contactMaster)
	if err := os.Symlink(linked, filepath.Join(root, "profile")); err != nil {
		t.Fatal(err)
	}
	s = startLists(t, root)
	if page := s.get("/profile", ""); strings.Contains(page, "Sam Rivers") || !strings.Contains(page, "Profile could not be read") {
		t.Errorf("a symlinked profile/ is not refused: %s", page)
	}
}

func TestProfileHostileMarkdownIsEscaped(t *testing.T) {
	t.Parallel()
	master := "# Me\n\n## Summary\n\n<script>alert(1)</script>\n\n[click](javascript:alert(1))\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	page := s.get("/profile?section=0", "")
	if strings.Contains(page, "<script>alert") || !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("hostile Markdown is not escaped: %s", page)
	}
	if strings.Contains(page, "javascript:") {
		t.Error("a javascript: link is drawn")
	}
}

func TestProfileCVListPDFAndDownload(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{
		"cv/general.md":                 "# Sam\n\n## Summary\n\nbody\n",
		"cv/out/general/Sam Resume.pdf": "%PDF built",
		"cv/long.md":                    "# Long\n",
	})
	s := startLists(t, root)
	page := s.get("/profile", "")
	entries := profileEntries(t, page)
	if entries["general.md"] != "✓" {
		t.Errorf("general.md mark = %q, want ✓", entries["general.md"])
	}
	if entries["long.md"] != "○" {
		t.Errorf("long.md mark = %q, want ○", entries["long.md"])
	}
	chosen := s.get("/profile?cv=general", "")
	if !strings.Contains(chosen, "Sam Resume.pdf") {
		t.Error("the chosen CV's built PDF is not offered")
	}
	link := address(t, chosen, "href", "/profile/cv/download")
	res, content := s.fetch(link)
	assertDownload(t, res, "Sam Resume.pdf", "%PDF built", content)
}

func TestProfileCVAttachReplaceRemoveAndUndo(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, nil)
	slot := filepath.Join(root, "cv", "attached")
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
	page := s.get("/profile", "")
	done := s.upload(address(t, page, "hx-post", "/profile/cv/attach"), "Sam CV.md", []byte("# Sam\n"))
	says(t, done, `id="profile-rail"`, "Sam CV.md")
	silent(t, done, `id="profile-main"`)
	if !strings.Contains(done, "General CV attached") || !strings.Contains(done, "Undo") {
		t.Errorf("the answer: %s", done)
	}
	if name, text := held(); name != "Sam CV.md" || text != "# Sam\n" {
		t.Fatalf("attached %q %q", name, text)
	}
	// The rail now offers Download and Remove.
	page = s.get("/profile", "")
	if link := address(t, page, "href", "/profile/cv/download?kind=attached"); link == "" {
		t.Fatal("no download for the attached CV")
	}
	res, question := s.fetch(address(t, page, "hx-get", "/profile/cv/remove"))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("the remove dialog: status %d", res.StatusCode)
	}
	if !strings.Contains(question, "Sam CV.md will be detached from your Profile.") {
		t.Errorf("the question: %s", question)
	}
	removed := s.form(address(t, question, "hx-post", "/profile/cv/remove"), nil)
	says(t, removed, `id="profile-rail"`, "General CV removed")
	silent(t, removed, `id="profile-main"`)
	if name, _ := held(); name != "" {
		t.Fatalf("not removed: %q", name)
	}
	s.form(address(t, removed, "hx-post", "/undo"), nil)
	if name, text := held(); name != "Sam CV.md" || text != "# Sam\n" {
		t.Errorf("undo of remove gives %q %q", name, text)
	}
}

func TestProfileCVDownloadRulesAndHostileNames(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{
		"cv/general.md":                 "# Sam\n",
		"cv/out/general/Sam Resume.pdf": "%PDF",
	})
	// A link where the CV's out/ folder belongs is never followed.
	linked := t.TempDir()
	writeFile(t, filepath.Join(linked, "Linked.pdf"), "OUTSIDE")
	if err := os.Symlink(linked, filepath.Join(root, "cv", "out", "linked")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "cv", "linked.md"), "# Linked\n")
	s := startLists(t, root)
	for _, q := range []string{
		"kind=pdf&cv=..%2Fgeneral", "kind=pdf&cv=..", "kind=pdf&cv=general%2F..", "kind=pdf&cv=nope",
		"kind=pdf&cv=linked", "kind=attached", "kind=other&cv=general",
	} {
		res, content := s.fetch(s.base + "/profile/cv/download?" + q)
		if res.StatusCode != http.StatusNotFound || strings.Contains(content, "OUTSIDE") {
			t.Errorf("%s: status %d", q, res.StatusCode)
		}
	}
	// A listed PDF is served under the download rules.
	page := s.get("/profile?cv=general", "")
	res, content := s.fetch(address(t, page, "href", "/profile/cv/download"))
	assertDownload(t, res, "Sam Resume.pdf", "%PDF", content)
}

func assertDownload(t *testing.T, res *http.Response, name, body, content string) {
	t.Helper()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("download: status %d", res.StatusCode)
	}
	disposition, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != name {
		t.Fatalf("disposition %q (%v)", res.Header.Get("Content-Disposition"), err)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("headers %v", res.Header)
	}
	if content != body {
		t.Errorf("content %q, want %q", content, body)
	}
}

func TestProfileCVAttachRefusesUnsupported(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, nil)
	s := startLists(t, root)
	page := s.get("/profile", "")
	to := address(t, page, "hx-post", "/profile/cv/attach")
	answer := s.upload(to, "cv.exe", []byte("x"))
	if !strings.Contains(answer, "Not attached: ") || !strings.Contains(answer, "only PDF, Word") {
		t.Errorf("the refusal: %s", answer)
	}
	if names := files(t, filepath.Join(root, "cv", "attached")); len(names) != 0 {
		t.Errorf("a refused attach left %v", names)
	}
}

func TestProfileFileHasNoSectionEditorAndCVIsReadOnly(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{
		"profile/projects.md": "# Projects\n\n## One\n\nbody\n",
		"cv/general.md":       "# Sam\n\n## Summary\n\nbody\n",
	})
	s := startLists(t, root)
	file := s.get("/profile?file=projects.md", "")
	if !strings.Contains(file, "profile/projects.md") || strings.Contains(file, `hx-get="`+s.base+`/profile/section`) {
		t.Errorf("an other Profile file offers the section editor: %s", file)
	}
	cv := s.get("/profile?cv=general", "")
	if !strings.Contains(cv, "cv/general.md") || strings.Contains(cv, `hx-get="`+s.base+`/profile/section`) {
		t.Errorf("a CV is not read-only: %s", cv)
	}
	// A name that names nothing falls back to Contact.
	fallback := s.get("/profile?cv=nope", "")
	if !strings.Contains(fallback, "<h2>Contact</h2>") {
		t.Error("an unknown CV does not fall back to Contact")
	}
}

func TestProfileCVDownloadUsesTheCVsOwnName(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{
		"cv/general.md":                 "# Sam\n",
		"cv/out/general/Sam Resume.pdf": "%PDF",
	})
	s := startLists(t, root)
	page := s.get("/profile?cv=general", "")
	links := addresses(page, "href", "/profile/cv/download")
	if len(links) != 1 || !strings.Contains(links[0], "kind=pdf") || !strings.Contains(links[0], "cv=general") {
		t.Errorf("the CV download links are %v", links)
	}
	if !slices.Contains([]string{"✓"}, profileEntries(t, page)["general.md"]) {
		t.Error("general.md is not marked built")
	}
}

// starterMaster is the Profile in a new Workspace. Every section holds only its how-to comment.
const starterMaster = "# Master Profile\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n\n## Experience\n\n<!-- One ### heading per job. -->\n\n## Summary\n\n<!-- Two or three sentences. -->\n"

func TestProfileEmptySectionCanBeEditedAndUndone(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, starterMaster, nil)
	s := startLists(t, root)
	form := s.get("/profile/section?section=1", "")
	if !strings.Contains(form, `<textarea id="profile-text" name="text"`) {
		t.Fatalf("a comment-only section opens an edit form with no textarea: %s", form)
	}
	action, was := address(t, form, "hx-post", "/profile/section"), hiddenValue(t, form, "was")
	done := s.form(action, url.Values{"text": {"### Acme\n\n- Built it"}, "was": {was}})
	if !strings.Contains(done, "Experience saved") {
		t.Fatalf("the answer: %s", done)
	}
	want := strings.Replace(starterMaster, "<!-- One ### heading per job. -->", "### Acme\n\n- Built it", 1)
	if got := masterProfile(t, root); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
	s.form(address(t, done, "hx-post", "/undo"), nil)
	if got := masterProfile(t, root); got != starterMaster {
		t.Fatalf("after Undo =\n%q\nwant\n%q", got, starterMaster)
	}
}

func TestProfileEmptySectionsAndContactSayWhatToDo(t *testing.T) {
	t.Parallel()
	s := startLists(t, profileWorkspace(t, starterMaster, nil))
	contact := s.get("/profile", "")
	if !strings.Contains(contact, "No Contact details yet") || strings.Contains(contact, "<th>Field</th>") {
		t.Errorf("an empty Contact does not say so: %s", contact)
	}
	section := s.get("/profile?section=1", "")
	for _, want := range []string{"Nothing here yet", "Use Edit to write it", "One ### heading per job."} {
		if !strings.Contains(section, want) {
			t.Errorf("an empty section does not say %q", want)
		}
	}
	if strings.Contains(section, `class="prose"`) {
		t.Error("an empty section draws an empty prose wrapper")
	}
}

func TestProfileOriginNamesTheFileNotAPreview(t *testing.T) {
	t.Parallel()
	s := startLists(t, profileWorkspace(t, contactMaster, nil))
	for _, target := range []string{"/profile", "/profile?section=1"} {
		page := s.get(target, "")
		if strings.Contains(page, "Local preview") {
			t.Errorf("%s still says Local preview", target)
		}
		if !strings.Contains(page, `<small class="origin">profile/master-profile.md</small>`) {
			t.Errorf("%s does not name the file", target)
		}
	}
}

func TestProfileWithOnlyAContactListsTheExpectedSections(t *testing.T) {
	t.Parallel()
	onlyContact := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Sam |\n| Email | sam@example.test |\n"
	s := startLists(t, profileWorkspace(t, onlyContact, nil))
	page := s.get("/profile", "")
	for _, want := range []string{"Experience", "Key Skills keyword pool", "Facts that are NOT available", "One ### heading per job"} {
		if !strings.Contains(page, want) {
			t.Errorf("a Contact-only Profile does not list %q", want)
		}
	}
	// Once another section has content, the list goes.
	withContent := onlyContact + "\n## Summary\n\nI build things.\n"
	s = startLists(t, profileWorkspace(t, withContent, nil))
	if page := s.get("/profile", ""); strings.Contains(page, "profile-guide") {
		t.Error("the guide shows although the Profile has more than a Contact")
	}
}

func TestProfileMissingOffersTheContactFormAndStartsTheProfile(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t)
	s := startLists(t, root)
	page := s.get("/profile", "")
	if !strings.Contains(page, `hx-get="`+s.base+`/profile/contact"`) || !strings.Contains(page, "Add contact details") {
		t.Fatalf("the missing Profile offers no Contact form: %s", page)
	}
	form := s.get("/profile/contact", "")
	if !strings.Contains(form, `name="name"`) {
		t.Fatalf("the Contact form does not open with no Profile: %s", form)
	}
	action := address(t, form, "hx-post", "/profile/contact")
	done := s.form(action, url.Values{"name": {"Sam Rivers"}, "email": {"sam@example.test"}, "was": {hiddenValue(t, form, "was")}})
	if !strings.Contains(done, "Profile started") {
		t.Fatalf("the answer: %s", done)
	}
	got := masterProfile(t, root)
	for _, want := range []string{"## Contact", "| Name | Sam Rivers |", "| Email | sam@example.test |", "## Experience", "## Summary"} {
		if !strings.Contains(got, want) {
			t.Errorf("the new Profile lacks %q: %q", want, got)
		}
	}
	// A second save is a normal edit and never starts over.
	again := s.get("/profile/contact", "")
	s.form(action, url.Values{"name": {"Sam R"}, "email": {"sam@example.test"}, "was": {hiddenValue(t, again, "was")}})
	if got := masterProfile(t, root); !strings.Contains(got, "| Name | Sam R |") || !strings.Contains(got, "## Experience") {
		t.Errorf("the second save: %q", got)
	}
}

func TestProfileStartRefusesAFileThatAppearedMeanwhile(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t)
	s := startLists(t, root)
	form := s.get("/profile/contact", "")
	action := address(t, form, "hx-post", "/profile/contact")
	writeFile(t, filepath.Join(root, "profile", "master-profile.md"), contactMaster)
	answer := s.form(action, url.Values{"name": {"Sam"}, "email": {"sam@example.test"}, "was": {hiddenValue(t, form, "was")}})
	if !strings.Contains(answer, "changed since you opened this") {
		t.Errorf("the refusal: %s", answer)
	}
	if got := masterProfile(t, root); got != contactMaster {
		t.Errorf("the file was overwritten: %q", got)
	}
}

// A directory count names what it counts, for the accessible name.
func TestProfileCountsNameTheirUnit(t *testing.T) {
	t.Parallel()
	s := startLists(t, profileWorkspace(t, contactMaster, nil))
	dir := between(t, s.get("/profile", ""), `<nav class="directory"`, `</nav>`)
	for _, want := range []string{
		`>2<span class="visually-hidden"> entries</span>`,
		`>3<span class="visually-hidden"> items</span>`,
		`>1<span class="visually-hidden"> bullet</span>`,
	} {
		if !strings.Contains(dir, want) {
			t.Errorf("the directory lacks %q: %s", want, dir)
		}
	}
}

func TestProfileContactFormReadsOnlyTheMasterProfile(t *testing.T) {
	root := profileWorkspace(t, contactMaster, nil)
	// An unavailable CV directory must not prevent editing the Contact table.
	writeFile(t, filepath.Join(root, "cv"), "not a directory")
	s := startLists(t, root)
	form := s.get("/profile/contact", "")
	if !strings.Contains(form, "Sam Rivers") || hiddenValue(t, form, "was") == "" {
		t.Fatal("contact details and their revision should come from the master profile")
	}
}
