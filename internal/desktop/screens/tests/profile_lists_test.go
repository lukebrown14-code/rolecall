package screens_test

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const listsMaster = contactMaster + `
## Headlines (approved per track)

| Track | Headline |
| :-- | :-- |
| swe | Backend Engineer |

## Technical Skills

- **Languages:** Go, SQL
- **Tools:** Docker
`

// listForms are the forms of the list one part of the Profile is shown as.
func listForms(t *testing.T, page, part string) string {
	t.Helper()
	return between(t, page, `<section class="part" id="`+part+`"`, `</section>`)
}

func partID(t *testing.T, page, title string) string {
	t.Helper()
	m := regexp.MustCompile(`<section class="part" id="([^"]+)"[^>]* aria-label="` + title + `"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the page has no part named %s", title)
	}
	return m[1]
}

// A list takes one line or word at a time, leaves the rest of the file alone, and can be undone.
func TestProfileListAddsAndRemovesOneLine(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		section, title string
		typed          url.Values
		says, old, new string
	}{
		"add words":   {"Key Skills keyword pool", "Key Skills", url.Values{"add": {"Rust, go, AWS"}}, "Added Rust and AWS", "Go, SQL, Docker", "Go, SQL, Docker, Rust, AWS"},
		"remove word": {"Key Skills keyword pool", "Key Skills", url.Values{"remove": {"1"}}, "Removed SQL", "Go, SQL, Docker", "Go, Docker"},
		"add line":    {"Technical Skills", "Technical Skills", url.Values{"add": {"Cloud: AWS"}}, "Added Cloud: AWS", "- **Tools:** Docker\n", "- **Tools:** Docker\n- Cloud: AWS\n"},
		"remove line": {"Technical Skills", "Technical Skills", url.Values{"remove": {"0"}}, "Removed Languages: Go, SQL", "- **Languages:** Go, SQL\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := profileWorkspace(t, listsMaster, nil)
			s := startLists(t, root)
			page := s.get("/profile?section="+url.QueryEscape(tc.section), "")
			form := listForms(t, page, partID(t, page, tc.title))
			tc.typed.Set("was", hiddenValue(t, form, "was"))
			done := s.form(address(t, form, "hx-post", "/profile/line"), tc.typed)
			says(t, done, tc.says, "Undo")
			if got, want := masterProfile(t, root), strings.Replace(listsMaster, tc.old, tc.new, 1); got != want {
				t.Fatalf("master-profile.md =\n%s\nwant\n%s", got, want)
			}
			// The list drawn before the change is out of date, so its places are not used.
			says(t, s.form(address(t, form, "hx-post", "/profile/line"), tc.typed), "changed since it was drawn")
			s.form(address(t, done, "hx-post", "/undo"), nil)
			if got := masterProfile(t, root); got != listsMaster {
				t.Errorf("after Undo =\n%s", got)
			}
		})
	}
}

// A part that holds more than a list keeps its text and its editor.
func TestProfileListLeavesOtherMarkdownAsText(t *testing.T) {
	t.Parallel()
	master := strings.Replace(listsMaster, "Go, SQL, Docker", "Go, SQL\n\nI know these well.", 1)
	s := startLists(t, profileWorkspace(t, master, nil))
	page := s.get("/profile?section=Key+Skills+keyword+pool", "")
	part := listForms(t, page, partID(t, page, "Key Skills"))
	says(t, part, "I know these well.", "edit=1")
	silent(t, part, "/profile/line")
}

func TestProfileHeadlinesHaveAFieldForEachTrack(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, listsMaster, nil)
	s := startLists(t, root)
	page := s.get("/profile?section=Headlines+%28approved+per+track%29", "")
	form := editorForm(t, page)
	says(t, form, `value="Backend Engineer"`, "Save headlines")
	values := hiddenValues(form)
	values.Set("headline-0", "Platform Engineer | Go")
	done := s.form(address(t, form, "hx-post", "/profile/headlines"), values)
	says(t, done, "Headlines saved", "Undo")
	if got := masterProfile(t, root); !strings.Contains(got, `| swe | Platform Engineer \| Go |`) {
		t.Errorf("master-profile.md =\n%s", got)
	}
	says(t, s.form(address(t, form, "hx-post", "/profile/headlines"), values), "changed since this was drawn")
	s.form(address(t, done, "hx-post", "/undo"), nil)
	if got := masterProfile(t, root); got != listsMaster {
		t.Errorf("after Undo =\n%s", got)
	}
}

// A point is added from the page, without opening the job.
func TestProfileEntryTakesAnotherPoint(t *testing.T) {
	t.Parallel()
	f := openEntries(t, jobsMaster, "Experience")
	page := f.page()
	done := f.send(page, "Harbour", "point", url.Values{"add": {"Cut costs 20%."}})
	says(t, done, "What you did saved", "Undo")
	f.holds(strings.Replace(jobsMaster, "- Moved 30 services.\n", "- Moved 30 services.\n- Cut costs 20%.\n", 1))
	f.form(address(t, done, "hx-post", "/undo"), nil)
	f.holds(jobsMaster)
	says(t, f.send(f.page(), "Harbour", "point", url.Values{"add": {" "}}), "Write it first")
}

// An answer saves by itself, and its Undo puts back what was there, or nothing.
func TestProfileAnswerSavesAndUndoes(t *testing.T) {
	t.Parallel()
	d, s := evidenceWorkspace(t, "work_rights:\n  visa: Citizen\n  needs_sponsorship: false\n")
	page := d.get("/profile?view=answers")
	says(t, page, "Do you need sponsorship?", "When does your visa expire?", `value="Citizen"`)
	if !regexp.MustCompile(`value="false" aria-pressed="true">No<`).MatchString(page) {
		t.Error("the saved answer is not the one chosen")
	}
	answer := func(page, key, value string) string {
		t.Helper()
		form := ""
		for _, f := range regexp.MustCompile(`(?s)<form [^>]*/profile/answer.*?</form>`).FindAllString(page, -1) {
			if strings.Contains(f, `name="key" value="`+key+`"`) {
				form = f
			}
		}
		values := hiddenValues(form)
		values.Set("value", value)
		return d.post("/profile/answer", values)
	}
	held := func(field string) any {
		t.Helper()
		answers, err := s.FormAnswers()
		if err != nil {
			t.Fatal(err)
		}
		in, _ := answers.Answers["work_rights"].(map[string]any)
		return in[field]
	}
	done := answer(page, "work_rights.visa", "Permanent resident")
	says(t, done, "Work rights saved", "Undo")
	if got := held("visa"); got != "Permanent resident" {
		t.Errorf("visa = %v", got)
	}
	says(t, answer(page, "work_rights.visa", "Mine"), "changed while you were editing", "Permanent resident")
	d.post(strings.TrimPrefix(address(t, done, "hx-post", "/undo"), d.base), nil)
	if got := held("visa"); got != "Citizen" {
		t.Errorf("after Undo visa = %v", got)
	}
	silent(t, answer(d.get("/profile?view=answers"), "nope.nope", "x"), "Undo")
}

// The line on what an AI client may do shows only on the pages it writes from, and says what
// the Guardrail says.
func TestProfileSaysWhatTheAIMayDo(t *testing.T) {
	t.Parallel()
	d, s := evidenceWorkspace(t, "")
	const page = "/profile?view=evidence"
	silent(t, d.get("/profile"), "guard-line")
	says(t, d.get(page), "No AI client is connected, so nothing reads this page.", "about-your-ai")
	if err := s.RecordClientConnection(t.Context(), "Claude Code"); err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[store.GuardrailMode]string{store.GuardrailAsk: "<strong>asks you first</strong>", store.GuardrailBlock: "<strong>cannot</strong>", store.GuardrailAllow: "<strong>may change</strong>"} {
		if err := s.SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailProfile: mode}); err != nil {
			t.Fatal(err)
		}
		says(t, d.get(page), want, "?page=ai-guardrails")
	}
}
