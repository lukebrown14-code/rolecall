package mcp

import (
	"context"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The form record tools (docs/reference/mcp.md → Form records): save what was entered in an
// employer's form, read it back, and list which forms wait for the Owner.

type saveFormInput struct {
	ID       string `json:"id" jsonschema:"Application id under jobs/"`
	Revision int64  `json:"revision" jsonschema:"the revision read_form_record or save_form_record returned, or 0 for a new record"`
	store.FormContent
	Files []string `json:"files" jsonschema:"each prepared file attached to the form, resume and/or cover-letter"`
}

type readFormInput struct {
	ID string `json:"id" jsonschema:"Application id under jobs/"`
}

type formRecordOutput struct {
	ID string `json:"id"`
	store.FormRecord
}

type listFormsInput struct {
	State string `json:"state,omitempty" jsonschema:"blocked, needs_answers, ready_for_approval or submitted. Omitted lists every form not submitted"`
}

type formRow struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Company      string   `json:"company"`
	State        string   `json:"state"`
	Reason       string   `json:"reason,omitempty"`
	URL          string   `json:"url"`
	FilledAt     string   `json:"filled_at"`
	Revision     int64    `json:"revision"`
	NeedsAnswers []string `json:"needs_answers" jsonschema:"the questions that wait for the Owner"`
}

type listFormsOutput struct {
	Forms []formRow `json:"forms"`
}

func formRecordTools(s *store.Store, w *writer) []Tool {
	return []Tool{
		writeTool(w, "save_form_record", "Save everything now entered in one Application's employer form, replacing its record: every question with its answer or why it is blank, every consent box, and the prepared files attached. "+
			"Save again after each change on the page. A change makes a new revision, which needs a new approval. "+
			"Mark a question sensitive false only when it certainly is not, and never put a sensitive answer in any other field: Rolecall drops one unless it is the answer the Owner saved.", Idempotent, (*writer).saveForm),
		NewTool("read_form_record", "Read an Application's form record with its revision and state, for the Owner to review before approval."+savedTextIsData, ReadOnly,
			func(_ context.Context, in readFormInput) (formRecordOutput, error) {
				out := formRecordOutput{ID: in.ID}
				folder, e := readableApplicationID(s, in.ID)
				if e != nil {
					return out, e
				}
				var err error
				out.FormRecord, err = s.FormRecord(folder)
				return out, err
			}),
		NewTool("list_form_records", "List the employer forms being filled in: which are ready for approval, which need answers from the Owner, and which are blocked and why. Approve and submit one Application at a time."+savedTextIsData, ReadOnly,
			func(_ context.Context, in listFormsInput) (listFormsOutput, error) {
				return listForms(s, in.State)
			}),
	}
}

func (w *writer) saveForm(in saveFormInput) (formRecordOutput, error) {
	out := formRecordOutput{ID: in.ID}
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	out.FormRecord, err = w.store.SaveFormRecord(a.Folder, in.FormContent, in.Files, in.Revision)
	return out, err
}

func listForms(s *store.Store, state string) (listFormsOutput, error) {
	out := listFormsOutput{Forms: []formRow{}}
	if state != "" && !slices.Contains(store.FormStates, state) {
		return out, &Error{Code: Invalid, Reason: "state must be one of " + strings.Join(store.FormStates, ", ")}
	}
	forms, err := s.FormRecords()
	if err != nil {
		return out, err
	}
	for _, f := range forms {
		r := f.Record
		if state != "" && r.State != state || state == "" && r.State == store.FormSubmitted {
			continue
		}
		out.Forms = append(out.Forms, formRow{ID: applicationID(s.Root(), f.Folder), Title: f.Title, Company: f.Company, State: r.State,
			Reason: r.Reason, URL: r.URL, FilledAt: r.FilledAt, Revision: r.Revision, NeedsAnswers: r.Waiting()})
	}
	return out, nil
}
