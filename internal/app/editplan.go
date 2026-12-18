package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Desktop app's Edit: every field of EditFields, the ad's facts, pay and the Owner's
// salary answer, the whole People list and the ad's text. A save writes only what the Owner
// changed in the form, over the Application as it is now, so a change another writer made
// to anything else is kept.

// The Edit fields EditFields does not have. KeyAd is jd.md, the ad's text; every other is
// the meta.yml key it writes.
const (
	KeySource         FieldKey = "source"
	KeyRecruiter      FieldKey = "recruiter"
	KeyEmploymentType FieldKey = "employment_type"
	KeyTermMonths     FieldKey = "term_months"
	KeyExtension      FieldKey = "extension"
	KeySponsorship    FieldKey = "sponsorship"
	KeyPayMin         FieldKey = "pay_min"
	KeyPayMax         FieldKey = "pay_max"
	KeyPayUnit        FieldKey = "pay_unit"
	KeyCurrency       FieldKey = "currency"
	KeySalaryExpected FieldKey = "salary_expected"
	KeySalaryBasis    FieldKey = "salary_basis"
	KeySalaryStatedAs FieldKey = "salary_stated_as"
	KeyJDCompleteness FieldKey = "jd_completeness"
	KeyAd             FieldKey = "jd"
)

// The groups of the fields EditFields does not have.
const (
	fieldGroupListing = "Listing"
	fieldGroupPay     = "Pay"
	fieldGroupAsked   = "You asked"
)

// factKeys are the fields written as plain meta.yml scalars.
var factKeys = []FieldKey{KeyCoverLetterRequirement, KeyLocation, KeyWorkArrangement, KeySource, KeyRecruiter, KeyEmploymentType, KeyTermMonths, KeyExtension, KeySponsorship,
	KeyPayMin, KeyPayMax, KeyPayUnit, KeyCurrency, KeySalaryExpected, KeySalaryBasis, KeySalaryStatedAs, KeyJDCompleteness}

// DesktopEditFields are the Desktop app's Edit fields, filled from a: EditFields without
// the one Person, which the People list replaces, then the ad's facts, the pay and the
// salary answer.
func DesktopEditFields(a store.Application, tracks []string, now func() time.Time) []Field {
	fields := slices.DeleteFunc(EditFields(a, tracks, now), func(f Field) bool { return f.Group == fieldGroupContact })
	// Where and how it is worked sit with the role, after its last field, as the design has them.
	role := slices.IndexFunc(fields, func(f Field) bool { return f.Key == KeyResumeOnly }) + 1
	fields[role-1] = coverLetterField(a.LetterRequirement())
	fields[role-1].Group = fieldGroupRole
	where, how := locationField(a.Location), workArrangementField(a.WorkArrangement)
	where.Group, how.Group = fieldGroupRole, fieldGroupRole
	fields = slices.Insert(fields, role, where, how)
	text := func(k FieldKey, group, label, value, placeholder string) Field {
		f := Field{Key: k, Group: group, Label: label, Value: value, Placeholder: placeholder}
		f.Validate = factRule(k)
		return f
	}
	choice := func(k FieldKey, group, label, value string, values []string, label0 string) Field {
		f := Field{Key: k, Group: group, Label: label, Kind: KindChoice, Value: value}
		if label0 != "" {
			f.Choices = []FieldChoice{{Value: "", Label: label0}}
		}
		for _, v := range values {
			f.Choices = append(f.Choices, FieldChoice{Value: v, Label: strings.ReplaceAll(v, "_", " ")})
		}
		return f
	}
	const unknown = "not recorded"
	completeness := choice(KeyJDCompleteness, fieldGroupListing, "Ad text is", a.JDCompleteness, store.JDCompleteness, "")
	if a.JDCompleteness == "" {
		completeness = choice(KeyJDCompleteness, fieldGroupListing, "Ad text is", "", store.JDCompleteness, unknown)
	}
	basis := choice(KeySalaryBasis, fieldGroupAsked, "Covers", a.SalaryBasis, nil, unknown)
	basis.Choices = append(basis.Choices, FieldChoice{Value: store.SalaryBase, Label: fieldSalaryBasisWords[store.SalaryBase]},
		FieldChoice{Value: store.SalaryInclSuper, Label: fieldSalaryBasisWords[store.SalaryInclSuper]})
	return append(fields,
		text(KeySource, fieldGroupListing, "Source", a.Source, "e.g. seek, linkedin"),
		text(KeyRecruiter, fieldGroupListing, "Recruiter", a.Recruiter, "the agency, if one posted it"),
		choice(KeyEmploymentType, fieldGroupListing, "Employment", a.EmploymentType, store.EmploymentTypes, unknown),
		text(KeyTermMonths, fieldGroupListing, "Term in months", wholeText(a.TermMonths), "e.g. 12"),
		choice(KeyExtension, fieldGroupListing, "Extension", a.Extension, store.ExtensionValues, unknown),
		choice(KeySponsorship, fieldGroupListing, "Visa sponsorship", a.Sponsorship, store.SponsorshipValues, unknown),
		text(KeyPayMin, fieldGroupPay, "Pay from", numberText(a.PayMin), "e.g. 95.50"),
		text(KeyPayMax, fieldGroupPay, "Pay to", numberText(a.PayMax), "blank for one figure"),
		choice(KeyPayUnit, fieldGroupPay, "Per", a.PayUnit, store.PayUnits, unknown),
		text(KeyCurrency, fieldGroupPay, "Currency", a.Currency, "e.g. AUD"),
		text(KeySalaryExpected, fieldGroupAsked, "Salary expected", numberText(a.SalaryExpected), "e.g. 160000"),
		basis,
		text(KeySalaryStatedAs, fieldGroupAsked, "As you put it", a.SalaryStatedAs, "e.g. $150k - $160k"),
		completeness,
	)
}

func wholeText(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

func numberText(f *float64) string {
	if f == nil {
		return ""
	}
	return strconv.FormatFloat(*f, 'f', -1, 64)
}

// factHelp is what each field with a format rule is refused with.
var factHelp = map[FieldKey]string{
	KeyTermMonths:     "Enter a whole number of months, such as 12",
	KeyPayMin:         "Enter a figure in digits only, such as 95 or 95.50",
	KeyPayMax:         "Enter a figure in digits only, such as 95 or 95.50",
	KeySalaryExpected: "Enter one figure in digits only, such as 160000",
	KeyCurrency:       "Enter a three-letter currency code, such as AUD",
}

// factRule is the rule of the meta.yml reader for k, worded for a form.
func factRule(k FieldKey) func(string) error {
	help, ok := factHelp[k]
	if !ok {
		return nil
	}
	return func(s string) error {
		if store.CheckFact(string(k), factValue(k, s)) != nil {
			return errors.New(help)
		}
		return nil
	}
}

// factValue is a typed fact as it is saved.
func factValue(k FieldKey, s string) string {
	s = strings.TrimSpace(s)
	if k == KeyCurrency {
		return strings.ToUpper(s)
	}
	return s
}

// PersonInput is one row of the People list: the Person as the form opened it (zero for an
// added one) and what the row holds now.
type PersonInput struct {
	Was               store.Contact
	Name, Role, Reach string
}

// contact is the Person as the row would save it. A part left alone keeps its saved text.
func (p PersonInput) contact() store.Contact {
	part := func(typed, was string) string {
		if typed == was {
			return was
		}
		return strings.TrimSpace(typed)
	}
	return editedContact(p.Was, part(p.Name, p.Was.Name), part(p.Role, p.Was.Role), part(p.Reach, p.Was.Reach()))
}

// problem is why a changed row cannot be saved, as the part of it and why.
func (p PersonInput) problem() (FieldKey, string) {
	c := p.contact()
	if c == p.Was {
		return "", ""
	}
	if c.Name == "" && c.Reach() == "" && c.Role != "" {
		return KeyContactName, "Add a name or an email, or clear Their role"
	}
	if c.Reach() != p.Was.Reach() {
		if err := fieldReachRule(c.Reach()); err != nil {
			return KeyContactReach, err.Error()
		}
	}
	return "", ""
}

// ContactsRevision names one People list, to tell whether a form or another writer
// changed it.
func ContactsRevision(list []store.Contact) string {
	var b strings.Builder
	for _, c := range list {
		fmt.Fprintf(&b, "%q %q %q %q\n", c.Name, c.Role, c.Email, c.URL)
	}
	return Revision(b.String())
}

// Revision names one text, to tell whether a file changed since it was read.
func Revision(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// AdText is an ad's text as a form holds it and jd.md keeps it: LF lines, trimmed.
func AdText(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

// EditForm is a sent Edit form.
type EditForm struct {
	// Opened is every field as the form opened with it, Typed as it was sent. KeyAd is in
	// neither: see AdWas and Ad.
	Opened, Typed map[FieldKey]string
	// People are the rows of the People list; PeopleWas is the ContactsRevision of the list
	// the form opened with.
	People    []PersonInput
	PeopleWas string
	// HasAd is set when the form held the ad's text: Ad is what it sent, and AdWas the
	// Revision of the AdText it opened with.
	HasAd     bool
	Ad, AdWas string
}

// changed reports that the Owner changed k in the form. Line breaks a browser drops or
// adds do not count.
func (f EditForm) changed(k FieldKey) bool {
	flat := strings.NewReplacer("\r", "", "\n", "").Replace
	return flat(f.Typed[k]) != flat(f.Opened[k])
}

// EditError is a field the form is refused on. Row is the People row, or -1.
type EditError struct {
	Key     FieldKey
	Row     int
	Message string
}

// AdSave is a new text for jd.md, and what it holds ("" when that is not recorded).
type AdSave struct{ Text, Completeness string }

// EditPlan is what saving a form writes.
type EditPlan struct {
	Patch EditPatch
	Ad    *AdSave
}

// Empty reports that the plan writes nothing.
func (p EditPlan) Empty() bool { return p.Patch.Empty() && p.Ad == nil }

// Apply writes the plan to the Application in folder: meta.yml first, then jd.md through
// the store, which keeps jd_completeness true to the text beside it.
func (p EditPlan) Apply(s *store.Store, folder string) error {
	if err := p.Patch.Apply(s, folder); err != nil {
		return err
	}
	switch {
	case p.Ad == nil:
		return nil
	case p.Ad.Completeness != "":
		return s.ReplaceJD(folder, p.Ad.Text, p.Ad.Completeness)
	}
	var data []byte
	if p.Ad.Text != "" {
		data = []byte(p.Ad.Text + "\n")
	}
	return s.WriteDocument(folder, "jd.md", data)
}

// ErrAdChanged refuses new ad text when jd.md changed since the form opened.
var ErrAdChanged = errors.New("jd.md changed since you opened this form, so it was left as it is")

// Plan is what saving the form over now writes, or the fields it is refused on. ad is the
// text jd.md holds now. Only what the Owner changed is checked and written, so a value
// saved by hand that a rule would refuse never blocks another edit.
func (f EditForm) Plan(now store.Application, ad string, tracks []string, clock func() time.Time) (EditPlan, []EditError) {
	var plan EditPlan
	var refused []EditError
	refuse := func(k FieldKey, row int, message string) {
		refused = append(refused, EditError{Key: k, Row: row, Message: message})
	}
	// The Track the form opened with stays a choice if the Application has left it since.
	if was := f.Opened[KeyTrack]; was != "" && !slices.Contains(tracks, was) {
		tracks = append(slices.Clone(tracks), was)
	}
	values := map[FieldKey]string{}
	now.JDCompleteness = strings.TrimSpace(now.JDCompleteness)
	for _, field := range DesktopEditFields(now, tracks, clock) {
		values[field.Key] = field.Value
		if !f.changed(field.Key) {
			continue
		}
		values[field.Key] = f.Typed[field.Key]
		if err := field.Check(f.Typed[field.Key]); err != nil {
			refuse(field.Key, -1, err.Error())
		}
	}

	answers := ReadAnswers(func(k FieldKey) string { return values[k] }, clock())
	// A next step left alone is the one saved now, however its text would read today.
	var step store.NextStep
	if now.NextStep != nil {
		step = *now.NextStep
	}
	if !f.changed(KeyNextAt) {
		answers.NextAt = step.At
	}
	if !f.changed(KeyNextWhat) {
		answers.NextWhat = step.What
	}
	patch := answers.Changes(now)
	for k := range patch.Scalars {
		if !f.changed(FieldKey(k)) {
			delete(patch.Scalars, k)
		}
	}
	if !f.changed(KeyNextAt) && !f.changed(KeyNextWhat) {
		patch.NextStep = nil
	} else if key, problem := answers.EditProblem(); key == KeyNextAt {
		refuse(key, -1, problem)
	}
	if !f.changed(KeyCloseReason) {
		patch.CloseReason = nil
	}

	current := map[FieldKey]string{}
	for _, field := range DesktopEditFields(now, tracks, clock) {
		current[field.Key] = field.Value
	}
	for _, k := range factKeys {
		if value := factValue(k, values[k]); f.changed(k) && value != current[k] {
			if patch.Scalars == nil {
				patch.Scalars = map[string]string{}
			}
			patch.Scalars[string(k)] = value
		}
	}
	if f.changed(KeyPayMin) || f.changed(KeyPayMax) {
		lo, loErr := strconv.ParseFloat(factValue(KeyPayMin, values[KeyPayMin]), 64)
		hi, hiErr := strconv.ParseFloat(factValue(KeyPayMax, values[KeyPayMax]), 64)
		switch {
		case hiErr == nil && factValue(KeyPayMin, values[KeyPayMin]) == "":
			refuse(KeyPayMin, -1, "Add the lower figure, or clear Pay to")
		case loErr == nil && hiErr == nil && hi < lo:
			refuse(KeyPayMax, -1, "Pay to is below Pay from")
		}
	}

	// The first contact of EditFields is replaced by the whole list.
	patch.Contacts = nil
	list := []store.Contact{}
	for i, row := range f.People {
		if key, problem := row.problem(); problem != "" {
			refuse(key, i, problem)
		}
		if c := row.contact(); c.Name != "" || c.Email != "" || c.URL != "" {
			list = append(list, c)
		}
	}
	if next := ContactsRevision(list); next != f.PeopleWas && next != ContactsRevision(now.Contacts) {
		patch.Contacts = &list
	}
	plan.Patch = patch

	if f.HasAd {
		text := AdText(f.Ad)
		switch typed := Revision(text); {
		case typed == f.AdWas, typed == Revision(AdText(ad)):
		case Revision(AdText(ad)) != f.AdWas:
			refuse(KeyAd, -1, ErrAdChanged.Error())
		default:
			plan.Ad = &AdSave{Text: text, Completeness: now.JDCompleteness}
			if f.changed(KeyJDCompleteness) {
				plan.Ad.Completeness = values[KeyJDCompleteness]
			}
			delete(plan.Patch.Scalars, string(KeyJDCompleteness))
		}
	}
	return plan, refused
}
