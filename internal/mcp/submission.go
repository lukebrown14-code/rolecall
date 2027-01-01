package mcp

import "github.com/lukebrown14-code/rolecall/internal/store"

type submissionInput struct {
	ID string `json:"id"`
	store.SubmissionRequest
}

// ownerSubmittedFailed goes with every failed owner_submitted. The block on approve is
// itself a write, so when none of it could be made only the client can hold back.
const ownerSubmittedFailed = ". This call did not record the submission. If the Owner submitted this form, do not approve or submit it again, " +
	"and do not cancel it: repeat owner_submitted once this is resolved, or reconcile an attempt in verify"

func (w *writer) browserSubmission(in submissionInput) (store.Submission, error) {
	out, err := w.submit(in)
	if err != nil && in.Action == "owner_submitted" {
		told := *toError(err)
		told.Reason += ownerSubmittedFailed
		return out, &told
	}
	return out, err
}

func (w *writer) submit(in submissionInput) (store.Submission, error) {
	a, err := w.application(in.ID)
	if err != nil {
		return store.Submission{}, err
	}
	return w.store.BrowserSubmission(a.Folder, in.SubmissionRequest)
}
