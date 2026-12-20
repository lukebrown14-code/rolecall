package app

import (
	"errors"
	"net/mail"
	"slices"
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
	fields := editRoleFields(a, tracks, now, resumeOnlyField(a.ResumeOnly))
	fields = appendNextStep(fields, a, now)
	var c store.Contact
	if len(a.Contacts) > 0 {
		c = a.Contacts[0]
	}
	fields = append(fields,
		Field{Key: KeyContactName, Group: fieldGroupContact, Label: LabelContact, Value: c.Name, Placeholder: "their name"},
		Field{Key: KeyContactRole, Group: fieldGroupContact, Label: LabelContactRole, Value: c.Role, Placeholder: "e.g. Recruiter"},
		Field{Key: KeyContactReach, Group: fieldGroupContact, Label: LabelContactReach, Kind: KindReach, Value: c.Reach(),
			Placeholder: "email or https:// link", Validate: fieldReachRule})
	return appendCloseReason(fields, a)
}

func editRoleFields(a store.Application, tracks []string, now func() time.Time, extra ...Field) []Field {
	if !slices.Contains(tracks, a.Track) {
		// A Track missing from workspace.json stays selectable, so saving never rewrites it.
		tracks = append(slices.Clone(tracks), a.Track)
	}
	fields := append(roleFields(FormAnswers{Title: a.Title, Company: a.Company, Track: a.Track, URL: a.URL, Closes: a.Closes, Fit: a.Fit}, tracks, now), extra...)
	for i := range fields {
		fields[i].Group = fieldGroupRole
	}
	return fields
}

func appendNextStep(fields []Field, a store.Application, now func() time.Time) []Field {
	var step store.NextStep
	if a.NextStep != nil {
		step = *a.NextStep
	}
	return append(fields,
		Field{Key: KeyNextAt, Group: fieldGroupNextStep, Label: LabelNextStep, Kind: KindDateTime, Value: fieldNextStepText(step.At, now()),
			Placeholder: DateHint, Validate: fieldDateRule("Next step isn't a real date or time", nextStepHelp, now, readFieldDateTime), Echo: fieldDateTimeEcho(now)},
		Field{Key: KeyNextWhat, Group: fieldGroupNextStep, Label: LabelNextWhat, Value: step.What, Placeholder: "e.g. Phone screen"})
}

func appendCloseReason(fields []Field, a store.Application) []Field {
	if CarriesCloseReason(a.Status) {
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
	p := v.roleChanges(a)
	p.Contacts = v.contactChanges(a.Contacts)
	p.setScalar(KeyResumeOnly, strconv.FormatBool(a.ResumeOnly), v.ResumeOnly)
	return p
}

func (p *EditPatch) setScalar(key FieldKey, was, value string) {
	if value == was {
		return
	}
	if p.Scalars == nil {
		p.Scalars = map[string]string{}
	}
	p.Scalars[string(key)] = value
}

func (v FormAnswers) roleChanges(a store.Application) EditPatch {
	var p EditPatch
	p.setScalar(KeyTitle, a.Title, strings.TrimSpace(v.Title))
	p.setScalar(KeyCompany, a.Company, strings.TrimSpace(v.Company))
	p.setScalar(KeyTrack, a.Track, v.Track)
	p.setScalar(KeyURL, a.URL, strings.TrimSpace(v.URL))
	p.setScalar(KeyCloses, a.Closes, v.Closes)
	p.setScalar(KeyFit, a.Fit, v.Fit)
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
