package mcp

import (
	"context"
	"errors"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type evidenceInput struct {
	Text        string `json:"text"`
	Source      string `json:"source" jsonschema:"Short provenance label from the Owner conversation, never a transcript"`
	Basis       string `json:"basis" jsonschema:"explicit or confirmed by the Owner"`
	Application string `json:"application,omitempty"`
}

type evidenceCorrection struct {
	evidenceInput
	Was int64 `json:"was" jsonschema:"Current evidence version being corrected"`
}

type formAnswerInput struct {
	evidenceInput
	Key string `json:"key" jsonschema:"Form answer key, for example work_rights.notice or questions.drivers_licence"`
}

type formAnswerCorrection struct {
	formAnswerInput
	Previous string `json:"previous" jsonschema:"Current answer as read from the form-answers resource"`
}

type captureResult struct {
	ID          int64  `json:"id,omitempty"`
	Version     int64  `json:"version,omitempty"`
	Summary     string `json:"summary"`
	Source      string `json:"source,omitempty"`
	Application string `json:"application,omitempty"`
	Created     string `json:"created,omitempty"`
}

type evidenceFact struct {
	captureResult
	Text string `json:"text"`
}

type evidenceList struct {
	Facts []evidenceFact `json:"facts"`
}

func conversationTools(w *writer) []Tool {
	return []Tool{
		writeTool(w, "capture_evidence", "Record one explicit or Owner-confirmed professional fact. Ask about contradictions first. Use only Owner statements, excluding private advice, ads, generated prose and preferences.", Additive, (*writer).captureEvidence),
		NewTool("list_evidence", "List current professional facts and their version IDs for review or correction.", ReadOnly, func(_ context.Context, _ struct{}) (evidenceList, error) {
			versions, err := w.store.CurrentEvidence()
			if err != nil {
				return evidenceList{}, err
			}
			out := evidenceList{Facts: []evidenceFact{}}
			for _, v := range versions {
				out.Facts = append(out.Facts, evidenceFact{captureResult: captureResult{
					ID: v.Record, Version: v.ID, Source: v.Source, Application: v.Application, Created: v.Created, Summary: v.Reason,
				}, Text: store.DocumentText(v.Text)})
			}
			return out, nil
		}),
		writeTool(w, "correct_evidence", "Append an explicit Owner correction to the current version of an existing professional fact.", Destructive, (*writer).correctEvidence),
		writeTool(w, "capture_form_answer", "Save a new answer the Owner explicitly gave for reuse. Check the form-answers resource first. Consent, declarations and diversity are outside this tool.", Additive, (*writer).captureFormAnswer),
		writeTool(w, "correct_form_answer", "Save the Owner's explicit correction to a reusable answer, using its current value as previous.", Destructive, (*writer).correctFormAnswer),
	}
}

func (w *writer) captureEvidence(in evidenceInput) (captureResult, error) {
	return w.recordFact(in, 0)
}

func (w *writer) correctEvidence(in evidenceCorrection) (captureResult, error) {
	if in.Was <= 0 {
		return captureResult{}, &Error{Code: Refused, Reason: "Provide the current professional evidence version."}
	}
	return w.recordFact(in.evidenceInput, in.Was)
}

func (w *writer) recordFact(in evidenceInput, was int64) (captureResult, error) {
	c, err := w.conversationCapture(in)
	if err != nil {
		return captureResult{}, err
	}
	receipt, err := w.store.CaptureProfessionalFact(c, was)
	return checkedCapture(receipt, err)
}

func (w *writer) captureFormAnswer(in formAnswerInput) (captureResult, error) {
	return w.recordFormAnswer(in, nil)
}

func (w *writer) correctFormAnswer(in formAnswerCorrection) (captureResult, error) {
	if in.Previous == "" {
		return captureResult{}, &Error{Code: Refused, Reason: "Provide the current reusable answer."}
	}
	return w.recordFormAnswer(in.formAnswerInput, &in.Previous)
}

func (w *writer) recordFormAnswer(in formAnswerInput, previous *string) (captureResult, error) {
	if store.CommonFormQuestion(in.Key) {
		return captureResult{}, &Error{Code: Refused, Reason: "A common question is saved only with set_form_answer, on the Owner's choice."}
	}
	c, err := w.conversationCapture(in.evidenceInput)
	if err != nil {
		return captureResult{}, err
	}
	receipt, err := w.store.CaptureFormAnswer(c, in.Key, previous)
	return checkedCapture(receipt, err)
}

func (w *writer) conversationCapture(in evidenceInput) (store.ConversationCapture, error) {
	if in.Application != "" {
		if _, err := w.application(in.Application); err != nil {
			return store.ConversationCapture{}, err
		}
	}
	return store.ConversationCapture{Text: in.Text, Source: in.Source, Application: in.Application, Basis: in.Basis}, nil
}

func checkedCapture(r store.CaptureReceipt, err error) (captureResult, error) {
	if errors.Is(err, store.ErrCaptureConflict) {
		return captureResult{}, &Error{Code: Refused, Reason: "Review the existing Profile record with the Owner before correcting or restoring it."}
	}
	if store.WouldWrite(err) {
		return captureResult{}, err
	}
	if err != nil {
		return captureResult{}, &Error{Code: Refused, Reason: "Provide a valid, sourced, explicit or Owner-confirmed statement."}
	}
	return captureResult{
		ID: r.ID, Version: r.Version, Summary: r.Summary,
		Source: r.Source, Application: r.Application, Created: r.Created,
	}, nil
}
