package mcp

import "github.com/lukebrown14-code/rolecall/internal/store"

type submissionInput struct {
	ID string `json:"id"`
	store.SubmissionRequest
}

func (w *writer) browserSubmission(in submissionInput) (store.Submission, error) {
	a, err := w.application(in.ID)
	if err != nil {
		return store.Submission{}, err
	}
	return w.store.BrowserSubmission(a.Folder, in.SubmissionRequest)
}
