package screens_test

import (
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const jobsMaster = `# Me

## Experience

### Harbour — Hobart

**Dates:** 2022 – Present
**Canonical title:** Engineer
**Approved variants:** Backend Engineer

- Built the API.
- Moved 30 services.

### Fernleaf — Perth

**Dates:** 2019 – 2022
**Canonical title:** Developer

- Wrote the docs.

## Education

### Robotics — Hobart

## Projects

- **Tide table** — A small app.
`

// entryForms is a signed-in Owner with a section of the Profile open.
type entryForms struct {
	*testing.T
	signed
	root, section string
}

func openEntries(t *testing.T, master, section string) entryForms {
	t.Helper()
	root := profileWorkspace(t, master, nil)
	return entryForms{t, startLists(t, root), root, section}
}

func (f entryForms) page() string {
	f.Helper()
	return f.get("/profile?section="+url.QueryEscape(f.section), "")
}

var (
	entryArticle = regexp.MustCompile(`(?s)<article class="entry-box" data-settled-box aria-label="([^"]*)">.*?</article>`)
	entryPost    = regexp.MustCompile(`(?s)<form [^>]*/profile/entry.*?</form>`)
)

// part is one form of an entry as a page draws it. A repeated entry's name is numbered: "Harbour 2".
func (f entryForms) part(page, entry, do string) string {
	f.Helper()
	inside := []string{page}
	if entry != "" {
		inside = nil
		seen := map[string]int{}
		for _, m := range entryArticle.FindAllStringSubmatch(page, -1) {
			name := m[1]
			if seen[name]++; seen[name] > 1 {
				name += " " + strconv.Itoa(seen[name])
			}
			if name == entry {
				inside = append(inside, m[0])
			}
		}
	}
	for _, box := range inside {
		for _, form := range entryPost.FindAllString(box, -1) {
			if strings.Contains(form, `name="do" value="`+do+`"`) {
				return form
			}
		}
	}
	f.Fatalf("no %s form for %q", do, entry)
	return ""
}

// fill is a form's request with the values typed into it.
func (f entryForms) fill(page, entry, do string, typed url.Values) (action string, values url.Values) {
	f.Helper()
	form := f.part(page, entry, do)
	values = url.Values{"do": {do}}
	if entry != "" {
		values.Set("entry", hiddenValue(f.T, form, "entry"))
		values.Set("was", hiddenValue(f.T, form, "was"))
	}
	maps.Copy(values, typed)
	return address(f.T, form, "hx-post", "/profile/entry"), values
}

func (f entryForms) send(page, entry, do string, typed url.Values) string {
	f.Helper()
	action, values := f.fill(page, entry, do, typed)
	return f.form(action, values)
}

func (f entryForms) holds(want string) {
	f.Helper()
	if got := masterProfile(f.T, f.root); got != want {
		f.Errorf("the Profile is\n%s\nwant\n%s", got, want)
	}
}

func TestProfileJobsAreBoxesWithMenus(t *testing.T) {
	t.Parallel()
	f := openEntries(t, jobsMaster, "Experience")
	page := f.page()
	says(t, page, "2 jobs. Open a part to edit it.", "<h3>Harbour</h3>", "Engineer, 2022 to now", "Developer, 2019 to 2022",
		"Job details", "Job titles", "Engineer and 1 other", "What you did", "2 points", "Add a job")
	if n := strings.Count(page, `class="entry-part"`); n != 6 {
		t.Errorf("%d menus for two jobs, want 6", n)
	}
	if open := regexp.MustCompile(`<details class="entry-part" id="([^"]*)"[^>]* open>`).FindAllStringSubmatch(page, -1); len(open) != 1 || !strings.HasSuffix(open[0][1], "-points") {
		t.Errorf("open menus = %q, want only what the newest job did", open)
	}
	silent(t, page, "Move Harbour up")
	f.section = "Projects"
	says(t, f.page(), "1 project.", "Tide table", "A small app.")
	f.section = "Education"
	says(t, f.page(), "1 course.", "Robotics", "Add a course")
}

// Each menu writes only its own lines, says so beside itself, and can be undone.
func TestProfileEntryMenusSaveOnTheirOwn(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		section, entry, do string
		typed              url.Values
		says, old, new     string
	}{
		"details": {"Experience", "Fernleaf", "details", url.Values{"name": {" Fernleaf  Labs "}, "place": {"Geelong"}, "from": {"2019"}, "to": {"2023"}},
			"Fernleaf Labs · Job details saved", "Fernleaf — Perth\n\n**Dates:** 2019 – 2022", "Fernleaf Labs — Geelong\n\n**Dates:** 2019 – 2023"},
		"still there": {"Experience", "Fernleaf", "details", url.Values{"name": {"Fernleaf"}, "place": {"Perth"}, "from": {"2019"}, "to": {"2022"}, "now": {"1"}},
			"Fernleaf · Job details saved", "2019 – 2022", "2019 – Present"},
		"titles": {"Experience", "Harbour", "titles", url.Values{"title": {"Lead Engineer"}, "variant": {"Backend Engineer", "SRE, Backend Engineer, "}},
			"Harbour · Job titles saved", "**Canonical title:** Engineer\n**Approved variants:** Backend Engineer", "**Canonical title:** Lead Engineer\n**Approved variants:** Backend Engineer, SRE"},
		"points": {"Experience", "Harbour", "points", url.Values{"point": {"Moved 30 services.", " ", "Ran it\r\n\r\non call."}},
			"Harbour · What you did saved", "- Built the API.\n- Moved 30 services.", "- Moved 30 services.\n- Ran it\n  on call."},
		"project": {"Projects", "Tide table", "details", url.Values{"name": {"Tide table"}, "text": {"A bigger app."}},
			"Tide table · Project details saved", "A small app.", "A bigger app."},
	} {
		t.Run(name, func(t *testing.T) {
			f := openEntries(t, jobsMaster, tc.section)
			answer := f.send(f.page(), tc.entry, tc.do, tc.typed)
			says(t, answer, tc.says, "Undo")
			if !strings.Contains(jobsMaster, tc.old) {
				t.Fatalf("the Profile never held %q", tc.old)
			}
			f.holds(strings.Replace(jobsMaster, tc.old, tc.new, 1))
			f.form(address(t, answer, "hx-post", "/undo"), nil)
			f.holds(jobsMaster)
		})
	}
}

func TestProfileEntryListChanges(t *testing.T) {
	t.Parallel()
	order := func(f entryForms) string {
		experience, _, _ := strings.Cut(masterProfile(f.T, f.root), "## Education")
		var names []string
		for _, m := range regexp.MustCompile(`(?m)^### (\w+)`).FindAllStringSubmatch(experience, -1) {
			names = append(names, m[1])
		}
		return strings.Join(names, " ")
	}
	for name, tc := range map[string]struct {
		entry, do   string
		typed       url.Values
		says, order string
	}{
		"add":    {"", "add", url.Values{"name": {"Quill"}, "title": {"Staff Engineer"}, "from": {"2026"}, "now": {"1"}}, "Quill added", "Quill Harbour Fernleaf"},
		"move":   {"Fernleaf", "up", nil, "Fernleaf moved up", "Fernleaf Harbour"},
		"remove": {"Harbour", "remove", nil, "Harbour removed", "Fernleaf"},
	} {
		t.Run(name, func(t *testing.T) {
			f := openEntries(t, jobsMaster, "Experience")
			answer := f.send(f.page(), tc.entry, tc.do, tc.typed)
			says(t, answer, tc.says)
			if got := order(f); got != tc.order {
				t.Errorf("jobs = %s, want %s", got, tc.order)
			}
			f.form(address(t, answer, "hx-post", "/undo"), nil)
			f.holds(jobsMaster)
		})
	}
}

// Saving a menu untouched writes nothing.
func TestProfileEntryUnchangedSaysSo(t *testing.T) {
	t.Parallel()
	f := openEntries(t, jobsMaster, "Experience")
	answer := f.send(f.page(), "Fernleaf", "points", url.Values{"point": {"Wrote the docs."}})
	says(t, answer, "No changes to Fernleaf")
	silent(t, answer, `hx-post="`+f.base+`/undo`)
	f.holds(jobsMaster)
}

// A refusal names the one field at fault and writes nothing.
func TestProfileEntryRefusals(t *testing.T) {
	t.Parallel()
	f := openEntries(t, jobsMaster, "Experience")
	page := f.page()
	for name, tc := range map[string]struct {
		entry, do   string
		typed       url.Values
		says, field string
	}{
		"no employer":   {"Harbour", "details", url.Values{"name": {" "}, "from": {"2022"}}, "Enter the employer", "name"},
		"no start":      {"Harbour", "details", url.Values{"name": {"Harbour"}, "to": {"2023"}}, "Enter when it started", "from"},
		"no title":      {"Harbour", "titles", nil, "Enter your title", "title"},
		"new, no title": {"", "add", url.Values{"name": {"Quill"}}, "Enter your title", "title"},
	} {
		t.Run(name, func(t *testing.T) {
			f := entryForms{t, f.signed, f.root, f.section}
			says(t, f.send(page, tc.entry, tc.do, tc.typed), tc.says, `data-field="`+tc.field+`"`)
			f.holds(jobsMaster)
		})
	}
}

// Two windows: a menu someone else saved asks first, one they left alone saves, and a move
// or removal of a job that has changed is refused.
func TestProfileEntryChangedElsewhere(t *testing.T) {
	t.Parallel()
	f := openEntries(t, jobsMaster, "Experience")
	stale := f.page()
	f.send(stale, "Harbour", "points", url.Values{"point": {"Theirs."}})
	theirs := masterProfile(t, f.root)

	mine := url.Values{"point": {"Mine."}}
	answer := f.send(stale, "Harbour", "points", mine)
	says(t, answer, "setting-conflict", "Theirs.", "Save what I typed")
	f.holds(theirs)

	_, first := f.fill(stale, "Harbour", "remove", nil)
	harbour := first.Get("entry")
	for _, do := range []string{"remove", "up"} {
		action, values := f.fill(stale, "Fernleaf", do, nil)
		values.Set("entry", harbour)
		if res, text := f.post(action, "application/x-www-form-urlencoded", strings.NewReader(values.Encode())); res.StatusCode != http.StatusConflict {
			t.Errorf("%s of a changed job: status %d: %s", do, res.StatusCode, text)
		}
	}
	f.holds(theirs)

	says(t, f.send(stale, "Harbour", "titles", url.Values{"title": {"Lead"}}), "Job titles saved")
	mine.Set("over", regexp.MustCompile(`name="over" value="([^"]+)"`).FindStringSubmatch(answer)[1])
	says(t, f.send(stale, "Harbour", "points", mine), "What you did saved")
	if got := masterProfile(t, f.root); !strings.Contains(got, "- Mine.") || strings.Contains(got, "Theirs.") || !strings.Contains(got, "title:** Lead") {
		t.Errorf("after both saves:\n%s", got)
	}
}

// Two jobs at one employer are two boxes, and a change goes to the one it was made in.
func TestProfileEntriesWithOneName(t *testing.T) {
	t.Parallel()
	master := strings.Replace(jobsMaster, "### Fernleaf — Perth", "### Harbour — Perth", 1)
	f := openEntries(t, master, "Experience")
	says(t, f.send(f.page(), "Harbour 2", "points", url.Values{"point": {"Second."}}), "What you did saved")
	f.holds(strings.Replace(master, "Wrote the docs.", "Second.", 1))
}

// A job written some other way keeps its box, and is edited there as Markdown.
func TestProfileEntryInItsOwnLayoutIsEditedAsText(t *testing.T) {
	t.Parallel()
	odd := "### Fernleaf — Perth\n\nA paragraph <script>alert(1)</script> of my own.\n\n#### A sub-heading\n"
	at := strings.Index(jobsMaster, "### Fernleaf")
	master := jobsMaster[:at] + odd + "\n## Education\n\n- Robotics, Hobart\n"
	f := openEntries(t, master, "Experience")
	page := f.page()
	says(t, page, "Edit as text", "edited as Markdown", "A paragraph")
	silent(t, page, "<script>alert(1)")
	form := f.part(page, "Fernleaf — Perth", "source")
	says(t, form, "#### A sub-heading")
	says(t, f.send(page, "Fernleaf — Perth", "source", url.Values{"source": {strings.Replace(odd, "of my own", "of mine", 1)}}), "Fernleaf — Perth saved")
	f.holds(strings.Replace(master, "of my own", "of mine", 1))
	now := masterProfile(t, f.root)
	says(t, f.send(f.page(), "Fernleaf — Perth", "source", url.Values{"source": {"### Fernleaf\n\ntext\n\n## Another section\n"}}), "Leave out ## headings")
	f.holds(now)
}

// The first job of an empty or missing section makes the section.
func TestProfileFirstEntry(t *testing.T) {
	t.Parallel()
	for name, master := range map[string]string{
		"empty":   "# Me\n\n## Experience\n",
		"missing": "# Me\n\n## Contact\n\n- Name: Sam\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := openEntries(t, master, "Experience")
			page := f.page()
			says(t, page, "Nothing here yet.", "Add a job")
			says(t, f.send(page, "", "add", url.Values{"name": {"Quill"}, "title": {"Engineer"}}), "Quill added", "<h3>Quill</h3>")
			if got := masterProfile(t, f.root); !strings.HasPrefix(got, "# Me\n") || strings.Count(got, "## Experience\n") != 1 || !strings.Contains(got, "### Quill\n") {
				t.Errorf("the Profile is\n%s", got)
			}
		})
	}
}

// Only a section that is a list of entries has any to change.
func TestProfileEntryNeedsItsSection(t *testing.T) {
	t.Parallel()
	f := openEntries(t, contactMaster, "Experience")
	action, values := f.fill(f.page(), "", "add", url.Values{"name": {"X"}, "title": {"Y"}})
	for _, section := range []string{"Contact", "Nope"} {
		res, _ := f.post(strings.Replace(action, "Experience", section, 1), "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("an entry in %s: status %d", section, res.StatusCode)
		}
	}
	f.holds(contactMaster)
}
