package store

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
)

// The questions employer forms often ask that a client may not guess. The Owner chooses for
// each to save an answer, to be asked every time, or to skip it, which saves nothing.

// FormAlwaysAsk is the value of an answer the Owner wants to be asked for every time.
const FormAlwaysAsk = "always_ask"

// consentsSection holds the consents to accept or decline.
const consentsSection = "consents"

// declarationTrue is the declaration that every answer on a form is true.
const declarationTrue = "declarations.answers_true"

// answeredSection dates the answers that go out of date.
const answeredSection = "answered"

// staleAfterDays is how long a dated answer holds before the Owner is asked again.
const staleAfterDays = 30

// The states of a common question.
const (
	FormSaved      = "saved"
	FormAlwaysAsks = FormAlwaysAsk
	FormUnanswered = "unanswered"
	FormOutOfDate  = "out_of_date"
	FormAskOnForm  = "ask_on_form"
)

type commonQuestion struct {
	key, question string
	// onForm is asked on each form and never saved. dated goes out of date.
	onForm, dated bool
}

var commonQuestions = []commonQuestion{
	{key: "work_rights.visa_expiry", question: "When does your visa expire?"},
	{key: "declarations.criminal_convictions", question: "Do you have any criminal convictions?"},
	{key: "questions.travel_plans", question: "Do you have any upcoming travel or planned leave?", dated: true},
	{key: "questions.current_pay", question: "What is your current pay?", dated: true},
	{key: "consents.privacy_statement", question: "Do you agree to an employer's privacy policy (accept or decline)?"},
	{key: "questions.relatives_at_company", question: "Do you have relatives at the company?", onForm: true},
	{key: declarationTrue, question: "Do you declare that your answers are true?", onForm: true},
}

// sensitiveFormSections hold answers only the Owner's explicit instruction may change.
var sensitiveFormSections = []string{consentsSection, "declarations", "diversity"}

func commonQuestionFor(key string) (commonQuestion, bool) {
	i := slices.IndexFunc(commonQuestions, func(q commonQuestion) bool { return q.key == key })
	if i < 0 {
		return commonQuestion{}, false
	}
	return commonQuestions[i], true
}

// CommonFormQuestion reports that key names a common question.
func CommonFormQuestion(key string) bool {
	_, ok := commonQuestionFor(key)
	return ok
}

// ErrFormRestoreOnForm reports a restore that would bring back an answer never saved.
var ErrFormRestoreOnForm = errors.New("that version holds an answer that is asked on the form itself and never saved")

// reintroducesOnForm reports that the form-answers.yml text next holds an answer to a
// question asked on the form that current does not. Text that cannot be read might.
func reintroducesOnForm(current, next string) bool {
	parse := func(text string) (FormAnswers, error) {
		return ParseFormAnswers(DocumentText(strings.TrimPrefix(text, "\ufeff")))
	}
	after, err := parse(next)
	if err != nil {
		return true
	}
	// An unreadable current file holds no answer to keep.
	before, _ := parse(current)
	return slices.ContainsFunc(commonQuestions, func(q commonQuestion) bool {
		v := after.value(q.key)
		return q.onForm && v != "" && v != FormAlwaysAsk && v != before.value(q.key)
	})
}

// Saved reports that the file holds an answer for key, not the wish to be asked.
func (a FormAnswers) Saved(key string) bool {
	v := a.value(key)
	return v != "" && v != FormAlwaysAsk
}

// SensitiveFormAnswer reports that key's answer is saved or changed only on the Owner's
// explicit instruction: a consent, declaration, diversity answer, common question or the
// day of one.
func SensitiveFormAnswer(key string) bool {
	section, _, nested := strings.Cut(key, ".")
	return CommonFormQuestion(key) || nested && (section == answeredSection || slices.Contains(sensitiveFormSections, section))
}

// value is the answer key names as text, or "".
func (a FormAnswers) value(key string) string {
	section, field, nested := strings.Cut(key, ".")
	if !nested {
		return answerValue(a.Answers[key])
	}
	values, _ := a.Answers[section].(map[string]any)
	return answerValue(values[field])
}

// MayKeep reports whether the answer to the question key names may be saved anywhere,
// a record of a form included. A question asked on the form itself and one the Owner is
// always asked may not. A sensitive one may only once the Owner has chosen to save it.
func (a FormAnswers) MayKeep(key string) bool {
	q, _ := commonQuestionFor(key)
	saved := a.value(key)
	if q.onForm || saved == FormAlwaysAsk {
		return false
	}
	return saved != "" || !SensitiveFormAnswer(key)
}

// CommonAnswer is where a common question stands. Answered is the day a dated answer was saved.
type CommonAnswer struct {
	Key      string `json:"key"`
	Question string `json:"question"`
	State    string `json:"state"`
	Answered string `json:"answered,omitempty"`
}

// Common is every common question and where it stands on the day of now.
func (a FormAnswers) Common(now time.Time) []CommonAnswer {
	out := make([]CommonAnswer, 0, len(commonQuestions))
	for _, q := range commonQuestions {
		c := CommonAnswer{Key: q.key, Question: q.question, State: FormSaved}
		switch value := a.value(q.key); {
		case q.onForm:
			c.State = FormAskOnForm
		case value == "":
			c.State = FormUnanswered
		case value == FormAlwaysAsk:
			c.State = FormAlwaysAsks
		case q.dated:
			_, field, _ := strings.Cut(q.key, ".")
			c.Answered = a.value(answeredSection + "." + field)
			// A missing or unreadable day is out of date too.
			day, err := time.Parse(time.DateOnly, c.Answered)
			if err != nil || now.Format(time.DateOnly) >= day.AddDate(0, 0, staleAfterDays).Format(time.DateOnly) {
				c.State = FormOutOfDate
			}
		}
		out = append(out, c)
	}
	return out
}

// Known is the answers a client may fill a form with on the day of now: Answers without
// those the Owner is always asked for, those out of date or asked on the form, and the days.
func (a FormAnswers) Known(now time.Time) map[string]any {
	unknown := map[string]bool{}
	for _, c := range a.Common(now) {
		unknown[c.Key] = c.State != FormSaved
	}
	out := map[string]any{}
	for name, value := range a.Answers {
		section, nested := value.(map[string]any)
		switch {
		case name == answeredSection:
		case !nested:
			if value != FormAlwaysAsk {
				out[name] = value
			}
		default:
			kept := maps.Clone(section)
			maps.DeleteFunc(kept, func(field string, v any) bool { return v == FormAlwaysAsk || unknown[name+"."+field] })
			if len(kept) > 0 {
				out[name] = kept
			}
		}
	}
	return out
}

// dateAnswer keeps the day beside a dated answer just set to value, or removes it with the
// answer, or when value is nil or FormAlwaysAsk.
func dateAnswer(raw, key string, value *string, now time.Time) (string, error) {
	q, _ := commonQuestionFor(key)
	if !q.dated {
		return raw, nil
	}
	_, field, _ := strings.Cut(key, ".")
	if value != nil && *value != FormAlwaysAsk {
		return setFormAnswer(raw, answeredSection, field, now.Format(time.DateOnly))
	}
	entries, err := formEntries(DocumentText(strings.TrimPrefix(raw, "\ufeff")))
	if err != nil || !slices.ContainsFunc(entries, func(e formEntry) bool { return e.section == answeredSection && e.key == field }) {
		return raw, err
	}
	return removeFormAnswer(raw, answeredSection, field)
}
