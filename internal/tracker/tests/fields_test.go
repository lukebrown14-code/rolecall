package tracker_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// fieldWed is a Wednesday afternoon.
var fieldWed = time.Date(2026, time.November, 18, 15, 30, 0, 0, time.UTC)

func fieldClock() time.Time { return fieldWed }

func fieldByKey(t *testing.T, fields []tracker.Field, key tracker.FieldKey) tracker.Field {
	t.Helper()
	i := slices.IndexFunc(fields, func(f tracker.Field) bool { return f.Key == key })
	if i < 0 {
		t.Fatalf("no field %q", key)
	}
	return fields[i]
}

func fieldValues(choices []tracker.FieldChoice) []string {
	var out []string
	for _, c := range choices {
		out = append(out, c.Value)
	}
	return out
}

func fieldLayout(fields []tracker.Field) []string {
	var out []string
	for _, f := range fields {
		out = append(out, strings.Join([]string{string(f.Key), f.Label, f.Group}, "/"))
	}
	return out
}

func TestAddAndEditDeclareTheirFields(t *testing.T) {
	t.Parallel()
	add := tracker.AddFields([]string{"SWE", "Platform"}, fieldClock)
	want := []string{"url/URL/", "title/Title/", "company/Company/", "track/Track/", "closes/Closes/", "fit/Fit/",
		"location/Location/", "work_arrangement/Work arrangement/", "cover_letter_requirement/Cover letter requirement/"}
	if got := fieldLayout(add); !reflect.DeepEqual(got, want) {
		t.Errorf("Add fields %q", got)
	}
	edit := tracker.EditFields(store.Application{Track: "SWE", Status: store.StatusRejected}, []string{"SWE"}, fieldClock)
	want = []string{"url/URL/Role", "title/Title/Role", "company/Company/Role", "track/Track/Role", "closes/Closes/Role", "fit/Fit/Role",
		"cover_letter_requirement/Cover letter requirement/Role", "location/Location/Role", "work_arrangement/Work arrangement/Role",
		"next_step_at/When/Next step", "next_step_what/What/Next step", "close_reason/Reason/Closed"}
	if got := fieldLayout(edit); len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("Edit fields %q", got)
	}
	for key, kind := range map[tracker.FieldKey]tracker.FieldKind{
		tracker.KeyURL: tracker.KindURL, tracker.KeyTitle: tracker.KindText, tracker.KeyCompany: tracker.KindText, tracker.KeyTrack: tracker.KindChoice,
		tracker.KeyCloses: tracker.KindDate, tracker.KeyFit: tracker.KindChoice, tracker.KeyCoverLetterRequirement: tracker.KindChoice,
		tracker.KeyNextAt: tracker.KindDateTime, tracker.KeyNextWhat: tracker.KindText, tracker.KeyCloseReason: tracker.KindChoice,
	} {
		if f := fieldByKey(t, edit, key); f.Kind != kind {
			t.Errorf("%s is kind %d, want %d", key, f.Kind, kind)
		}
	}
	if got := fieldValues(fieldByKey(t, edit, tracker.KeyFit).Choices); !reflect.DeepEqual(got, []string{"", "Strong", "Good", "Marginal", "Poor"}) {
		t.Errorf("Fit choices %q", got)
	}
	if got := fieldByKey(t, add, tracker.KeyTrack).Value; got != "SWE" {
		t.Errorf("Add opens on Track %q, want the first", got)
	}
}

// Every field takes what it should and refuses what it should, with the words the Desktop app shows.
func TestEachFieldAcceptsAndRefuses(t *testing.T) {
	t.Parallel()
	closed := store.Application{Track: "SWE", Status: store.StatusWithdrawn, URL: "saved by hand", CloseReason: "moved_interstate"}
	edit := tracker.EditFields(closed, []string{"SWE", "Platform"}, fieldClock)
	first := tracker.AddFields(nil, fieldClock)
	const (
		urlErr   = "URL must start with https://"
		dateHelp = "Not a date. Try one of these: " + tracker.DateHint
		stepHelp = dateHelp + " · with a time: fri 9:00"
	)
	for _, tc := range []struct {
		fields []tracker.Field
		key    tracker.FieldKey
		accept []string
		refuse map[string]string
	}{
		{edit, tracker.KeyURL, []string{"", "https://jobs.example.test/1", "http://example.test", "saved by hand"},
			map[string]string{"example.test/1": urlErr, "ftp://example.test": urlErr, "Developer": urlErr, "https://": urlErr}},
		{edit, tracker.KeyTitle, []string{"Developer"}, map[string]string{"": "Title is required", "  ": "Title is required"}},
		{edit, tracker.KeyCompany, []string{"Acme"}, map[string]string{"": "Company is required"}},
		{edit, tracker.KeyTrack, []string{"SWE", "Platform"}, map[string]string{"Nursing": "Track is not one of the choices"}},
		{first, tracker.KeyTrack, []string{"Nursing"}, map[string]string{"": "Track is required", "a/b": "Track name cannot contain /", "_archive": "Track name cannot be _archive",
			"manual-sweeps": "Track name cannot be manual-sweeps", ".git": "Track name cannot start with ."}},
		{edit, tracker.KeyCloses, []string{"", "today", "fri", "+7d", "30 Nov", "30/11/2027", "2026-12-01"},
			map[string]string{"soon": dateHelp, "2026-02-30": "Closes isn't a real date", "31/04/2027": "Closes isn't a real date"}},
		{edit, tracker.KeyFit, []string{"", "Strong", "Good", "Marginal", "Poor"}, map[string]string{"Great": "Fit is not one of the choices", "good": "Fit is not one of the choices"}},
		{edit, tracker.KeyCoverLetterRequirement, store.CoverLetterRequirements, map[string]string{"yes": "Cover letter requirement is not one of the choices"}},
		{edit, tracker.KeyNextAt, []string{"", "tomorrow 14:30", "fri 9:00", "30 Nov", "2026-10-04T10:30"},
			map[string]string{"someday": stepHelp, "fri 25:00": "Next step isn't a real date or time", "2026-02-30T10:00": "Next step isn't a real date or time"}},
		{edit, tracker.KeyNextWhat, []string{"", "Phone screen, with Sam"}, nil},
		{edit, tracker.KeyCloseReason, []string{"", "no-response", "after-screen", "after-interview", "salary", "role-closed", "took-offer", "other", "moved_interstate"},
			map[string]string{"ghosted": "Reason is not one of the choices"}},
	} {
		f := fieldByKey(t, tc.fields, tc.key)
		for _, v := range tc.accept {
			if err := f.Check(v); err != nil {
				t.Errorf("%s refused %q: %v", tc.key, v, err)
			}
		}
		for v, want := range tc.refuse {
			if err := f.Check(v); err == nil || err.Error() != want {
				t.Errorf("%s.Check(%q) = %v, want %q", tc.key, v, err, want)
			}
		}
	}
}

// A Track that workspace.json no longer lists stays the chosen one, so saving an untouched
// form does not move the Application off it.
func TestEditKeepsATrackThatIsNotListed(t *testing.T) {
	t.Parallel()
	listed := []string{"SWE", "Platform"}
	a := store.Application{Track: "Legacy", Status: store.StatusLead}
	f := fieldByKey(t, tracker.EditFields(a, listed, fieldClock), tracker.KeyTrack)
	if got := fieldValues(f.Choices); f.Value != "Legacy" || !reflect.DeepEqual(got, []string{"SWE", "Platform", "Legacy"}) {
		t.Errorf("Track %q of %q", f.Value, got)
	}
	if err := f.Check(f.Value); err != nil {
		t.Errorf("the saved Track is refused: %v", err)
	}
	if !reflect.DeepEqual(listed, []string{"SWE", "Platform"}) {
		t.Errorf("the caller's Tracks changed: %q", listed)
	}
}

func TestEditPlanValidatesNextStepAndPeople(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what    string
		person  tracker.PersonInput
		key     tracker.FieldKey
		message string
	}{
		{what: "Screen", key: tracker.KeyNextAt, message: "Add a date, or clear What"},
		{person: tracker.PersonInput{Role: "Recruiter"}, key: tracker.KeyContactName, message: "Add a name or an email, or clear Their role"},
		{person: tracker.PersonInput{Reach: "sam@"}, key: tracker.KeyContactReach, message: "Enter an email like you@example.com"},
		{person: tracker.PersonInput{Reach: "sam@example"}, key: tracker.KeyContactReach, message: "Enter an email like you@example.com"},
		{person: tracker.PersonInput{Reach: "Sam <sam@example.test>"}, key: tracker.KeyContactReach, message: "Enter an email like you@example.com"},
		{person: tracker.PersonInput{Reach: "example.test/in/sam"}, key: tracker.KeyContactReach, message: "Use an email address or a link starting https://"},
	} {
		a := store.Application{Track: "SWE"}
		form := editFormOf(a, map[tracker.FieldKey]string{tracker.KeyNextWhat: tc.what})
		form.People = []tracker.PersonInput{tc.person}
		_, refused := form.Plan(a, "", []string{"SWE"}, fieldClock)
		want := tracker.EditError{Key: tc.key, Message: tc.message}
		if tc.key == tracker.KeyNextAt {
			want.Row = -1
		}
		if len(refused) != 1 || refused[0] != want {
			t.Errorf("got %+v, want %+v", refused, want)
		}
	}
}

func TestOnlyAClosedApplicationAsksWhy(t *testing.T) {
	t.Parallel()
	for _, status := range []string{store.StatusLead, store.StatusDraft, store.StatusApplied, store.StatusInterviewing, store.StatusOffer, store.StatusDismissed} {
		fields := tracker.EditFields(store.Application{Status: status}, nil, fieldClock)
		if slices.ContainsFunc(fields, func(f tracker.Field) bool { return f.Key == tracker.KeyCloseReason }) {
			t.Errorf("%s asks why it closed", status)
		}
	}
	for _, status := range []string{store.StatusRejected, store.StatusWithdrawn} {
		fieldByKey(t, tracker.EditFields(store.Application{Status: status}, nil, fieldClock), tracker.KeyCloseReason)
	}
	for reason, want := range map[string]string{"after-screen": "After screen", "moved_interstate": "Moved interstate", "": ""} {
		if got := tracker.CloseReasonLabel(reason); got != want {
			t.Errorf("CloseReasonLabel(%q) = %q, want %q", reason, got, want)
		}
	}
}

func TestReadAnswersNormalisesAsMetaHoldsThem(t *testing.T) {
	t.Parallel()
	raw := map[tracker.FieldKey]string{tracker.KeyTitle: " Developer ", tracker.KeyCompany: " Acme", tracker.KeyTrack: "SWE", tracker.KeyURL: " https://example.test ",
		tracker.KeyCloses: "30 Nov", tracker.KeyFit: "Good", tracker.KeyNextAt: "fri 9:00", tracker.KeyNextWhat: " Screen "}
	got := tracker.ReadAnswers(func(k tracker.FieldKey) string { return raw[k] }, fieldWed)
	want := tracker.FormAnswers{Title: " Developer ", Company: " Acme", Track: "SWE", URL: " https://example.test ", Closes: "2026-11-30", Fit: "Good",
		NextAt: "2026-11-20T09:00", NextWhat: "Screen"}
	if got != want {
		t.Errorf("answers %+v", got)
	}
	create := store.CreateFields{Title: "Developer", Company: "Acme", Track: "SWE", URL: "https://example.test", Closes: "2026-11-30", Fit: "Good"}
	if c := got.CreateFields(); c != create {
		t.Errorf("create fields %+v", c)
	}
}

// fieldSaved is an Application, imported and read back through store.
func fieldSaved(t *testing.T, status, extra string) (*store.Store, store.Application) {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, "jobs", "SWE", "x")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "schema: 1\ntitle: Developer\ncompany: Acme\ntrack: SWE\n" + extra + "status_log:\n  - {status: " + status + ", at: 2026-01-01T00:00:00Z}\n"
	if err := os.WriteFile(filepath.Join(folder, "meta.yml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(`{"tracks":["SWE"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, fieldReread(t, s, folder)
}

func fieldReread(t *testing.T, s *store.Store, folder string) store.Application {
	t.Helper()
	a, err := s.Rescan(folder)
	if err != nil || a == nil || a.Malformed != nil {
		t.Fatal(a, err)
	}
	return *a
}

func editPatch(t *testing.T, a store.Application, form tracker.EditForm) tracker.EditPatch {
	t.Helper()
	plan, refused := form.Plan(a, "", []string{"SWE"}, fieldClock)
	if len(refused) != 0 {
		t.Fatalf("edit refused: %+v", refused)
	}
	return plan.Patch
}

const fieldSavedExtra = "closes: 2026-12-01\nfit: Good\nnext_step: {at: 2026-10-01T10:30, what: Screen}\n" +
	"contacts:\n  - {name: Sam, role: Recruiter, email: sam@example.test, url: \"https://example.test/in/sam\"}\n  - {name: Kim}\n"

func TestAnUntouchedEditChangesNothing(t *testing.T) {
	t.Parallel()
	_, a := fieldSaved(t, store.StatusRejected, fieldSavedExtra+"close_reason: moved_interstate\n")
	if p := editPatch(t, a, editFormOf(a, nil)); !p.Empty() {
		t.Errorf("patch %+v", p)
	}
}

func TestEditPreservesLegacyResumeOnly(t *testing.T) {
	t.Parallel()
	_, a := fieldSaved(t, store.StatusLead, "resume_only: true\n")
	form := editFormOf(a, map[tracker.FieldKey]string{tracker.KeyTitle: "Engineer"})
	if got := form.Opened[tracker.KeyCoverLetterRequirement]; got != store.LetterOmitted {
		t.Fatalf("cover letter requirement = %q, want omitted", got)
	}
	want := tracker.EditPatch{Scalars: map[string]string{"title": "Engineer"}}
	if patch := editPatch(t, a, form); !reflect.DeepEqual(patch, want) {
		t.Errorf("patch = %+v, want %+v", patch, want)
	}
}

func TestEditPatchesOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	s, a := fieldSaved(t, store.StatusRejected, fieldSavedExtra)
	form := editFormOf(a, map[tracker.FieldKey]string{tracker.KeyTitle: " Engineer ", tracker.KeyCoverLetterRequirement: store.LetterOmitted,
		tracker.KeyNextAt: "fri 9:00", tracker.KeyCloseReason: "salary"})
	form.People[0].Name = " Alex "
	p := editPatch(t, a, form)
	if want := map[string]string{"title": "Engineer", store.KeyCoverLetterRequirement: store.LetterOmitted}; !reflect.DeepEqual(p.Scalars, want) {
		t.Errorf("scalars %v", p.Scalars)
	}
	if p.NextStep == nil || p.NextStep.To == nil || *p.NextStep.To != (store.NextStep{At: "2026-11-20T09:00", What: "Screen"}) {
		t.Errorf("next step %+v", p.NextStep)
	}
	// The address was left alone, so the first contact keeps both its email and its link.
	want := []store.Contact{{Name: "Alex", Role: "Recruiter", Email: "sam@example.test", URL: "https://example.test/in/sam"}, {Name: "Kim"}}
	if p.Contacts == nil || !reflect.DeepEqual(*p.Contacts, want) {
		t.Errorf("contacts %+v", p.Contacts)
	}
	if err := p.Apply(s, a.Folder); err != nil {
		t.Fatal(err)
	}
	got := fieldReread(t, s, a.Folder)
	if got.Title != "Engineer" || !got.ResumeOnly || got.NextStep.At != "2026-11-20T09:00" || !reflect.DeepEqual(got.Contacts, want) || got.CloseReason != "salary" {
		t.Errorf("saved %+v", got)
	}
}

func TestEditRemovesWhatWasCleared(t *testing.T) {
	t.Parallel()
	s, a := fieldSaved(t, store.StatusWithdrawn, fieldSavedExtra+"close_reason: salary\n")
	form := editFormOf(a, map[tracker.FieldKey]string{tracker.KeyNextAt: "", tracker.KeyNextWhat: "", tracker.KeyCloseReason: ""})
	form.People = form.People[1:]
	p := editPatch(t, a, form)
	if p.NextStep == nil || p.NextStep.To != nil || p.CloseReason == nil || *p.CloseReason != "" || p.Scalars != nil {
		t.Errorf("patch %+v", p)
	}
	if err := p.Apply(s, a.Folder); err != nil {
		t.Fatal(err)
	}
	got := fieldReread(t, s, a.Folder)
	if got.NextStep != nil || got.CloseReason != "" || !reflect.DeepEqual(got.Contacts, []store.Contact{{Name: "Kim"}}) {
		t.Errorf("saved %+v", got)
	}
}

func TestANewContactAddressIsAnEmailOrALink(t *testing.T) {
	t.Parallel()
	a := store.Application{}
	for typed, want := range map[string]store.Contact{
		"sam@example.test":            {Email: "sam@example.test"},
		"https://example.test/in/sam": {URL: "https://example.test/in/sam"},
		"http://example.test/in/sam":  {URL: "http://example.test/in/sam"},
		"httpteam@example.test":       {Email: "httpteam@example.test"},
	} {
		form := editFormOf(a, nil)
		form.People = []tracker.PersonInput{{Reach: typed}}
		p := editPatch(t, a, form)
		if p.Contacts == nil || !reflect.DeepEqual(*p.Contacts, []store.Contact{want}) {
			t.Errorf("%q: %+v", typed, p.Contacts)
		}
	}
}

func TestParseDate(t *testing.T) {
	t.Parallel()
	tuesday := time.Date(2026, time.November, 17, 15, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"2026-12-01", "2026-12-01", true},
		{"2026-02-30", "", false},
		{"today", "2026-11-17", true},
		{"Tomorrow", "2026-11-18", true},
		{"+7d", "2026-11-24", true},
		{"+2w", "2026-12-01", true},
		{"+0d", "2026-11-17", true},
		{"30 Nov", "2026-11-30", true},
		{"30 november", "2026-11-30", true},
		{"17 Nov", "2026-11-17", true}, // today counts
		{"16 Nov", "2027-11-16", true}, // already passed: next year
		{"3 jan", "2027-01-03", true},
		{"30/11", "2026-11-30", true},
		{"30/11/2027", "2027-11-30", true},
		{"1 Mar 2025", "2025-03-01", true},
		{"29 Feb", "2028-02-29", true}, // waits for a leap year
		{"31 Apr", "", false},
		{"32 Nov", "", false},
		{"soon", "", false},
		{"", "", false},
	} {
		got, ok := tracker.ParseDate(tc.in, tuesday)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseDate(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseNextStepAt(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{
		"2026-10-05":       "2026-10-05",
		"2026-10-05T09:00": "2026-10-05T09:00",
		"tomorrow 14:30":   "2026-10-02T14:30",
		"+1w 9:05":         "2026-10-08T09:05",
		"30 Nov 10:00":     "2026-11-30T10:00",
	} {
		if got, ok := tracker.ParseNextStepAt(in, now); !ok || got != want {
			t.Errorf("ParseNextStepAt(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"soon", "tomorrow 25:00", "2026-02-30T10:00", "10:30"} {
		if got, ok := tracker.ParseNextStepAt(in, now); ok {
			t.Errorf("ParseNextStepAt(%q) = %q, want unreadable", in, got)
		}
	}
}

// A weekday name is the next such day, never today, with or without a time.
func TestDatesTakeWeekdayNames(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"fri":      "2026-11-20",
		"Friday":   "2026-11-20",
		"next fri": "2026-11-20",
		"thurs":    "2026-11-19",
		"tue":      "2026-11-24",
		"wed":      "2026-11-25", // today is "today"
		"sun":      "2026-11-22",
	} {
		if got, ok := tracker.ParseDate(in, fieldWed); !ok || got != want {
			t.Errorf("ParseDate(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"fr", "fridays", "frx"} {
		if got, ok := tracker.ParseDate(in, fieldWed); ok {
			t.Errorf("ParseDate(%q) = %q, want unreadable", in, got)
		}
	}
	if got, ok := tracker.ParseNextStepAt("fri 9:00", fieldWed); !ok || got != "2026-11-20T09:00" {
		t.Errorf("ParseNextStepAt(fri 9:00) = %q, %v", got, ok)
	}
}

// Closes and the next step show one list of date forms, every one of which they read, and
// echo a typed date back.
func TestDateFieldsShowTheirFormsAndEcho(t *testing.T) {
	t.Parallel()
	fields := tracker.EditFields(store.Application{}, nil, fieldClock)
	closes, when := fieldByKey(t, fields, tracker.KeyCloses), fieldByKey(t, fields, tracker.KeyNextAt)
	if closes.Placeholder != tracker.DateHint || when.Placeholder != tracker.DateHint {
		t.Errorf("placeholders %q, %q", closes.Placeholder, when.Placeholder)
	}
	for _, form := range strings.Split(tracker.DateHint, " · ") {
		if _, ok := tracker.ParseDate(form, fieldWed); !ok {
			t.Errorf("the hint offers %q, which Closes refuses", form)
		}
	}
	for got, want := range map[string]string{
		closes.Echo("tomorrow"): "→ Thu 19 Nov 2026",
		when.Echo("fri 9:00"):   "→ Fri 20 Nov 2026 09:00",
		when.Echo("30 Nov"):     "→ Mon 30 Nov 2026",
		closes.Echo("soon"):     "",
	} {
		if got != want {
			t.Errorf("echo %q, want %q", got, want)
		}
	}
}

// A saved next step reopens as it would be typed, and reads back to the same date.
func TestASavedNextStepReopensAsTyped(t *testing.T) {
	t.Parallel()
	for at, want := range map[string]string{
		"2026-11-21T09:00": "21 Nov 09:00",
		"2026-11-21":       "21 Nov",
		"2027-01-04":       "4 Jan",
		"2026-10-01T10:30": "1 Oct 2026 10:30", // past: "1 Oct" would be next year
		"2028-03-01":       "1 Mar 2028",       // more than a year off
		"someday":          "someday",
	} {
		a := store.Application{NextStep: &store.NextStep{At: at}}
		got := fieldByKey(t, tracker.EditFields(a, nil, fieldClock), tracker.KeyNextAt).Value
		if got != want {
			t.Errorf("%q reopens as %q, want %q", at, got, want)
		}
		if back, ok := tracker.ParseNextStepAt(got, fieldWed); at != "someday" && (!ok || back != at) {
			t.Errorf("%q reads back as %q, not %q", got, back, at)
		}
	}
}

func TestPayAndTermWording(t *testing.T) {
	t.Parallel()
	low, high, months := 900.0, 1100.0, 1
	f := store.AdFacts{PayMin: &low, PayMax: &high, PayUnit: store.PayDay, Currency: "AUD", EmploymentType: "contract", TermMonths: &months, Extension: "possible"}
	if text, warn := tracker.PayText(f, nil); text != "$900–1,100/day AUD · ~A$207k–253k/yr" || warn != "" {
		t.Errorf("pay %q %q", text, warn)
	}
	if got := tracker.TermText(f); got != "contract · 1 month · extension possible" {
		t.Errorf("term %q", got)
	}
	cents := 95.5
	if text, warn := tracker.PayText(store.AdFacts{PayMin: &cents, PayUnit: store.PayYear, Currency: "XXX"}, nil); text != "$95.50/year XXX" || warn == "" {
		t.Errorf("mislabelled, unknown currency: %q %q", text, warn)
	}
	if text, warn := tracker.PayText(store.AdFacts{}, nil); text != "" || warn != "" {
		t.Errorf("no pay: %q %q", text, warn)
	}
}
