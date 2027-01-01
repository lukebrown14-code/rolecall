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

// masterProfile is the Profile the Workspace holds, read afresh.
func masterProfile(t *testing.T, root string) string {
	t.Helper()
	doc, err := another(t, root).ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	return string(doc.Bytes())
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

// profileNav is the directory as name → what it says needs doing.
func profileNav(t *testing.T, page string) map[string]string {
	t.Helper()
	dir := between(t, page, `<nav class="directory desk-nav"`, `</nav>`)
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`<a [^>]*>([^<]*)(?:<small>([^<]*)</small>)?</a>`).FindAllStringSubmatch(dir, -1) {
		out[html.UnescapeString(m[1])] = html.UnescapeString(m[2])
	}
	return out
}

// sectionForm opens a section's editor: its POST action and what it was drawn with.
func sectionForm(t *testing.T, s signed, key string) (action, was string) {
	t.Helper()
	form := s.get("/profile?edit=1&section="+url.QueryEscape(key), "")
	return address(t, form, "hx-post", "/profile/section"), hiddenValue(t, form, "was")
}

func TestProfileDirectoryGroupsEveryPart(t *testing.T) {
	t.Parallel()
	master := contactMaster + "\n## Publications\n\nA paper.\n"
	s := startLists(t, profileWorkspace(t, master, map[string]string{"profile/projects.md": "# Projects\n\nbody\n"}))
	page := s.get("/profile", "")
	dir := between(t, page, `<nav class="directory desk-nav"`, `</nav>`)
	last := -1
	for _, group := range []string{"About you", "History", "Skills", "Writing rules", "Other sections", "CV"} {
		at := strings.Index(dir, ">"+group+"</p>")
		if at <= last {
			t.Errorf("%s is missing or out of place", group)
		}
		last = at
	}
	nav := profileNav(t, page)
	for name, want := range map[string]string{
		"Contact": "", "Experience": "", "Key Skills": "", "Never claim": "", "Project notes": "", "Publications": "",
		"Summary": "Not written yet", "Education": "Not written yet", "Phrasing bank": "Not written yet",
	} {
		if got, ok := nav[name]; !ok || got != want {
			t.Errorf("%s says %q (listed: %v), want %q", name, got, ok, want)
		}
	}
	silent(t, dir, "Facts that are NOT available", "keyword pool")
	says(t, page, "Refresh")
}

func TestProfileDirectoryMarksTheDisplayedDestination(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, map[string]string{"profile/projects.md": "# Projects\n", "cv/general.md": "# Sam\n"})
	importWorkspace(t, root)
	r := startWithStore(t, migratedSettings(t, root))
	s := signed{r, r.signIn()}
	current := regexp.MustCompile(`<a[^>]*href="([^"]*)"[^>]*aria-current="page"[^>]*>`)
	for _, tc := range []struct{ query, current, heading, name string }{
		{"?view=onboarding", "?view=onboarding", "Build your Profile", "Start or resume Profile"},
		{"?view=evidence", "?view=evidence", "Professional evidence", "Professional evidence"},
		{"?view=answers", "?view=answers", "Reusable answers", "Reusable answers"},
		{"?view=private&section=Experience", "?view=private", "Private context", "Private context"},
		{"?view=document", "?view=document", "Profile history", "Profile history"},
		{"?view=links", "?view=links", "Links to check", "Links to check"},
		{"", "", "Contact", "Contact"},
		{"?section=Contact", "", "Contact", "Contact"},
		{"?section=Experience", "?section=Experience", "Experience", "Experience"},
		{"?section=Key+Skills+keyword+pool", "?section=Key+Skills+keyword+pool", "Key Skills", "Key Skills"},
		{"?file=projects.md", "?file=projects.md", "Project notes", "Project notes"},
		{"?file=phrasing-bank.md", "?file=phrasing-bank.md", "Phrasing bank", "Phrasing bank"},
		{"?cv=general", "?cv=general", "General CV", "General CV"},
		{"?section=Nope", "", "Contact", "Contact"},
		{"?cv=nope", "", "Contact", "Contact"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			page := s.get("/profile"+tc.query, "")
			wide, narrow, _ := strings.Cut(page, `id="desk-nav-fold"`)
			_, wide, _ = strings.Cut(wide, `<nav class="directory desk-nav"`)
			for _, nav := range []string{wide, narrow} {
				matches := current.FindAllStringSubmatch(nav, -1)
				if len(matches) != 1 || html.UnescapeString(matches[0][1]) != s.base+"/profile"+tc.current {
					t.Errorf("current links = %q", matches)
				}
			}
			says(t, narrow, "Go to<b>"+tc.name+"</b>", "<h2>"+tc.heading+"</h2>")
		})
	}
}

func TestProfileContactSaysWhatIsMissing(t *testing.T) {
	t.Parallel()
	s := startLists(t, profileWorkspace(t, "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Email | sam@example.test |\n", nil))
	page := s.get("/profile", "")
	if got := profileNav(t, page)["Contact"]; got != "Name missing" {
		t.Errorf("Contact says %q", got)
	}
	says(t, page, "Contact is missing Name.")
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

func TestProfileSectionEditKeepsEveryOtherByte(t *testing.T) {
	t.Parallel()
	master := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Sam |\n| Email | sam@example.test |\n\n## Experience\n\n### One\n\n### Two\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	action, was := sectionForm(t, s, "Experience")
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
	form := s.get("/profile?edit=1", "")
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

func TestProfileEditTargetsDuplicateAndFencedHeadings(t *testing.T) {
	t.Parallel()
	master := "# Me\n\n## Summary\n\nFirst.\n\n## Notes\n\n```\n## Not a section\n```\n\n## Summary\n\nSecond.\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	nav := profileNav(t, s.get("/profile", ""))
	if _, ok := nav["Not a section"]; ok {
		t.Fatal("a heading in fenced code is listed as a section")
	}
	if _, ok := nav["Summary (2)"]; !ok {
		t.Fatalf("a repeated heading is not listed: %v", nav)
	}
	action, was := sectionForm(t, s, "Summary (2)")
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
	form := s.get("/profile?edit=1", "")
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

func TestProfileHostileMarkdownIsEscaped(t *testing.T) {
	t.Parallel()
	master := "# Me\n\n## Summary\n\n<script>alert(1)</script>\n\n[click](javascript:alert(1))\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	page := s.get("/profile?section=Summary", "")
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
	nav := profileNav(t, page)
	if nav["General CV"] != "" || nav["long.md"] != "No PDF built" {
		t.Errorf("the CVs say %v", nav)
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
		// What was replaced is kept in .previous/.
		names := slices.DeleteFunc(files(t, slot), func(name string) bool { return name == ".previous" })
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
	page := s.get("/profile?cv=general", "")
	done := s.upload(address(t, page, "hx-post", "/profile/cv/attach"), "Sam CV.md", []byte("# Sam\n"))
	says(t, done, "<h2>General CV</h2>", "Sam CV.md", "Saved.")
	if !strings.Contains(done, "General CV attached") || !strings.Contains(done, "Undo") {
		t.Errorf("the answer: %s", done)
	}
	if name, text := held(); name != "Sam CV.md" || text != "# Sam\n" {
		t.Fatalf("attached %q %q", name, text)
	}
	// The page now offers Download and Remove.
	page = s.get("/profile?cv=general", "")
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
	says(t, removed, "Nothing attached", "General CV removed")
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
	writeFile(t, filepath.Join(root, "cv", "linked.md"), "# Linked\n")
	s := startLists(t, root)
	// A link where the CV's out/ folder belongs is never followed. A Workspace opens only
	// when its folders hold no links, so this one comes after.
	linked := t.TempDir()
	writeFile(t, filepath.Join(linked, "Linked.pdf"), "OUTSIDE")
	if err := os.Symlink(linked, filepath.Join(root, "cv", "out", "linked")); err != nil {
		t.Fatal(err)
	}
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
	page := s.get("/profile?cv=general", "")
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
	if !strings.Contains(file, "profile/projects.md") || strings.Contains(file, "/profile/section") {
		t.Errorf("an other Profile file offers the section editor: %s", file)
	}
	cv := s.get("/profile?cv=general", "")
	if !strings.Contains(cv, "cv/general.md") || strings.Contains(cv, "edit=1") {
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
}

// starterMaster is the Profile in a new Workspace. Every section holds only its how-to comment.
const starterMaster = "# Master Profile\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n\n## Experience\n\n<!-- One ### heading per job. -->\n\n## Summary\n\n<!-- Two or three sentences. -->\n"

func TestProfileEmptySectionCanBeEditedAndUndone(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, starterMaster, nil)
	s := startLists(t, root)
	form := s.get("/profile?section=Experience&edit=1", "")
	if got := textareaText(t, form); got != "" {
		t.Fatalf("a section holding only its how-to opens with %q", got)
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
	section := s.get("/profile?section=Summary", "")
	for _, want := range []string{"Nothing here yet", "Use Edit to write it", "Two or three sentences."} {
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
	for _, target := range []string{"/profile", "/profile?section=Experience", "/profile?section=Summary&edit=1"} {
		page := s.get(target, "")
		if strings.Contains(page, "Local preview") {
			t.Errorf("%s still says Local preview", target)
		}
		if !strings.Contains(page, `<small class="origin">profile/master-profile.md</small>`) {
			t.Errorf("%s does not name the file", target)
		}
	}
}

func TestProfileMissingOffersTheContactFormAndStartsTheProfile(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t)
	s := startLists(t, root)
	page := s.get("/profile", "")
	if !strings.Contains(page, `href="`+s.base+`/profile?edit=1"`) || !strings.Contains(page, "Add contact details") {
		t.Fatalf("the missing Profile offers no Contact form: %s", page)
	}
	form := s.get("/profile?edit=1", "")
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
	again := s.get("/profile?edit=1", "")
	s.form(action, url.Values{"name": {"Sam R"}, "email": {"sam@example.test"}, "was": {hiddenValue(t, again, "was")}})
	if got := masterProfile(t, root); !strings.Contains(got, "| Name | Sam R |") || !strings.Contains(got, "## Experience") {
		t.Errorf("the second save: %q", got)
	}
}

// An editor that waited too long offers both texts, and writes neither until asked.
func TestProfileEditOffersBothWhenTheSectionChanged(t *testing.T) {
	t.Parallel()
	master := contactMaster + "\n## Summary\n\nOld.\n"
	root := profileWorkspace(t, master, nil)
	s := startLists(t, root)
	action, was := sectionForm(t, s, "Summary")
	// A change to another section is not in the way; its Undo is then gone, as the file moved on.
	other := another(t, root)
	rewrite := func(old, new string) {
		t.Helper()
		doc, err := other.ReadMasterProfile()
		if err != nil {
			t.Fatal(err)
		}
		if err := other.PutMasterProfileBack([]byte(strings.Replace(string(doc.Bytes()), old, new, 1)), doc.Revision()); err != nil {
			t.Fatal(err)
		}
	}
	rewrite("### Two", "### Two, edited")
	if done := s.form(action, url.Values{"text": {"First."}, "was": {was}}); !strings.Contains(done, "Summary saved") {
		t.Fatalf("a change to another section refuses this one: %s", done)
	}
	action, was = sectionForm(t, s, "Summary")
	rewrite("First.", "Theirs.")
	answer := s.form(action, url.Values{"text": {"Mine."}, "was": {was}})
	says(t, answer, "This changed while you were editing.", "Theirs.", "Save what I typed", "Keep the new value")
	if got := masterProfile(t, root); !strings.Contains(got, "Theirs.") || strings.Contains(got, "Mine.") {
		t.Fatalf("the section was written anyway: %q", got)
	}
	over := regexp.MustCompile(`name="over" value="([^"]+)"`).FindStringSubmatch(answer)[1]
	says(t, s.form(action, url.Values{"text": {"Mine."}, "was": {was}, "over": {over}}), "Summary saved")
	if got := masterProfile(t, root); !strings.Contains(got, "Mine.") || !strings.Contains(got, "### Two, edited") {
		t.Errorf("after choosing mine: %q", got)
	}
}

// A section the Profile does not have is written from its own page.
func TestProfileWritesASectionItDoesNotHave(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, nil)
	s := startLists(t, root)
	says(t, s.get("/profile?section=Summary", ""), "Nothing here yet", "Two or three sentences")
	action, was := sectionForm(t, s, "Summary")
	done := s.form(action, url.Values{"text": {"I build things."}, "was": {was}})
	if got, want := masterProfile(t, root), contactMaster+"\n## Summary\n\nI build things.\n"; got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
	s.form(address(t, done, "hx-post", "/undo"), nil)
	if got := masterProfile(t, root); got != contactMaster {
		t.Errorf("after Undo = %q", got)
	}
	// Only the parts the directory lists can be made, and the Contact has its own form.
	for _, key := range []string{"Made up", "Contact", ""} {
		res, _ := s.post(s.base+"/profile/section?section="+url.QueryEscape(key), "application/x-www-form-urlencoded", strings.NewReader("text=x"))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("section %q: status %d", key, res.StatusCode)
		}
	}
}

// Text with no headings has no sections to write one at a time.
func TestProfileWithNoHeadingsIsReadOnly(t *testing.T) {
	t.Parallel()
	s := startLists(t, profileWorkspace(t, "Just my story.\n", nil))
	nav := profileNav(t, s.get("/profile", ""))
	if _, ok := nav["Profile"]; !ok {
		t.Fatalf("the text is not listed: %v", nav)
	}
	if _, ok := nav["Summary"]; ok {
		t.Error("a section that would hide the text is offered")
	}
	page := s.get("/profile?section=Profile&edit=1", "")
	says(t, page, "Just my story.")
	silent(t, page, "<textarea", "edit=1")
}

func TestProfileContactFormRequiresNameAndEmail(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, contactMaster, nil)
	s := startLists(t, root)
	form := s.get("/profile?edit=1", "")
	action, was := address(t, form, "hx-post", "/profile/contact"), hiddenValue(t, form, "was")
	says(t, s.form(action, url.Values{"name": {""}, "email": {"sam@example.test"}, "was": {was}}), "Enter your name.", `data-field="name"`)
	says(t, s.form(action, url.Values{"name": {"Sam Rivers"}, "email": {""}, "was": {was}}), "Enter your email address.", `data-field="email"`)
	if got := masterProfile(t, root); got != contactMaster {
		t.Errorf("an incomplete Contact was saved: %q", got)
	}
}

func TestProfileWithOnlyAContactSaysWhatNext(t *testing.T) {
	t.Parallel()
	const next = "The rest of your Profile is not written yet."
	onlyContact := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Sam |\n| Email | sam@example.test |\n"
	says(t, startLists(t, profileWorkspace(t, onlyContact, nil)).get("/profile", ""), next)
	silent(t, startLists(t, profileWorkspace(t, onlyContact+"\n## Summary\n\nI build things.\n", nil)).get("/profile", ""), next)
}

func TestProfileStartRefusesAFileThatAppearedMeanwhile(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t)
	s := startLists(t, root)
	form := s.get("/profile?edit=1", "")
	// Another program starts the Profile first.
	if err := another(t, root).StartMasterProfile(map[string]string{"Name": "Pat", "Email": "sam@example.test"}); err != nil {
		t.Fatal(err)
	}
	started := masterProfile(t, root)
	answer := s.form(address(t, form, "hx-post", "/profile/contact"), url.Values{"name": {"Sam"}, "email": {"sam@example.test"}, "was": {hiddenValue(t, form, "was")}})
	says(t, answer, "This changed while you were editing.", "Name: Pat")
	if got := masterProfile(t, root); got != started {
		t.Errorf("the file was overwritten: %q", got)
	}
}

func TestProfileKeepsStatedExperienceUntilDatesChange(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, "## Experience\n\n### Studio\n**Dates:** 2020-01 – 2020-12\n\n## Summary\n\nDeveloper with five years of experience.\n", nil)
	s := startLists(t, root)
	page := s.get("/profile?section=Experience", "")
	if !strings.Contains(page, "five years") || !strings.Contains(page, "12 months") || !strings.Contains(page, "Keep my figure") {
		t.Fatal("missing stated or supported figure, or keep action")
	}
	action := address(t, page, "hx-post", "/profile/experience/keep")
	kept := s.form(action, url.Values{"experience_key": {hiddenValue(t, page, "experience_key")}, "experience_revision": {hiddenValue(t, page, "experience_revision")}})
	if !strings.Contains(kept, "Figure kept") {
		t.Fatal("keep action did not succeed")
	}
	page = s.get("/profile?section=Experience", "")
	if strings.Contains(page, "Keep my figure") {
		t.Fatal("kept figure still warns")
	}
	action, was := sectionForm(t, s, "Experience")
	s.form(action, url.Values{"was": {was}, "text": {"### Studio\n**Dates:** 2020-02 – 2020-12"}})
	page = s.get("/profile?section=Experience", "")
	if !strings.Contains(page, "11 months") || !strings.Contains(page, "Keep my figure") {
		t.Fatal("warning did not return after dates changed")
	}
}

func TestExperienceDatePlaceholdersUseMonthNames(t *testing.T) {
	t.Parallel()
	s := startLists(t, profileWorkspace(t, contactMaster, nil))
	page := s.get("/profile?section=Experience", "")
	if !strings.Contains(page, `placeholder="Apr 2020 or 2020"`) {
		t.Fatal("Experience form should suggest a month name")
	}
}
