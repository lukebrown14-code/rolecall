package mcp

import "github.com/lukebrown14-code/rolecall/internal/store"

type submissionInput struct {
	ID string `json:"id"`
	store.SubmissionRequest
}

type submissionOutput struct {
	store.Submission
	warned
}

func (w *writer) browserSubmission(in submissionInput) (submissionOutput, error) {
	var out submissionOutput
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	out.Submission, err = w.store.BrowserSubmission(a.Folder, in.SubmissionRequest)
	err = out.made(err)
	return out, err
}
