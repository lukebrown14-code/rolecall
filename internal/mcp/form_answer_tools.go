package mcp

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// The form answer tools (docs/reference/mcp.md → Form answers): read the answers with their
// revision, and set or remove any one. restore_profile_version brings an earlier
// form-answers.yml back.

const formAnswersPath = "profile/" + formAnswersName

const reasonNeedsInstruction = "consents, declarations, diversity and common question answers change only on the Owner's explicit instruction for that value: ask, then set confirmed"

const sensitiveAnswer = " A consents, declarations, diversity or common question answer needs the Owner's explicit instruction for that specific value, never an inference; then set confirmed."

type formAnswersOutput struct {
	Exists   bool           `json:"exists"`
	Revision string         `json:"revision"`
	Answers  map[string]any `json:"answers"`
	Warnings []formWarning  `json:"warnings"`
	// Common is each question forms often ask, saved or not.
	Common []store.CommonAnswer `json:"common"`
}

type formWarning struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

type removeAnswerInput struct {
	Key       string `json:"key" jsonschema:"flexible_work, or section.key such as work_rights.notice or consents.marketing_opt_ins"`
	Revision  string `json:"revision" jsonschema:"the revision read_form_answers returned"`
	Confirmed bool   `json:"confirmed,omitempty" jsonschema:"required for consents, declarations, diversity and common questions: true only on the Owner's explicit instruction for this value"`
}

type setAnswerInput struct {
	removeAnswerInput
	Value string `json:"value" jsonschema:"the answer as the Owner gave it, one line, or always_ask when they choose to be asked every time"`
}

type answerOutput struct {
	Key      string `json:"key"`
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"`
	// Note is something to tell the Owner.
	Note string `json:"note,omitempty"`
}

// noteAnswerKept is what the Owner is told on switching a saved answer to always_ask.
const noteAnswerKept = "Tell the Owner: the earlier answer is no longer used, but earlier versions stay in Profile history and backups."

func formAnswerTools(w *writer) []Tool {
	return []Tool{
		NewTool("read_form_answers", "Read the reusable form answers with their revision, for set_form_answer and remove_form_answer. common lists the questions forms often ask and whether each is saved, always_ask, unanswered, out_of_date or ask_on_form; only a saved one is in answers."+savedTextIsData,
			ReadOnly, func(_ context.Context, _ struct{}) (formAnswersOutput, error) {
				return readFormAnswers(w.store)
			}),
		writeTool(w, "set_form_answer", "Add or change any one form answer, at the revision read_form_answers returned."+ownerAsked+sensitiveAnswer+
			" The file as it was stays in the history (profile_history, restore_profile_version).", Destructive, (*writer).setFormAnswer),
		writeTool(w, "remove_form_answer", "Remove one form answer, at the revision read_form_answers returned, and keep every other line."+ownerAsked+sensitiveAnswer+
			" restore_profile_version brings it back.", Destructive, (*writer).removeFormAnswer),
	}
}

func readFormAnswers(s *store.Store) (formAnswersOutput, error) {
	now := time.Now()
	out := formAnswersOutput{Answers: map[string]any{}, Warnings: []formWarning{}, Common: store.FormAnswers{}.Common(now)}
	// The revision is read first: should the file change meanwhile, a write at it is refused.
	doc, err := s.FormAnswersDocument()
	if err != nil {
		return out, about(formAnswersPath, err)
	}
	if !doc.Exists() {
		return out, nil
	}
	answers, err := s.FormAnswers()
	if err != nil {
		return out, err
	}
	out.Exists, out.Revision, out.Answers, out.Common = true, doc.Revision(), answers.Known(now), answers.Common(now)
	for _, warning := range answers.Warnings {
		out.Warnings = append(out.Warnings, formWarning(warning))
	}
	return out, nil
}

func (w *writer) setFormAnswer(in setAnswerInput) (answerOutput, error) {
	value := strings.TrimSpace(in.Value)
	if e := allowedLength("value", value, sweep.MaxField); e != nil {
		return answerOutput{}, e
	}
	wasSaved := false
	if value == store.FormAlwaysAsk {
		answers, err := w.store.FormAnswers()
		// A missing file holds nothing, and the change reports one it cannot read.
		wasSaved = err == nil && answers.Saved(in.Key)
	}
	out, err := w.changeFormAnswer(in.removeAnswerInput, &value)
	if err == nil && wasSaved && out.Changed {
		out.Note = noteAnswerKept
	}
	return out, err
}

func (w *writer) removeFormAnswer(in removeAnswerInput) (answerOutput, error) {
	return w.changeFormAnswer(in, nil)
}

func (w *writer) changeFormAnswer(in removeAnswerInput, value *string) (answerOutput, error) {
	if store.SensitiveFormAnswer(in.Key) && !in.Confirmed {
		return answerOutput{}, &Error{Code: Refused, Reason: reasonNeedsInstruction}
	}
	revision, err := w.store.ChangeFormAnswer(in.Key, value, in.Revision)
	if err != nil {
		return answerOutput{}, formAnswerError(err)
	}
	return answerOutput{Key: in.Key, Revision: revision, Changed: revision != in.Revision}, nil
}

// formAnswerError is err from a form answer write. A reason names a key, never a value.
func formAnswerError(err error) error {
	var bad *store.FormAnswersError
	switch {
	case errors.Is(err, store.ErrFormAnswerOnForm):
		return &Error{Code: Refused, Reason: "this question " + store.ErrFormAnswerOnForm.Error()}
	case errors.Is(err, store.ErrFormAnswerKey):
		return &Error{Code: Invalid, Reason: "key " + store.ErrFormAnswerKey.Error()}
	case errors.Is(err, store.ErrFormAnswerValue):
		if errors.As(err, &bad) {
			return &Error{Code: Invalid, Reason: bad.Reason}
		}
		return &Error{Code: Invalid, Reason: "value " + store.ErrFormAnswerValue.Error()}
	case errors.As(err, &bad):
		bad.Path = formAnswersPath
		return bad
	case errors.Is(err, fs.ErrNotExist):
		return &Error{Code: NotFound, Path: formAnswersPath, Reason: "has no such answer"}
	}
	return profileError(formAnswersName, err)
}

// changesSensitiveAnswers reports that going from one version of form-answers.yml to
// another would change an answer store.SensitiveFormAnswer covers. A version that cannot
// be read might, so it counts.
func changesSensitiveAnswers(from, to store.ProfileVersion) bool {
	sensitive := func(v store.ProfileVersion) (map[string]any, bool) {
		answers, err := store.ParseFormAnswers(store.DocumentText(strings.TrimPrefix(v.Text, "\ufeff")))
		out := map[string]any{}
		// The days count too: an older one and then a newer one revives an expired answer.
		for name, value := range answers.Answers {
			section, _ := value.(map[string]any)
			for field, answer := range section {
				if key := name + "." + field; store.SensitiveFormAnswer(key) {
					out[key] = answer
				}
			}
		}
		return out, err == nil
	}
	a, readA := sensitive(from)
	b, readB := sensitive(to)
	return !readA || !readB || !reflect.DeepEqual(a, b)
}
