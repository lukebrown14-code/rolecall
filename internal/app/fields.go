package app

import (
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The fields of the Add and Edit forms, declared once for every front end: what each is
// called, what it takes, what it refuses and what saving it writes. The front end only draws
// them.

// FieldKey names a field of the Add and Edit forms.
type FieldKey string

// The Add and Edit fields: the meta.yml key where a field writes one, else the part of
// next_step or of the first of contacts that it edits.
const (
	KeyURL                    FieldKey = "url"
	KeyTitle                  FieldKey = "title"
	KeyCompany                FieldKey = "company"
	KeyTrack                  FieldKey = "track"
	KeyCloses                 FieldKey = "closes"
	KeyFit                    FieldKey = "fit"
	KeyResumeOnly             FieldKey = "resume_only"
	KeyCoverLetterRequirement FieldKey = store.KeyCoverLetterRequirement
	KeyNextAt                 FieldKey = "next_step_at"
	KeyNextWhat               FieldKey = "next_step_what"
	KeyContactName            FieldKey = "contact_name"
	KeyContactRole            FieldKey = "contact_role"
	KeyContactReach           FieldKey = "contact_reach"
	KeyCloseReason            FieldKey = "close_reason"
)

// The desktop Add and Edit fields for where the role is and how it is worked
// (SCHEMA.md → location, work_arrangement).
const (
	KeyLocation        FieldKey = "location"
	KeyWorkArrangement FieldKey = "work_arrangement"
)

// The fields' labels. The next step's and the first contact's sit under their group's
// heading, so they need not repeat it: "Their role" is never read as the job's.
const (
	LabelURL          = "URL"
	LabelTitle        = "Title"
	LabelCompany      = "Company"
	LabelTrack        = "Track"
	LabelCloses       = "Closes"
	LabelFit          = "Fit"
	LabelResumeOnly   = "Resume only"
	LabelNextStep     = "When"
	LabelNextWhat     = "What"
	LabelContact      = "Name"
	LabelContactRole  = "Their role"
	LabelContactReach = "Email/link"
	LabelCloseReason  = "Reason"
	// The Desktop app's extra fields, worded as the design words them.
	LabelLocation        = "Location"
	LabelWorkArrangement = "Work arrangement"
)

// The Edit form's groups, named as the card's sections they edit. An Application's contacts
// are People (Person here), never Contact, which is the Owner's own (GLOSSARY.md).
const (
	fieldGroupRole     = "Role"
	fieldGroupNextStep = "Next step"
	fieldGroupContact  = "Person"
	fieldGroupClosed   = "Closed"
)

// FieldKind is what a field takes.
type FieldKind int

const (
	KindText     FieldKind = iota
	KindURL                // an http or https address
	KindDate               // a date in any of the DateHint forms
	KindDateTime           // the same, with an optional time
	KindChoice             // one of Choices
	KindReach              // an email address or a web link
)

// FieldChoice is one value of a choice field and how it reads on screen.
type FieldChoice struct{ Value, Label string }

// Field is one field of the Add or Edit form.
type Field struct {
	Key   FieldKey
	Label string
	Kind  FieldKind
	// Group is the heading the field sits under; "" on the Add form.
	Group    string
	Required bool
	// Value is what the form opens with.
	Value       string
	Choices     []FieldChoice // nil unless Kind is KindChoice
	Placeholder string
	Note        string
	// Validate is the field's format rule; nil for free text and choices.
	Validate func(string) error
	// Echo is the typed value as understood, "" while it does not parse; nil for none.
	Echo func(string) string
}

// Check is every rule on one field's value: filled where required, one of the choices,
// then the format.
func (f Field) Check(value string) error {
	if f.Required {
		if err := CheckRequired(f.Label, value); err != nil {
			return err
		}
	}
	if f.Choices != nil && !slices.ContainsFunc(f.Choices, func(c FieldChoice) bool { return c.Value == value }) {
		return errors.New(f.Label + " is not one of the choices")
	}
	if f.Validate != nil {
		return f.Validate(value)
	}
	return nil
}

// CheckRequired refuses a blank value of the required field called label.
func CheckRequired(label, value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New(label + " is required")
	}
	return nil
}

// FitUnassessed is a Fit not yet assessed, as it reads on screen.
const FitUnassessed = "not assessed"

// WorkArrangementUnknown is a work arrangement not recorded, as it reads on screen.
const WorkArrangementUnknown = "not recorded"

// WorkArrangementLabel is a work arrangement as the Desktop app words it, or "" for none.
func WorkArrangementLabel(v string) string {
	switch v {
	case store.WorkOnSite:
		return "On-site"
	case store.WorkHybrid:
		return "Hybrid"
	case store.WorkRemote:
		return "Remote"
	}
	return ""
}

// locationField and workArrangementField are the two fields the Desktop app's Add and Edit
// share. Both are optional: an empty one writes no key.
func locationField(value string) Field {
	return Field{Key: KeyLocation, Label: LabelLocation, Value: value, Placeholder: "e.g. Melbourne, VIC"}
}

func workArrangementField(value string) Field {
	f := Field{Key: KeyWorkArrangement, Label: LabelWorkArrangement, Kind: KindChoice, Value: value,
		Choices: []FieldChoice{{Value: "", Label: WorkArrangementUnknown}}}
	for _, v := range store.WorkArrangements {
		f.Choices = append(f.Choices, FieldChoice{Value: v, Label: WorkArrangementLabel(v)})
	}
	return f
}

// resumeOnlyField is the TUI's legacy Resume only choice.
func resumeOnlyField(on bool) Field {
	return Field{Key: KeyResumeOnly, Label: LabelResumeOnly, Kind: KindChoice, Value: strconv.FormatBool(on),
		Choices: []FieldChoice{{Value: "false", Label: "No"}, {Value: "true", Label: "Yes"}}}
}

func coverLetterField(value string) Field {
	return Field{Key: KeyCoverLetterRequirement, Label: "Cover letter requirement", Kind: KindChoice, Value: value,
		Choices: []FieldChoice{
			{Value: store.LetterOmitted, Label: "Omitted (Resume only)"},
			{Value: store.LetterRequired, Label: "Required by employer"},
			{Value: store.LetterRequested, Label: "Requested by Owner"},
			{Value: store.LetterUnclear, Label: "Unclear"},
		}}
}

// DesktopAddFields adds location, work arrangement and the Cover letter requirement.
func DesktopAddFields(tracks []string, now func() time.Time) []Field {
	return append(AddFields(tracks, now), locationField(""), workArrangementField(""), coverLetterField(store.LetterOmitted))
}

// AddFields are the Add form's fields. With no Tracks yet, as in a fresh Workspace, the
// Track is typed in rather than chosen.
func AddFields(tracks []string, now func() time.Time) []Field {
	v := FormAnswers{}
	if len(tracks) > 0 {
		v.Track = tracks[0]
	}
	return roleFields(v, tracks, now)
}

// EditFields are the Edit form's fields, filled from a: the role itself, then the next
// step, the first contact and, on a Rejected or Withdrawn Application, why it closed.
func EditFields(a store.Application, tracks []string, now func() time.Time) []Field {
	if !slices.Contains(tracks, a.Track) {
		// A Track missing from workspace.json stays selectable, so saving never rewrites it.
		tracks = append(slices.Clone(tracks), a.Track)
	}
	fields := append(roleFields(FormAnswers{Title: a.Title, Company: a.Company, Track: a.Track, URL: a.URL, Closes: a.Closes, Fit: a.Fit}, tracks, now),
		resumeOnlyField(a.ResumeOnly))
	for i := range fields {
		fields[i].Group = fieldGroupRole
	}
	var step store.NextStep
	if a.NextStep != nil {
		step = *a.NextStep
	}
	var c store.Contact
	if len(a.Contacts) > 0 {
		c = a.Contacts[0]
	}
	fields = append(fields,
		Field{Key: KeyNextAt, Group: fieldGroupNextStep, Label: LabelNextStep, Kind: KindDateTime, Value: fieldNextStepText(step.At, now()),
			Placeholder: DateHint, Validate: fieldDateRule("Next step isn't a real date or time", nextStepHelp, now, readFieldDateTime), Echo: fieldDateTimeEcho(now)},
		Field{Key: KeyNextWhat, Group: fieldGroupNextStep, Label: LabelNextWhat, Value: step.What, Placeholder: "e.g. Phone screen"},
		Field{Key: KeyContactName, Group: fieldGroupContact, Label: LabelContact, Value: c.Name, Placeholder: "their name"},
		Field{Key: KeyContactRole, Group: fieldGroupContact, Label: LabelContactRole, Value: c.Role, Placeholder: "e.g. Recruiter"},
		Field{Key: KeyContactReach, Group: fieldGroupContact, Label: LabelContactReach, Kind: KindReach, Value: c.Reach(),
			Placeholder: "email or https:// link", Validate: fieldReachRule})
	if CarriesCloseReason(a.Status) {
		// Last, so the fields above sit where they do on every Edit form.
		fields = append(fields, Field{Key: KeyCloseReason, Group: fieldGroupClosed, Label: LabelCloseReason, Kind: KindChoice,
			Value: a.CloseReason, Choices: fieldCloseReasonChoices(a.CloseReason)})
	}
	return fields
}

// roleFields are the fields Add and Edit share, in one order: URL first (v0.2 URL fetch),
// so they sit in the same place in both.
func roleFields(v FormAnswers, tracks []string, now func() time.Time) []Field {
	// Every empty text field shows a placeholder in words no one would take for a value, as
	// the Contact form's do, so an empty field looks the same in Add and Edit.
	link := Field{Key: KeyURL, Label: LabelURL, Kind: KindURL, Value: v.URL, Placeholder: "https://…", Note: "optional",
		Validate: fieldURLRule(v.URL)}
	title := Field{Key: KeyTitle, Label: LabelTitle, Required: true, Value: v.Title, Placeholder: "the job title"}
	company := Field{Key: KeyCompany, Label: LabelCompany, Required: true, Value: v.Company, Placeholder: "who is hiring"}
	track := Field{Key: KeyTrack, Label: LabelTrack, Kind: KindChoice, Value: v.Track, Choices: make([]FieldChoice, len(tracks))}
	for i, t := range tracks {
		track.Choices[i] = FieldChoice{Value: t, Label: t}
	}
	if len(tracks) == 0 {
		// No Track to choose yet: the first one is typed here and saved with the Lead.
		track = Field{Key: KeyTrack, Label: LabelTrack, Required: true, Value: v.Track, Placeholder: "e.g. Nursing, Marketing", Note: "your first Track",
			Validate: fieldFirstTrackRule}
	}
	closes := Field{Key: KeyCloses, Label: LabelCloses, Kind: KindDate, Value: v.Closes, Placeholder: DateHint,
		Validate: fieldDateRule("Closes isn't a real date", DateHint, now, readFieldDate), Echo: fieldDateEcho(now)}
	fit := Field{Key: KeyFit, Label: LabelFit, Kind: KindChoice, Value: v.Fit, Choices: []FieldChoice{{Value: "", Label: FitUnassessed}}}
	for _, f := range []string{store.FitStrong, store.FitGood, store.FitMarginal, store.FitPoor} {
		fit.Choices = append(fit.Choices, FieldChoice{Value: f, Label: f})
	}
	return []Field{link, title, company, track, closes, fit}
}

// fieldURLRule accepts an empty URL or a web address, so a title typed into the URL field is
// caught when the field is left rather than saved as a link w and c would open. orig, the
// value the form opened with, is always accepted: Edit never refuses a saved URL it did
// not change.
func fieldURLRule(orig string) func(string) error {
	return func(s string) error {
		s = strings.TrimSpace(s)
		if s == "" || s == strings.TrimSpace(orig) {
			return nil
		}
		if store.WebURL(s) == nil {
			return errors.New("URL must start with https://")
		}
		return nil
	}
}

// fieldFirstTrackRule applies the Track name rules to a typed first Track; blank is left
// to the required check.
func fieldFirstTrackRule(s string) error {
	if name := strings.TrimSpace(s); name != "" {
		return store.ValidTrackList([]string{name})
	}
	return nil
}

// fieldReachRule accepts an email address or a web link; blank is left to EditProblem. A
// value with an @ is meant as an email, so it is checked as one, in the same words as
// the Contact form's Email.
func fieldReachRule(s string) error {
	s = strings.TrimSpace(s)
	switch {
	case s == "" || isReachLink(s):
		return nil
	case strings.Contains(s, "@"):
		return ValidEmail(s)
	}
	return errors.New("Use an email address or a link starting https://")
}

// isReachLink reports that a Person's address is a link rather than an email: what the
// field accepts as one and what saving it files as one.
func isReachLink(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

// errFieldEmail is the one wording every email field refuses an address with.
var errFieldEmail = errors.New("Enter an email like you@example.com")

// ValidEmail accepts a bare address with a local part, an @ and a domain with a dot,
// so a typo such as "ada@" never reaches every Resume and Cover letter. Blank is left
// to the field being required.
func ValidEmail(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	addr, err := mail.ParseAddress(v)
	if err != nil || addr.Address != v || addr.Name != "" {
		return errFieldEmail
	}
	_, domain, _ := strings.Cut(v, "@")
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return errFieldEmail
	}
	return nil
}

// CarriesCloseReason reports whether a Status carries a close_reason: Rejected or
// Withdrawn.
func CarriesCloseReason(status string) bool {
	return status == store.StatusRejected || status == store.StatusWithdrawn
}

// fieldCloseReasonNone is the close reason choice that records none.
const fieldCloseReasonNone = "none"

// fieldCloseReasonLabels are the words the screen shows for the suggested close_reason
// values; meta.yml keeps the values themselves (SCHEMA).
var fieldCloseReasonLabels = map[string]string{
	"no-response":     "No response",
	"after-screen":    "After screen",
	"after-interview": "After interview",
	"salary":          "Salary",
	"role-closed":     "Role closed",
	"other":           "Other",
}

// CloseReasonLabel is how a close_reason reads on screen: a suggested value's words, or
// the Owner's own words with hyphens and underscores read as spaces and a capital first.
func CloseReasonLabel(reason string) string {
	reason = strings.TrimSpace(reason)
	if l, ok := fieldCloseReasonLabels[reason]; ok {
		return l
	}
	reason = strings.NewReplacer("-", " ", "_", " ").Replace(reason)
	r, size := utf8.DecodeRuneInString(reason)
	if size == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + reason[size:]
}

// fieldCloseReasonChoices are none, then the suggested values, with the saved one kept when
// it is the Owner's own words, so saving never rewrites it.
func fieldCloseReasonChoices(saved string) []FieldChoice {
	out := []FieldChoice{{Value: "", Label: fieldCloseReasonNone}}
	for _, r := range store.CloseReasons {
		out = append(out, FieldChoice{Value: r, Label: CloseReasonLabel(r)})
	}
	if _, ok := fieldCloseReasonLabels[saved]; !ok && saved != "" {
		out = append(out, FieldChoice{Value: saved, Label: CloseReasonLabel(saved)})
	}
	return out
}

// FormAnswers are an Add or Edit form's answers, with dates as meta.yml holds them.
type FormAnswers struct {
	Title, Company, Track, URL, Closes, Fit, ResumeOnly string
	// Location and WorkArrangement are the Desktop app's two extra fields; "" on a form
	// without them.
	Location, WorkArrangement, CoverLetterRequirement string
	// The Edit form's next step and first contact.
	NextAt, NextWhat, ContactName, ContactRole, ContactReach string
	CloseReason                                              string
}

// ReadAnswers reads a form's answers; value returns what was entered in a field, "" for one
// the form does not have. Dates are read against now.
func ReadAnswers(value func(FieldKey) string, now time.Time) FormAnswers {
	trimmed := func(k FieldKey) string { return strings.TrimSpace(value(k)) }
	return FormAnswers{Title: value(KeyTitle), Company: value(KeyCompany), Track: value(KeyTrack), URL: value(KeyURL),
		Closes: normaliseFieldDate(value(KeyCloses), now), Fit: value(KeyFit), ResumeOnly: value(KeyResumeOnly),
		NextAt: normaliseFieldDateTime(value(KeyNextAt), now), NextWhat: trimmed(KeyNextWhat), ContactName: trimmed(KeyContactName),
		ContactRole: trimmed(KeyContactRole), ContactReach: trimmed(KeyContactReach),
		CloseReason: value(KeyCloseReason),
		Location:    trimmed(KeyLocation), WorkArrangement: value(KeyWorkArrangement), CoverLetterRequirement: value(KeyCoverLetterRequirement)}
}

// CreateFields are the store's create fields for the Add form's answers.
func (v FormAnswers) CreateFields() store.CreateFields {
	return store.CreateFields{Title: strings.TrimSpace(v.Title), Company: strings.TrimSpace(v.Company), Track: strings.TrimSpace(v.Track),
		URL: strings.TrimSpace(v.URL), Closes: v.Closes, Fit: v.Fit,
		Location: strings.TrimSpace(v.Location), WorkArrangement: v.WorkArrangement, CoverLetterRequirement: v.CoverLetterRequirement}
}

// EditProblem is a rule of the Edit form that spans fields, as the field and why: a next
// step needs its date, and a contact its name or a way to reach it. problem is "" when the
// answers are fine.
func (v FormAnswers) EditProblem() (field FieldKey, problem string) {
	switch {
	case v.NextWhat != "" && v.NextAt == "":
		return KeyNextAt, "Add a date, or clear What"
	case v.ContactRole != "" && v.ContactName == "" && v.ContactReach == "":
		return KeyContactName, "Add a name or an email, or clear Their role"
	}
	return "", ""
}

// EditPatch is what an Edit changes on an Application: only what differs from what is
// saved. A nil field is left as it is.
type EditPatch struct {
	// Scalars are meta.yml keys and their new values, for store.Patch.
	Scalars  map[string]string
	NextStep *NextStepChange
	// Contacts is the whole new list.
	Contacts *[]store.Contact
	// CloseReason is the new close_reason; "" removes it.
	CloseReason *string
}

// NextStepChange sets next_step to To, or removes it when To is nil.
type NextStepChange struct{ To *store.NextStep }

// Changes is the patch that saving the answers over a makes.
func (v FormAnswers) Changes(a store.Application) EditPatch {
	var p EditPatch
	for _, s := range []struct {
		key      FieldKey
		was, now string
	}{
		{KeyTitle, a.Title, strings.TrimSpace(v.Title)},
		{KeyCompany, a.Company, strings.TrimSpace(v.Company)},
		{KeyTrack, a.Track, v.Track},
		{KeyURL, a.URL, strings.TrimSpace(v.URL)},
		{KeyCloses, a.Closes, v.Closes},
		{KeyFit, a.Fit, v.Fit},
		{KeyResumeOnly, strconv.FormatBool(a.ResumeOnly), v.ResumeOnly},
	} {
		if s.now != s.was {
			if p.Scalars == nil {
				p.Scalars = map[string]string{}
			}
			p.Scalars[string(s.key)] = s.now
		}
	}
	var was store.NextStep
	if a.NextStep != nil {
		was = *a.NextStep
	}
	if step := (store.NextStep{At: v.NextAt, What: v.NextWhat}); step != was {
		p.NextStep = &NextStepChange{}
		if step.At != "" {
			p.NextStep.To = &step
		}
	}
	p.Contacts = v.contactChanges(a.Contacts)
	if CarriesCloseReason(a.Status) && v.CloseReason != a.CloseReason {
		p.CloseReason = &v.CloseReason
	}
	return p
}

// contactChanges is the new contacts list, or nil when the first contact's fields say what
// is saved. The first is the saved one with the typed name and role, its address replaced
// only when it was changed (so a contact with both an email and a link keeps both).
func (v FormAnswers) contactChanges(saved []store.Contact) *[]store.Contact {
	var was store.Contact
	if len(saved) > 0 {
		was = saved[0]
	}
	c := editedContact(was, v.ContactName, v.ContactRole, v.ContactReach)
	if c == was {
		return nil
	}
	var list []store.Contact
	if c != (store.Contact{}) {
		list = append(list, c)
	}
	if len(saved) > 1 {
		list = append(list, saved[1:]...)
	}
	return &list
}

// editedContact is was with the name, role and address a form holds. The address is
// replaced only when it was changed, so a contact with both an email and a link keeps both.
func editedContact(was store.Contact, name, role, reach string) store.Contact {
	c := was
	c.Name, c.Role = name, role
	if reach != c.Reach() {
		c.Email, c.URL = "", ""
		if isReachLink(reach) {
			c.URL = reach
		} else {
			c.Email = reach
		}
	}
	return c
}

// Empty reports that the patch changes nothing.
func (p EditPatch) Empty() bool {
	return len(p.Scalars) == 0 && p.NextStep == nil && p.Contacts == nil && p.CloseReason == nil
}

// Apply writes the patch to the Application in folder, stopping at the first write that
// fails.
func (p EditPatch) Apply(s *store.Store, folder string) error {
	if len(p.Scalars) > 0 {
		if err := s.Patch(folder, p.Scalars); err != nil {
			return err
		}
	}
	if p.NextStep != nil {
		if err := s.SetNextStep(folder, p.NextStep.To); err != nil {
			return err
		}
	}
	if p.Contacts != nil {
		if err := s.SetContacts(folder, *p.Contacts); err != nil {
			return err
		}
	}
	if p.CloseReason != nil {
		// none removes the key, as skipping the question after the move does.
		return s.SetCloseReason(folder, *p.CloseReason)
	}
	return nil
}

// A date field takes the date as the Owner would say it: YYYY-MM-DD, today, tomorrow, a
// weekday (fri, friday: the next one, never today), +7d or +2w, "30 Nov" or "30/11" (day
// first, as in Australia). A date with no year is its next occurrence, today counting. The
// form echoes the parsed date back as the Owner types, and it is saved in the YYYY-MM-DD
// form. The next step's date takes the same forms plus an optional time: "tomorrow 14:30",
// "fri 9:00", "+3d 9:00", "30 Nov 10:30", "2026-10-04T10:30". It is saved as YYYY-MM-DD or
// YYYY-MM-DDTHH:MM, and the Edit form reopens a saved one as it would be typed.

// DateHint is the one list of date forms every date field shows, as its placeholder and in
// its error, so Closes and the next step never word them differently.
const DateHint = "tomorrow · fri · +7d · 30 Nov · 2026-12-01"

const nextStepHelp = DateHint + " · with a time: fri 9:00"

const (
	fieldDateTimeLayout = "2006-01-02T15:04"
	fieldDateEchoLayout = "Mon 2 Jan 2006"
	fieldDaysPerWeek    = 7
)

var (
	fieldDatePattern  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	fieldDateOffset   = regexp.MustCompile(`^\+(\d{1,3})\s*([dw])$`)
	fieldDayMonth     = regexp.MustCompile(`^(\d{1,2})[ /-]([a-z]{3,9}|\d{1,2})(?:[ /-](\d{4}))?$`)
	fieldMonthNames   = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
	fieldTrailingTime = regexp.MustCompile(`(?i)^(.*?)(?:\s+|t)(\d{1,2}):(\d{2})$`)
)

// ParseDate reads a typed date against today (now's date), returning it as YYYY-MM-DD. ok
// is false for an empty or unreadable value.
func ParseDate(s string, now time.Time) (iso string, ok bool) {
	iso, ok, _ = readFieldDate(s, now)
	return iso, ok
}

// ParseNextStepAt reads a typed date with an optional time against today, returning it as
// YYYY-MM-DD or YYYY-MM-DDTHH:MM. ok is false for an empty or unreadable value.
func ParseNextStepAt(s string, now time.Time) (at string, ok bool) {
	at, ok, _ = readFieldDateTime(s, now)
	return at, ok
}

// readFieldDate is ParseDate, with exists false for a value whose shape was right but whose
// date does not exist (30 Feb), so the error can say so.
func readFieldDate(s string, now time.Time) (iso string, ok, exists bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	today := store.Today(now)
	switch s {
	case "":
		return "", false, true
	case "today":
		return today.Format(time.DateOnly), true, true
	case "tomorrow":
		return today.AddDate(0, 0, 1).Format(time.DateOnly), true, true
	}
	if fieldDatePattern.MatchString(s) {
		if _, err := time.Parse(time.DateOnly, s); err != nil {
			return "", false, false
		}
		return s, true, true
	}
	if d, ok := fieldWeekdayAhead(s, today); ok {
		return d.Format(time.DateOnly), true, true
	}
	if m := fieldDateOffset.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		if m[2] == "w" {
			n *= fieldDaysPerWeek
		}
		return today.AddDate(0, 0, n).Format(time.DateOnly), true, true
	}
	m := fieldDayMonth.FindStringSubmatch(s)
	if m == nil {
		return "", false, true
	}
	d, _ := strconv.Atoi(m[1])
	mon := 0
	if n, err := strconv.Atoi(m[2]); err == nil {
		mon = n
	} else {
		for i, name := range fieldMonthNames {
			if strings.HasPrefix(m[2], name) {
				mon = i + 1
			}
		}
	}
	if mon < 1 || mon > 12 || d < 1 {
		return "", false, true
	}
	if m[3] != "" {
		year, _ := strconv.Atoi(m[3])
		if t, valid := fieldCalendarDay(year, mon, d); valid {
			return t.Format(time.DateOnly), true, true
		}
		return "", false, false
	}
	// No year: the next occurrence, today counting; a 29 Feb waits for a leap year.
	for year := today.Year(); year <= today.Year()+8; year++ {
		if t, valid := fieldCalendarDay(year, mon, d); valid && !t.Before(today) {
			return t.Format(time.DateOnly), true, true
		}
	}
	return "", false, false
}

// readFieldDateTime splits a trailing time off s and reads the rest as a date. exists is
// false for a date or time that has the right shape but is not real.
func readFieldDateTime(s string, now time.Time) (at string, ok, exists bool) {
	s = strings.TrimSpace(s)
	clock := ""
	if m := fieldTrailingTime.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[2])
		mi, _ := strconv.Atoi(m[3])
		if h > 23 || mi > 59 { //nolint:mnd // hours and minutes
			return "", false, false
		}
		s, clock = m[1], fmt.Sprintf("T%02d:%02d", h, mi)
	}
	iso, ok, exists := readFieldDate(s, now)
	if !ok {
		return "", false, exists
	}
	return iso + clock, true, true
}

// fieldWeekdayAhead reads a weekday name, "fri", "friday" or "next fri", as the next such
// day after today: on a Friday, "fri" is a week away (today is "today"). Any prefix of the
// name of three letters or more counts, so "tues" and "thurs" do too.
func fieldWeekdayAhead(s string, today time.Time) (time.Time, bool) {
	s = strings.TrimPrefix(s, "next ")
	if len(s) < 3 { //nolint:mnd // the shortest weekday abbreviation
		return time.Time{}, false
	}
	for wd := time.Sunday; wd <= time.Saturday; wd++ {
		if strings.HasPrefix(strings.ToLower(wd.String()), s) {
			ahead := (int(wd) - int(today.Weekday()) + fieldDaysPerWeek) % fieldDaysPerWeek
			if ahead == 0 {
				ahead = fieldDaysPerWeek
			}
			return today.AddDate(0, 0, ahead), true
		}
	}
	return time.Time{}, false
}

// fieldCalendarDay is the date year-month-day, and whether it exists (30 Feb does not).
func fieldCalendarDay(year, month, d int) (time.Time, bool) {
	t := time.Date(year, time.Month(month), d, 0, 0, 0, 0, time.UTC)
	return t, t.Day() == d && int(t.Month()) == month
}

// fieldDateRule is a date field's rule: blank passes; unreadable fails with notReal when
// the shape was right and help when it was not.
func fieldDateRule(notReal, help string, now func() time.Time, read func(string, time.Time) (string, bool, bool)) func(string) error {
	return func(s string) error {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		if _, ok, exists := read(s, now()); !ok {
			if !exists {
				return errors.New(notReal)
			}
			return errors.New(help)
		}
		return nil
	}
}

// fieldDateEcho is the parsed date: "→ Mon 30 Nov 2026". It is empty while the text is not
// a date yet.
func fieldDateEcho(now func() time.Time) func(string) string {
	return func(s string) string {
		iso, ok := ParseDate(s, now())
		if !ok {
			return ""
		}
		t, _ := time.Parse(time.DateOnly, iso)
		return "→ " + t.Format(fieldDateEchoLayout)
	}
}

// fieldDateTimeEcho is the parsed date and time: "→ Sat 4 Oct 2026 10:30".
func fieldDateTimeEcho(now func() time.Time) func(string) string {
	return func(s string) string {
		at, ok := ParseNextStepAt(s, now())
		if !ok {
			return ""
		}
		layout := fieldDateEchoLayout
		if len(at) > len(time.DateOnly) {
			layout += " 15:04"
		}
		t, err := time.Parse(fieldDateTimeLayout, at)
		if err != nil {
			t, _ = time.Parse(time.DateOnly, at)
		}
		return "→ " + t.Format(layout)
	}
}

// normaliseFieldDate is what a typed date is saved as: its YYYY-MM-DD form, or the text
// unchanged when it is not one (the field's rule has refused it by then).
func normaliseFieldDate(s string, now time.Time) string {
	if iso, ok := ParseDate(s, now); ok {
		return iso
	}
	return strings.TrimSpace(s)
}

// normaliseFieldDateTime is normaliseFieldDate for the next step's date and time.
func normaliseFieldDateTime(s string, now time.Time) string {
	if at, ok := ParseNextStepAt(s, now); ok {
		return at
	}
	return strings.TrimSpace(s)
}

// fieldNextStepText is a saved next step's date as the Owner would type it, "21 Nov 09:00",
// for the Edit form to reopen with. It reads back to the same date, so an untouched field
// saves nothing new: a date that would read as another year says its year ("1 Oct 2026"),
// and one that is not a date at all is left as saved.
func fieldNextStepText(at string, now time.Time) string {
	clock := ""
	t, err := time.Parse(fieldDateTimeLayout, at)
	if err == nil {
		clock = t.Format(" 15:04")
	} else if t, err = time.Parse(time.DateOnly, at); err != nil {
		return at
	}
	for _, layout := range []string{"2 Jan", "2 Jan 2006"} {
		if text := t.Format(layout) + clock; normaliseFieldDateTime(text, now) == at {
			return text
		}
	}
	return at
}

// The ad's pay and terms, the Owner's expected salary and the visa limits are read and
// validated by store; what follows is how they are worded and what they add up to.

// TermText is the ad's terms: "contract · 6 months · extension possible".
func TermText(f store.AdFacts) string {
	var parts []string
	if f.EmploymentType != "" {
		parts = append(parts, f.EmploymentType)
	}
	if f.TermMonths != nil {
		unit := "months"
		if *f.TermMonths == 1 {
			unit = "month"
		}
		parts = append(parts, fmt.Sprintf("%d %s", *f.TermMonths, unit))
	}
	if f.Extension != "" {
		parts = append(parts, "extension "+f.Extension)
	}
	return strings.Join(parts, " · ")
}

// StatedPay formats the amount, period and currency as advertised.
func StatedPay(f store.AdFacts) string {
	if f.PayMin == nil {
		return ""
	}
	stated := "$" + fieldMoney(*f.PayMin)
	if f.PayMax != nil && *f.PayMax != *f.PayMin {
		stated += "–" + fieldMoney(*f.PayMax)
	}
	if f.PayUnit != "" {
		stated += "/" + f.PayUnit
	}
	if f.Currency != "" {
		stated += " " + f.Currency
	}
	return stated
}

// PayText is the ad's pay as stated, then the yearly AUD estimate:
// "$900–1,100/day AUD · ~A$207k–253k/yr", and a warning when the unit looks wrong. fx is
// workspace.json pay_fx.
func PayText(f store.AdFacts, fx map[string]float64) (text, warn string) {
	if f.PayMin == nil {
		return "", ""
	}
	stated := StatedPay(f)
	est := store.EstimatePay(f, fx)
	if est.OK {
		lo, hi := store.RoundThousands(est.MinAUD), store.RoundThousands(est.MaxAUD)
		yr := fmt.Sprintf("~A$%dk", lo)
		if hi != lo {
			yr += fmt.Sprintf("–%dk", hi)
		}
		stated += " · " + yr + "/yr"
	}
	return stated, est.Mislabel
}

// fieldDigitGroup is the digits between thousands separators; fieldCentEpsilon is the
// least fraction fieldMoney shows as cents.
const (
	fieldDigitGroup  = 3
	fieldCentEpsilon = 0.0001
)

// fieldMoney is an amount with thousands separators, keeping cents only when it has them.
func fieldMoney(v float64) string {
	whole := int64(v)
	s := strconv.FormatInt(whole, 10)
	for i := len(s) - fieldDigitGroup; i > 0; i -= fieldDigitGroup {
		s = s[:i] + "," + s[i:]
	}
	if frac := v - float64(whole); frac > fieldCentEpsilon {
		s += strings.TrimPrefix(strconv.FormatFloat(frac, 'f', 2, 64), "0")
	}
	return s
}

// fieldSalaryBasisWords are how a salary_basis reads on screen.
var fieldSalaryBasisWords = map[string]string{
	store.SalaryBase:      "base",
	store.SalaryInclSuper: "incl. super",
}

// SalaryParts are the expected salary as the Owner gave it: the figure and its basis
// ("$160,000 incl. super"), then the words typed or picked when they say more than the
// figure does (`said "$150k – $160k"`). Empty when nothing was recorded.
func SalaryParts(s store.SalaryExpectation) []string {
	var figure []string
	if s.SalaryExpected != nil {
		figure = append(figure, "$"+fieldMoney(*s.SalaryExpected))
	}
	if words := fieldSalaryBasisWords[s.SalaryBasis]; words != "" {
		figure = append(figure, words)
	}
	var parts []string
	if len(figure) > 0 {
		parts = append(parts, strings.Join(figure, " "))
	}
	if said := strings.TrimSpace(s.SalaryStatedAs); said != "" && !fieldRestatesSalary(said, s.SalaryExpected) {
		parts = append(parts, `said "`+said+`"`)
	}
	return parts
}

// fieldRestatesSalary reports that said is only the figure again: "160000", "$160,000".
func fieldRestatesSalary(said string, figure *float64) bool {
	if figure == nil {
		return false
	}
	n, err := strconv.ParseFloat(strings.NewReplacer("$", "", ",", "", " ", "").Replace(said), 64)
	return err == nil && n == *figure
}

// AdBadgeBlurbText is how an ad held only as a snippet reads.
const AdBadgeBlurbText = "ad summary only"

const (
	fieldBadgeNoSponsor   = "no sponsorship"
	fieldBadgeSponsors    = "sponsors visa"
	fieldBadgeContractFit = "contract fits visa cap"
)

// AdBadgeTone is how a badge reads: a blocker against the visa, a fit with it, or a
// neutral note about the ad.
type AdBadgeTone int

const (
	AdBadgeBlock AdBadgeTone = iota
	AdBadgeOK
	AdBadgeNote
)

// AdBadge is a short word on what the ad says that matters.
type AdBadge struct {
	Text string
	Tone AdBadgeTone
}

// AdBadges are a Lead's or Draft's badges against the Owner's visa, blockers first, then
// what fits it, then notes about the ad: a narrow row cuts from the right, so it drops the
// least important.
func AdBadges(a store.Application, visa store.Visa) []AdBadge {
	if !a.Unsent() {
		return nil
	}
	var out []AdBadge
	if limit := visa.MaxContractMonths; limit > 0 && a.TermMonths != nil {
		if *a.TermMonths <= limit {
			out = append(out, AdBadge{fieldBadgeContractFit, AdBadgeOK})
		} else {
			// "12-mo contract > 6-mo visa cap"
			out = append(out, AdBadge{fmt.Sprintf("%d-mo contract > %d-mo visa cap", *a.TermMonths, limit), AdBadgeBlock})
		}
	}
	if visa.NeedsSponsorship {
		switch a.Sponsorship {
		case store.SponsorshipNotOffered:
			out = append(out, AdBadge{fieldBadgeNoSponsor, AdBadgeBlock})
		case store.SponsorshipOffered:
			out = append(out, AdBadge{fieldBadgeSponsors, AdBadgeOK})
		}
	}
	if a.JDCompleteness == store.JDBlurb {
		out = append(out, AdBadge{AdBadgeBlurbText, AdBadgeNote})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Tone < out[j].Tone })
	return out
}
