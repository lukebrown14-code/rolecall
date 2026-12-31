// Package build_test exercises the document gates. Expected messages are the ones the
// Build reports.
package documents_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const profile = `# Master Profile

## Headlines (approved per track)

| Track | Headline |
| :-- | :-- |
| SWE | Full Stack Software Engineer |
| SA | Software Engineer \| Solutions Architecture |

## Experience

### Acme — Sydney, AU

**Dates:** 2022 – 2025
**Canonical title:** Software Engineer

- Lifted unit coverage from **70% to 80%**

## Key Skills keyword pool

Python, Go, Docker

## Metrics register

| Metric | Value |
| :-- | :-- |
| Coverage | 70% → 80% |
| Years | 4+ |

## Facts that are NOT available

- No cloud certifications
- No Kubernetes production experience
- No SOAR or security incident management platform experience
`

const contactTable = `## Contact

| Field | Value |
| :-- | :-- |
| Name | Alex Quinn |
| Email | alex.quinn@example.test |
| Phone | +61 400 000 000 |
| Location | **Brisbane, QLD** |
| LinkedIn | ` + "`linkedin.com/in/alexquinn`" + ` |
| GitHub | github.com/alexquinn |
| Work rights | Full working rights in Australia *(a note to the Owner)* |
`

var defaults = documents.Limits{LetterMaxWords: 350, LetterMinWords: 150, KeySkillsMin: 8, KeySkillsMax: 12}

func gates(p documents.Profile) documents.Gates { return documents.Gates{Profile: p, Limits: defaults} }

const (
	eight    = "Python, Docker, SQL, Git, REST, CI/CD, Java, Linux"
	evidence = "Python Docker SQL Git REST CI/CD Java Linux"
)

func resume(skills, body string) string {
	return "# Alex Quinn\n\n## Key Skills\n\n" + skills + "\n\n## Professional Summary\n\n" + body + "\n"
}

func words(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }

func checkResult(t *testing.T, notes []string, err error, wantNotes []string, wantErr string) {
	t.Helper()
	got := ""
	if err != nil {
		got = err.Error()
	}
	if got != wantErr {
		t.Errorf("error:\n got %q\nwant %q", got, wantErr)
	}
	if !slices.Equal(notes, wantNotes) {
		t.Errorf("notes:\n got %q\nwant %q", notes, wantNotes)
	}
}

// --- workspace.json gate limits ------------------------------------------------

// test_changed_word_cap_is_used_by_the_letter_gate
func TestChangedWordCapIsUsedByTheLetterGate(t *testing.T) {
	const passed200 = "        length: 200 words (cap 350)"
	for _, c := range []struct {
		name, workspace string
		notes           []string
		err             string
	}{
		{
			name:  "200 words is within the default cap",
			notes: []string{passed200},
			// The length passes; the next gate is the one that stops this bare letter.
			err: "\n  cover-letter.md fails the letter checks:\n    - no 'Dear ...' line or subject line",
		},
		{
			name:      "a lowered cap fails the same letter",
			workspace: "{\n  \"letterWordCap\": 180\n}",
			err: "\n  cover-letter.md is 200 words. The hard cap is 180 (letterWordCap in workspace.json)." +
				"\n  Cut 20 words and build again.",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			// An empty folder has nothing to import, so it gets a workspace.json either way.
			if c.workspace == "" {
				c.workspace = "{}"
			}
			if err := os.WriteFile(filepath.Join(dir, "workspace.json"), []byte(c.workspace), 0o600); err != nil {
				t.Fatal(err)
			}
			s, err := store.OpenWorkspace(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			settings, err := s.Settings()
			if err != nil {
				t.Fatal(err)
			}
			g := documents.Gates{Limits: documents.LimitsFrom(settings)}
			notes, err := g.CheckLetter("# Alex Quinn\n\n"+words(200)+"\n", "")
			checkResult(t, notes, err, c.notes, c.err)
		})
	}
}

// test_template_hint_names_only_the_copies_that_differ
func TestTemplateHintNamesOnlyTheCopiesThatDiffer(t *testing.T) {
	file := func(name, own string) documents.TemplateFile {
		f := documents.TemplateFile{Name: name, Path: "plugin/" + name, ShippedPath: "plugin/" + name,
			Data: []byte("shipped"), ShippedData: []byte("shipped")}
		if own != "" {
			f.Path, f.Data = "ws/templates/"+name, []byte(own)
		}
		return f
	}
	copies := []documents.TemplateFile{
		file("brand.typ", "shipped"),
		file("resume.typ", "// an older resume Template\n"),
		file("cover-letter.typ", "// an older letter Template\n"),
	}
	hint := func(name string) string {
		return "\n  This Workspace builds from its own Template, which Plugin updates do not reach:\n" +
			"      ws/templates/" + name + "\n        differs from plugin/" + name +
			"\n  Compare the two and copy over the fixes, or rename your copy to build with the Plugin's."
	}
	for _, c := range []struct {
		name   string
		letter bool
		files  []documents.TemplateFile
		want   string
	}{
		{name: "no copies", files: []documents.TemplateFile{file("brand.typ", ""), file("resume.typ", "")}},
		{name: "resume", files: copies, want: hint("resume.typ")},
		{name: "letter", letter: true, files: copies, want: hint("cover-letter.typ")},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := documents.TemplateHint(c.letter, c.files); got != c.want {
				t.Errorf("got %q\nwant %q", got, c.want)
			}
		})
	}
}

// --- Key Skills -----------------------------------------------------------------

func TestKeySkillsGate(t *testing.T) {
	const passed = "        key skills: 8 keywords, all evidenced"
	orphans := func(keywords string) string {
		return "\n  Key Skills keywords with no evidence below them or in the profile:\n    " + keywords +
			"\n  Every keyword in that block must be backed. Cut them or evidence them."
	}
	for _, c := range []struct {
		name, text, err string
	}{
		{name: "evidenced", text: resume(eight, evidence)},
		{name: "Go is not evidenced by going", text: resume("Python, Docker, SQL, Git, REST, CI/CD, Java, Rust",
			"Python Docker SQL Git REST CI/CD Java Rusty"), err: orphans("Rust")},
		{name: "short keywords keep their case", text: resume("Python, Docker, SQL, Git, REST, CI/CD, Java, AWS",
			"Python Docker SQL Git REST CI/CD Java aws"), err: orphans("AWS")},
		{name: "longer keywords ignore case", text: resume(eight, "python docker SQL Git rest ci/cd java linux")},
		{name: "a whole word, not part of one", text: resume(eight, "Python Docker SQL Git REST CI/CD JavaScript Linux"),
			err: orphans("Java")},
		{name: "the gap list is no evidence", text: resume("Python, Docker, SQL, Git, REST, CI/CD, Java, Kubernetes",
			"Python Docker SQL Git REST CI/CD Java"), err: orphans("Kubernetes")},
		{name: "too few", text: resume("Python, Docker, Git", "Python Docker Git"),
			err: "\n  Key Skills has 3 keywords; the range is 8-12 (plugin/styles/au.md)."},
		{name: "too many", text: resume(eight+", Go, a, b, c, d", evidence),
			err: "\n  Key Skills has 13 keywords; the range is 8-12 (plugin/styles/au.md)."},
		{name: "no block", text: "# Alex Quinn\n\n## Professional Summary\n\nText.\n",
			err: "\n  cv/general.md has no '## Key Skills' block. AU resumes need one under the summary" +
				" (8-12 keywords in the ad's wording)."},
		{name: "CRLF line endings", text: strings.ReplaceAll(resume(eight, evidence), "\n", "\r\n")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var want []string
			if c.err == "" {
				want = []string{passed, "        facts: ok"}
			}
			notes, err := gates(documents.Profile{Master: profile}).CheckCV("cv/general.md", c.text)
			checkResult(t, notes, err, want, c.err)
		})
	}
}

func TestKeySkills(t *testing.T) {
	got, ok := documents.KeySkills("## Key Skills\r\n\r\na, b,\r\nc ,, d\r\n\r\n## Next\r\n")
	if want := []string{"a", "b", "c", "d"}; !ok || !slices.Equal(got, want) {
		t.Errorf("got %q, %v", got, ok)
	}
	if _, ok := documents.KeySkills("## Skills\n\na\n"); ok {
		t.Error("found a block where there is none")
	}
}

// --- facts ------------------------------------------------------------------------

const factsTail = "\n  Facts come only from profile/. Cut the line or add the fact to the profile."

func factFailure(name string, errs ...string) string {
	return "\n  " + name + " fails the fact gate:\n    - " + strings.Join(errs, "\n    - ") + factsTail
}

func number(n string) string {
	return "number '" + n + "' is not in the metrics register or the experience facts"
}

func notAvailable(term string) string {
	return "'" + term + "' is on the profile's 'Facts that are NOT available' list"
}

const goodHeading = "## Professional Experience\n\n### Software Engineer — Acme, Sydney, AU | 2022 – 2025\n"

func TestResumeFactGate(t *testing.T) {
	const projects = "## Atlas\n\n**Dates:** 2024 – 2025\n\n- Scaled the service to 1,240 users.\n"
	for _, c := range []struct {
		name, body, projects string
		errs                 []string
	}{
		{name: "numbers from the Profile", body: "Lifted coverage from 70% to 80% over 4+ years at Acme, 2022 – 2025."},
		{name: "numbers not in the Profile", body: "Cut costs by 45% and led 12 engineers.",
			errs: []string{number("45%"), number("12")}},
		{name: "a manual project's number", body: "Scaled the service to 1,240 users.", projects: projects},
		{name: "a number no project has", body: "Scaled the service to 9,999 users.", projects: projects,
			errs: []string{number("9,999")}},
		{name: "numbers in addresses are not claims",
			body: "See https://a.example.test/99, me99@example.test and site99.dev."},
		{name: "non-ASCII digits are numbers", body: "Led ٣٤ people.", errs: []string{number("٣٤")}},
		{name: "not available, and placeholders", body: "Ran Kubernetes in production. TODO fix [Company]",
			errs: []string{notAvailable("Kubernetes"), "placeholder left in the text: 'TODO'",
				"placeholder left in the text: '[Company]'"}},
		{name: "a term split by any space", body: "Ran security \voperations.",
			errs: []string{notAvailable("security operations")}},
		{name: "a term inside a longer word", body: "Read about éKubernetesé and Kubernetesque things.",
			errs: []string{notAvailable("Kubernetes")}},
		{name: "a link is not a placeholder", body: "[portfolio](https://example.test/x) éTODO TODOé"},
		{name: "visa wording", body: "Holder of a Subclass visa, working holiday.",
			errs: []string{"visa wording on a resume: 'Subclass'", "visa wording on a resume: 'working holiday'"}},
		{name: "a good experience heading", body: goodHeading},
		{name: "an employer not in the Profile",
			body: "## Professional Experience\n\n### Software Engineer — Initech | 2022 – 2025\n",
			errs: []string{"employer not in the profile: 'Software Engineer — Initech | 2022 – 2025'"}},
		{name: "wrong dates", body: strings.Replace(goodHeading, "2022", "2021", 1),
			errs: []string{number("2021"), "dates '2021 – 2025' for Acme differ from the profile's '2022 – 2025'"}},
		{name: "any dash in the dates", body: strings.Replace(goodHeading, "2022 – 2025", "2022-2025", 1)},
		{name: "a title that is not approved", body: strings.Replace(goodHeading, "Software Engineer", "Wizard", 1),
			errs: []string{"job title 'Wizard' is not an approved title for Acme"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := gates(documents.Profile{Master: profile, Projects: c.projects})
			notes, err := g.CheckCV("cv/general.md", resume(eight, evidence+"\n\n"+c.body))
			want, wantErr := []string{"        key skills: 8 keywords, all evidenced", "        facts: ok"}, ""
			if len(c.errs) > 0 {
				want, wantErr = want[:1], factFailure("cv/general.md", c.errs...)
			}
			checkResult(t, notes, err, want, wantErr)
		})
	}
}

// --- headline -----------------------------------------------------------------------

func TestHeadlineGate(t *testing.T) {
	unapproved := func(h string) string {
		return factFailure("resume.md", "headline "+h+" is not an approved headline and its title is not in the JD")
	}
	for _, c := range []struct {
		name, headline, jd, err string
	}{
		{name: "approved", headline: "Full Stack Software Engineer"},
		{name: "neither approved nor in the JD", headline: "Staff Wizard | Magic", jd: "Software Engineer",
			err: unapproved("'Staff Wizard | Magic'")},
		{name: "narrowed to a title the JD uses", headline: "Platform Engineer | Cloud", jd: "We need a Platform Engineer"},
		{name: "an apostrophe changes the quoting", headline: "Cook's Mate", err: unapproved(`"Cook's Mate"`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			notes, err := gates(documents.Profile{Master: profile}).CheckResume(resume(eight, evidence), c.headline, c.jd)
			want := []string{"        key skills: 8 keywords, all evidenced", "        facts: ok"}
			if c.err != "" {
				want = want[:1]
			}
			checkResult(t, notes, err, want, c.err)
		})
	}
}

func TestHeadlines(t *testing.T) {
	const escaped = "## Headlines\n| Track | Headline |\n| Analyst | Analyst \\| Systems Consulting |\n"
	for _, c := range []struct{ name, master, track, want string }{
		{"an escaped pipe is kept", escaped, "Analyst", "Analyst | Systems Consulting"},
		{"the Track's row", profile, "SA", "Software Engineer | Solutions Architecture"},
		{"else the first row", profile, "Nope", "Full Stack Software Engineer"},
		{"else the fallback", "", "SWE", "Software Engineer"},
	} {
		if got := (documents.Profile{Master: c.master}).Headline(c.track); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCVHeadline(t *testing.T) {
	general := "## Headlines\n| Track | Headline |\n| General | Engineer |\n"
	given, blank := " Boss ", "  "
	const noRow = "\n  headline: profile/master-profile.md has no General row in its ## Headlines table." +
		"\n  Add `| General | <headline> |` or pass the `headline` parameter."
	for _, c := range []struct {
		name, master string
		override     *string
		want, err    string
	}{
		{name: "the General row", master: general, want: "Engineer"},
		{name: "the override", master: general, override: &given, want: "Boss"},
		{name: "an empty override", master: general, override: &blank, err: "rolecall: the headline parameter is empty"},
		{name: "no General row", master: profile, err: noRow},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := documents.Profile{Master: c.master}.CVHeadline(c.override)
			checkResult(t, []string{got}, err, []string{c.want}, c.err)
		})
	}
}

// --- cover letter -----------------------------------------------------------------

const letter = "Acme Pty Ltd — Developer (Ref 123)\n\nDear Sam,\n\nBody about Acme.\n\n" +
	"One practical note: working rights run six months.\n\nKind regards,\nAlex Quinn\n"

func TestLetterGates(t *testing.T) {
	short := func(n string) string { return "        WARNING: " + n + " words, under the 150-word guide." }
	content := func(errs ...string) string {
		return "\n  cover-letter.md fails the letter checks:\n    - " + strings.Join(errs, "\n    - ")
	}
	const (
		ok     = "        letter: ok"
		noNote = "        letter: ok (no practical note)"
		facts  = "        facts: ok"
	)
	for _, c := range []struct {
		name, text, company, style string
		notes                      []string
		err                        string
	}{
		{name: "passes", text: letter, company: "Acme Pty Ltd", notes: []string{short("24"), ok, facts}},
		{name: "a full-length letter", text: "Dear Sam,\n\nAcme " + words(200), company: "Acme",
			notes: []string{"        length: 203 words (cap 350)", noNote, facts}},
		{name: "over the cap", text: "# Alex Quinn\n\n" + words(351), company: "Acme",
			err: "\n  cover-letter.md is 351 words. The hard cap is 350 (letterWordCap in workspace.json)." +
				"\n  Cut 1 words and build again."},
		{name: "headings and quotes are not counted", text: "# A b c\n\n> d e f\n\nDear Sam,\n\n**Acme** - rocks\n",
			company: "Acme", notes: []string{short("4"), noNote, facts}},
		{name: "empty", text: "# Alex Quinn\n\n", company: "Acme", notes: []string{short("0")},
			err: content("cover letter is empty")},
		{name: "company not mentioned", text: strings.ReplaceAll(letter, "Acme", "Zed"), company: "Acme",
			notes: []string{short("24")}, err: content("company name 'Acme' is not mentioned")},
		{name: "a hyphenated company as saved, with a leading digit",
			text:    "4-Sight Australia — Developer (Ref 123)\n\nDear Sam,\n\nBody about 4-Sight Australia.\n\nOne practical note: working rights run six months.\n\nKind regards,\nAlex Quinn\n",
			company: "4-Sight Australia", notes: []string{short("26"), ok, facts}},
		{name: "a hyphenated company needs its hyphen",
			text:    "4 Sight Australia — Developer (Ref 123)\n\nDear Sam,\n\nBody about 4 Sight Australia.\n\nOne practical note: working rights run six months.\n\nKind regards,\nAlex Quinn\n",
			company: "4-Sight Australia", notes: []string{short("26")},
			err: content("company name '4-Sight Australia' is not mentioned")},
		{name: "a hyphenated company without a digit, as saved",
			text:    "Sight-Corp — Developer (Ref 123)\n\nDear Sam,\n\nBody about Sight-Corp.\n\nOne practical note: working rights run six months.\n\nKind regards,\nAlex Quinn\n",
			company: "Sight-Corp", notes: []string{short("24"), ok, facts}},
		{name: "a hyphenated company not named, with a leading digit", text: strings.ReplaceAll(letter, "Acme", "Zed"), company: "4-Sight Australia",
			notes: []string{short("24")}, err: content("company name '4-Sight Australia' is not mentioned")},
		{name: "a hyphenated company without a digit not named", text: strings.ReplaceAll(letter, "Acme", "Zed"), company: "Sight-Corp",
			notes: []string{short("24")}, err: content("company name 'Sight-Corp' is not mentioned")},
		{name: "a longer word does not name the employer", text: strings.ReplaceAll(letter, "Acme Pty Ltd", "Insight-Corp"), company: "Sight-Corp",
			notes: []string{short("23")}, err: content("company name 'Sight-Corp' is not mentioned")},
		{name: "a curly apostrophe reads as the saved name's straight one",
			text:    "O’Neil-Smith — Developer (Ref 123)\n\nDear Sam,\n\nBody about O’Neil-Smith.\n\nOne practical note: working rights run six months.\n\nKind regards,\nAlex Quinn\n",
			company: "O'Neil-Smith", notes: []string{short("24"), ok, facts}},
		{name: "the error shows the name as saved", text: strings.ReplaceAll(letter, "Acme", "Zed"), company: "sight-corp pty ltd",
			notes: []string{short("24")}, err: content("company name 'sight-corp pty ltd' is not mentioned")},
		{name: "initials stand for the company", text: "Dear Sam,\n\nThe Australian Broadcasting Corporation.\n",
			company: "ABC Pty. Ltd.", notes: []string{short("6"), noNote, facts}},
		{name: "practical note twice", text: letter + "\nOne practical note: again.", company: "Acme",
			notes: []string{short("28")},
			err:   content("'One practical note' paragraph appears 2 times, expected at most once")},
		{name: "banned phrase across a line break", company: "Acme",
			text:  strings.Replace(letter, "Body", "I am\npassionate  about code. Body", 1),
			notes: []string{short("29")},
			err:   content("banned phrase (plugin/styles/au.md): 'I am passionate about'")},
		{name: "the style guide's own list", text: letter, company: "Acme",
			style: "### Banned openings and phrases\n\n- “Body about…”\n\n### Sign-off\n\n\"Kind regards\"\n",
			notes: []string{short("24")}, err: content("banned phrase (plugin/styles/au.md): 'Body about'")},
		{name: "may own a gap", text: "Dear Sam,\n\nAcme. I have not run services on Kubernetes.\n", company: "Acme",
			notes: []string{short("10"), noNote, facts}},
		{name: "may quote the ad", text: "Dear Sam,\n\nAcme. You need Kubernetes.\n", company: "Acme",
			notes: []string{short("6"), noNote, facts}},
		{name: "may not claim it", text: "Dear Sam,\n\nAcme. I don't mind. Kubernetes is my thing.\n", company: "Acme",
			notes: []string{short("10"), noNote}, err: factFailure("cover-letter.md", notAvailable("Kubernetes"))},
		{name: "the subject line's reference is not a claim", text: "Acme — Dev (Ref 991)\n\nDear Sam,\n\nAcme 7.\n",
			company: "Acme", notes: []string{short("9"), noNote}, err: factFailure("cover-letter.md", number("7"))},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := gates(documents.Profile{Master: profile})
			g.Style = c.style
			notes, err := g.CheckLetter(c.text, c.company)
			checkResult(t, notes, err, c.notes, c.err)
		})
	}
}

func TestLetterNamesTheEmployerWhole(t *testing.T) {
	g := gates(documents.Profile{Master: "# Master Profile\n"})
	for _, c := range []struct {
		name, company, body string
		named               bool
	}{
		{"a name ending in punctuation", "Yahoo!", "I'd like to join Yahoo! and work on search.", true},
		{"a name ending in punctuation, at the end", "Yahoo!", "I'd like to join Yahoo!", true},
		{"a name inside a longer hyphenated one", "Sight-Corp", "I'd like to join Clear-Sight-Corp.", false},
		{"a name that starts a longer hyphenated one", "Sight-Corp", "I'd like to join Sight-Corp-Holdings.", false},
		{"a dash after the name", "Sight-Corp", "I'd like to join Sight-Corp - and soon.", true},
		{"a legal suffix omitted", "4-Sight Australia Pty Ltd", "I'd like to join 4-Sight Australia.", true},
		{"extra space in the saved name", "Sight  Corp", "I'd like to join Sight Corp.", true},
		{"a non-breaking space copied from the saved name", "Sight\u00a0Corp", "I'd like to join Sight\u00a0Corp.", true},
		{"an underscore copied from the saved name", "Sight_Corp", "I'd like to join Sight_Corp.", true},
		{"a link whose path has a year", "Acme", "My Acme work: https://example.org/projects/2024", true},
		{"a link beside a numbered name", "4-Sight", "For 4-Sight: HTTPS is at https://example.org/projects/2024", true},
		{"a name ending in a number, before a comma", "Studio 54", "I'd like to join Studio 54, soon.", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := g.CheckLetter("Dear Sam,\n\n"+c.body+"\n", c.company)
			if c.named && err != nil {
				t.Fatalf("CheckLetter: %v", err)
			}
			if !c.named && (err == nil || !strings.Contains(err.Error(), "is not mentioned")) {
				t.Fatalf("CheckLetter = %v, want the employer not mentioned", err)
			}
		})
	}
}

// The employer's digits are exempt only where its name is written: a letter may name
// "4-Sight Australia", but the same digit as a claim ("4 years", "4x") still fails.
func TestEmployerDigitsAreNotClaims(t *testing.T) {
	const master = `## Metrics register

| Metric | Value |
| :-- | :-- |
| Build time | 40% |
`
	g := gates(documents.Profile{Master: master})
	const named = "4-Sight Australia — Developer (Ref 123)\n\nDear Sam,\n\nBody about 4-Sight Australia.\n"
	if _, err := g.CheckLetter(named, "4-Sight Australia"); err != nil {
		t.Fatalf("a letter naming the employer as saved fails: %v", err)
	}
	short := func() string { return "        WARNING: 19 words, under the 150-word guide." }
	const noNote = "        letter: ok (no practical note)"
	for _, claim := range []string{
		"Body about 4-Sight Australia for 4 years of experience.",
		"Body about 4-Sight Australia, where I grew revenue 4x.",
		"Body about 4-Sight Australia, then 4-Sight Australia-4.",
	} {
		text := "4-Sight Australia — Developer (Ref 123)\n\nDear Sam,\n\n" + claim + "\n"
		notes, err := g.CheckLetter(text, "4-Sight Australia")
		checkResult(t, notes, err, []string{short(), noNote}, factFailure("cover-letter.md", number("4")))
	}
}

// A name that is only a number once its legal suffix is gone cannot be told from a claim.
func TestANumberOnlyEmployerExemptsNoNumber(t *testing.T) {
	g := gates(documents.Profile{Master: "# Master Profile\n"})
	_, err := g.CheckLetter("Dear Sam,\n\nAt 100 Pty Ltd I supported 100 clients.\n", "100 Pty Ltd")
	if err == nil || !strings.Contains(err.Error(), number("100")) {
		t.Fatalf("CheckLetter = %v, want the number refused", err)
	}
}

func TestEmptyLetterNeedsResumeOnly(t *testing.T) {
	const missing = "\nGate: cover-letter.md is empty. Write cover-letter.md, attach a current PDF, or confirm that the Cover letter can be omitted."
	for _, c := range []struct {
		letter     string
		resumeOnly bool
		err        string
	}{
		{"  \n", false, missing},
		{"  \n", true, ""},
		{"Dear Sam,", false, ""},
	} {
		checkResult(t, nil, documents.CheckLetterPresent(c.letter, c.resumeOnly), nil, c.err)
	}
}

// --- Contact ------------------------------------------------------------------------

func TestContact(t *testing.T) {
	c := documents.Profile{Master: contactTable}.Contact()
	for got, want := range map[string]string{
		c.Name():       "Alex Quinn",
		c.Email():      "alex.quinn@example.test",
		c.WorkRights(): "Full working rights in Australia",
		c.Line(): "alex.quinn@example.test | +61 400 000 000 | Brisbane, QLD" +
			" | linkedin.com/in/alexquinn | github.com/alexquinn",
		c.Line("GitHub", "Phone"): "alex.quinn@example.test | Brisbane, QLD | linkedin.com/in/alexquinn",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestContactGate(t *testing.T) {
	missing := func(fields string) string {
		return "\n  contact gate: profile/master-profile.md has no " + fields +
			" in its ## Contact table.\n  Add the field(s) and build again."
	}
	for _, c := range []struct{ name, master, err string }{
		{"complete", contactTable, ""},
		{"no section", profile, missing("Name, Email")},
		{"one field missing", "## Contact\n| Name | Alex Quinn |\n", missing("Email")},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkResult(t, nil, documents.Profile{Master: c.master}.Contact().Check(), nil, c.err)
		})
	}
}

// --- the PDF's text ---------------------------------------------------------------

const (
	atsResume = "# Alex Quinn\n\n## Professional Summary\n\nText.\n\n## Key Skills\n\nPython, Infrastructure as Code, Go\n\n" +
		"## Professional Experience\n\n### Developer — Acme | Mar 2021 – Present\n\n- Built it.\n\n" +
		"### Senior Platform Reliability Engineer — Very Long Employer Name | 2018 -- 2021\n\n" +
		"## Education\n\n### Bachelor of IT — QUT\n"
	atsText = "Alex Quinn\nalex.quinn@example.test\nPROFESSIONAL SUMMARY\nText.\nKEY SKILLS\n" +
		"Python · Infrastructure as\nCode · Go\nPROFESSIONAL EXPERIENCE\n" +
		"Developer — Acme Mar 2021 – Present\n• Built it.\n" +
		"Senior Platform Reliability Engineer — Very Long\nEmployer Name 2018 – 2021\n" +
		"EDUCATION\nBachelor of IT — QUT\n"
	fontsOK = "name                                 type              encoding         emb sub uni object ID\n" +
		"------------------------------------ ----------------- ---------------- --- --- --- ---------\n" +
		"SLHUIZ+HankenGrotesk-Bold            CID TrueType      Identity-H       yes yes yes     71  0\n"
	twoPages = atsText + "\f\f"
)

func TestPDFCheck(t *testing.T) {
	contact := documents.Profile{Master: contactTable}.Contact()
	const (
		passed = "        ATS: ok (dates, headings, Key Skills order, characters, hyphens, fonts), 45 words, 2 page(s)"
		hint   = "\n  (hint)"
	)
	failed := func(problems ...string) string {
		return "\n  resume.md fails the ATS check (the PDF's text, as an ATS reads it):\n    - " +
			strings.Join(problems, "\n    - ") +
			"\n  Fix a heading in the Markdown; anything else comes from the Template." + hint
	}
	noContact := func(reason string) string {
		return "\n  resume.md fails the contact gate: " + reason + "." +
			"\n  The document must carry the Profile's Contact -- check the workspace templates." + hint
	}
	replace := func(old, new string) string { return strings.Replace(twoPages, old, new, 1) }
	for _, c := range []struct {
		name, markdown, raw, layout, fonts string
		letter                             bool
		notes                              []string
		err                                string
	}{
		{name: "clean", notes: []string{passed}},
		{name: "one page", layout: atsText, notes: []string{
			"        ATS: ok (dates, headings, Key Skills order, characters, hyphens, fonts), 45 words, 1 page(s)"}},
		{name: "four pages", layout: atsText + "\f\f\f\f", fonts: "none", notes: []string{
			"        ATS: ok (dates, headings, Key Skills order, characters, hyphens, fonts), 45 words, 4 page(s)",
			"        OVERFLOW: 4 pages, Resume target is 2."}},
		{name: "a thousand words", layout: twoPages + words(1000), fonts: "none", notes: []string{
			"        ATS: ok (dates, headings, Key Skills order, characters, hyphens, fonts), 1,045 words, 2 page(s)"}},
		{name: "a long letter", markdown: "Dear Sam,\n\n## Odd heading\n", letter: true, notes: []string{
			"        ATS: ok (characters, hyphens, fonts), 45 words, 2 page(s)",
			"        OVERFLOW: 2 pages, Cover letter target is 1."}},
		{name: "another Owner's name", layout: replace("Alex Quinn", "Sam Lee"),
			err: noContact("the Profile name 'Alex Quinn' is not in the extracted text")},
		{name: "the name in capitals", layout: replace("Alex Quinn", "ALEX QUINN"), notes: []string{passed}},
		{name: "no email", layout: replace("alex.quinn@example.test", "other@example.test"),
			err: noContact("the Profile email 'alex.quinn@example.test' is not in the extracted text")},
		{name: "dates off the role's line",
			raw: replace("Acme Mar 2021", "Acme\nMar 2021"),
			err: failed("the dates of 'Developer — Acme' are not on its line in the PDF text")},
		{name: "role not on one line", raw: replace("Developer — Acme", "Developer\nAcme"),
			err: failed("the role 'Developer — Acme' is not in the PDF text as one line")},
		{name: "headings not standard or not words",
			markdown: strings.Replace(atsResume, "## Education", "## My Journey", 1),
			raw: strings.NewReplacer("KEY SKILLS", "K E Y  S K I L L S", "EDUCATION", "MY JOURNEY").
				Replace(twoPages),
			err: failed("section heading 'Key Skills' does not come out of the PDF as one line",
				"section heading 'My Journey' is not one an ATS recognises; use a standard one such as"+
					" Professional Summary, Key Skills, Professional Experience, Skills or Education")},
		{name: "Key Skills out of order",
			raw: replace("Python · Infrastructure as\nCode · Go", "Python\nGo\nInfrastructure as Code"),
			err: failed("Key Skills come out of the PDF out of order, from 'Go' on")},
		{name: "merged letters", raw: replace("Built it.", "Built the ﬁnance ﬂow."),
			err: failed("merged-letter or unreadable characters in the PDF text: 'ﬁnance', 'ﬂow.'")},
		{name: "a word split at its hyphen",
			layout: twoPages + "• Owned the full-\n  platform deployment and the end-to-end tests.\n",
			err:    failed("full-platform is split across two lines at its hyphen")},
		{name: "a form feed also ends a line", layout: twoPages + "full-\fplatform",
			err: failed("full-platform is split across two lines at its hyphen")},
		{name: "font not embedded",
			fonts: fontsOK + "Helvetica                            Type 1            Custom           no  no  no       12  0\n",
			err:   failed("font not embedded: Helvetica")},
	} {
		t.Run(c.name, func(t *testing.T) {
			or := func(v, fallback string) string {
				if v == "" {
					return fallback
				}
				return v
			}
			notes, err := documents.CheckPDF(
				documents.Source{Name: "resume.md", Markdown: or(c.markdown, atsResume), Letter: c.letter},
				documents.PDF{Raw: or(c.raw, twoPages), Layout: or(c.layout, twoPages), Fonts: or(c.fonts, fontsOK)},
				contact, hint)
			checkResult(t, notes, err, c.notes, c.err)
		})
	}
}

func TestPDFCheckWithoutPDFFonts(t *testing.T) {
	notes, err := documents.CheckPDF(documents.Source{Name: "cover-letter.md", Letter: true},
		documents.PDF{Layout: "Dear Sam,\n"}, documents.Contact{}, "")
	checkResult(t, notes, err, []string{"        ATS: ok (characters, hyphens), 2 words, 1 page(s)"}, "")
}

// --- letter length boundaries -----------------------------------------------------

// The cap is a hard stop above it, and the minimum a warning below it; the words at the
// cap and at the minimum themselves pass.
func TestLetterLengthBoundaries(t *testing.T) {
	const bareLetterErr = "\n  cover-letter.md fails the letter checks:\n    - no 'Dear ...' line or subject line"
	for _, c := range []struct {
		name  string
		n     int
		notes []string
		err   string
	}{
		{name: "at the cap", n: 350, notes: []string{"        length: 350 words (cap 350)"}, err: bareLetterErr},
		{name: "over the cap", n: 351,
			err: "\n  cover-letter.md is 351 words. The hard cap is 350 (letterWordCap in workspace.json)." +
				"\n  Cut 1 words and build again."},
		{name: "at the minimum", n: 150, notes: []string{"        length: 150 words (cap 350)"}, err: bareLetterErr},
		{name: "under the minimum", n: 149,
			notes: []string{"        WARNING: 149 words, under the 150-word guide."}, err: bareLetterErr},
	} {
		t.Run(c.name, func(t *testing.T) {
			notes, err := gates(documents.Profile{}).CheckLetter("# Alex Quinn\n\n"+words(c.n)+"\n", "")
			checkResult(t, notes, err, c.notes, c.err)
		})
	}
}

// --- always-forbidden terms -------------------------------------------------------

// Four terms are forbidden whatever the Profile's NOT-available list says.
func TestAlwaysForbiddenTermsAreRefused(t *testing.T) {
	for _, term := range []string{"certification", "incident response", "threat detection", "security operations"} {
		for name, master := range map[string]string{"a Profile with a list": profile, "a Profile with no list": "# Master Profile\n"} {
			t.Run(name+"/"+term, func(t *testing.T) {
				got := gates(documents.Profile{Master: master}).FactErrors("Led "+term+" work at Acme.", false, "")
				if !slices.Contains(got, notAvailable(term)) {
					t.Errorf("errors = %q, want %q", got, notAvailable(term))
				}
			})
		}
	}
}
