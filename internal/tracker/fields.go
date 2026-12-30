package tracker

import (
	"cmp"
	"errors"
	"net/mail"
	"slices"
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

// Field keys name a stored value or part of a next step or Person.
const (
	KeyURL                    FieldKey = "url"
	KeyTitle                  FieldKey = "title"
	KeyCompany                FieldKey = "company"
	KeyTrack                  FieldKey = "track"
	KeyCloses                 FieldKey = "closes"
	KeyFit                    FieldKey = "fit"
	KeyCoverLetterRequirement FieldKey = store.KeyCoverLetterRequirement
	KeyNextAt                 FieldKey = "next_step_at"
	KeyNextWhat               FieldKey = "next_step_what"
	KeyContactName            FieldKey = "contact_name"
	KeyContactRole            FieldKey = "contact_role"
	KeyContactReach           FieldKey = "contact_reach"
	KeyCloseReason            FieldKey = "close_reason"
	KeyLocation               FieldKey = "location"
	KeyWorkArrangement        FieldKey = "work_arrangement"
)

const (
	LabelURL             = "URL"
	LabelTitle           = "Title"
	LabelCompany         = "Company"
	LabelTrack           = "Track"
	LabelCloses          = "Closes"
	LabelFit             = "Fit"
	LabelNextStep        = "When"
	LabelNextWhat        = "What"
	LabelCloseReason     = "Reason"
	LabelLocation        = "Location"
	LabelWorkArrangement = "Work arrangement"
)

const (
	fieldGroupRole     = "Role"
	fieldGroupNextStep = "Next step"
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

func coverLetterField(value string) Field {
	return Field{Key: KeyCoverLetterRequirement, Label: "Cover letter requirement", Kind: KindChoice, Value: value,
		Choices: []FieldChoice{
			{Value: store.LetterOmitted, Label: "Omitted (Resume only)"},
			{Value: store.LetterRequired, Label: "Required by employer"},
			{Value: store.LetterRequested, Label: "Requested by Owner"},
			{Value: store.LetterUnclear, Label: "Unclear"},
		}}
}

// AddFields are the Add form's fields. With no Tracks yet, as in a fresh Workspace, the
// Track is typed in rather than chosen.
func AddFields(tracks []string, now func() time.Time) []Field {
	v := FormAnswers{}
	if len(tracks) > 0 {
		v.Track = tracks[0]
	}
	return append(roleFields(v, tracks, now), locationField(""), workArrangementField(""), coverLetterField(store.LetterOmitted))
}

func editRoleFields(a store.Application, tracks []string, now func() time.Time) []Field {
	if !slices.Contains(tracks, a.Track) {
		// A Track missing from workspace.json stays selectable, so saving never rewrites it.
		tracks = append(slices.Clone(tracks), a.Track)
	}
	fields := append(roleFields(FormAnswers{Title: a.Title, Company: a.Company, Track: a.Track, URL: a.URL, Closes: a.Closes, Fit: a.Fit}, tracks, now),
		coverLetterField(a.LetterRequirement()), locationField(a.Location), workArrangementField(a.WorkArrangement))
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
	if store.ClosedStatus(a.Status) {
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

// fieldURLRule accepts a blank or web URL. An unchanged saved URL never blocks an edit.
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
		return cmp.Or(store.ValidTrackName(name, nil), store.ValidTrackList([]string{name}))
	}
	return nil
}

// fieldReachRule checks a Person’s email or link. An empty address is allowed
// because the row can also identify a Person by name.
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
	Title, Company, Track, URL, Closes, Fit           string
	Location, WorkArrangement, CoverLetterRequirement string
	NextAt, NextWhat, CloseReason                     string
}

// ReadAnswers reads a form's answers; value returns what was entered in a field, "" for one
// the form does not have. Dates are read against now.
func ReadAnswers(value func(FieldKey) string, now time.Time) FormAnswers {
	trimmed := func(k FieldKey) string { return strings.TrimSpace(value(k)) }
	return FormAnswers{Title: value(KeyTitle), Company: value(KeyCompany), Track: value(KeyTrack), URL: value(KeyURL),
		Closes: normaliseFieldDate(value(KeyCloses), now), Fit: value(KeyFit),
		NextAt: normaliseFieldDateTime(value(KeyNextAt), now), NextWhat: trimmed(KeyNextWhat),
		CloseReason: value(KeyCloseReason),
		Location:    trimmed(KeyLocation), WorkArrangement: value(KeyWorkArrangement), CoverLetterRequirement: value(KeyCoverLetterRequirement)}
}

// CreateFields are the store's create fields for the Add form's answers.
func (v FormAnswers) CreateFields() store.CreateFields {
	return store.CreateFields{Title: strings.TrimSpace(v.Title), Company: strings.TrimSpace(v.Company), Track: strings.TrimSpace(v.Track),
		URL: strings.TrimSpace(v.URL), Closes: v.Closes, Fit: v.Fit,
		Location: strings.TrimSpace(v.Location), WorkArrangement: v.WorkArrangement, CoverLetterRequirement: v.CoverLetterRequirement}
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
	if store.ClosedStatus(a.Status) && v.CloseReason != a.CloseReason {
		p.CloseReason = &v.CloseReason
	}
	return p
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
