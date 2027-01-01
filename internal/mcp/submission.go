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

// ownerSubmittedFailed goes with every failed owner_submitted. The block on approve is
// itself a write, so when none of it could be made only the client can hold back.
const ownerSubmittedFailed = ". This call did not record the submission. If the Owner submitted this form, do not approve or submit it again, " +
	"and do not cancel it: repeat owner_submitted once this is resolved, or reconcile an attempt in verify"

func (w *writer) browserSubmission(in submissionInput) (submissionOutput, error) {
	out, err := w.submit(in)
	if err != nil && in.Action == "owner_submitted" {
		told := *toError(err)
		told.Reason += ownerSubmittedFailed
		return out, &told
	}
	return out, err
}

func (w *writer) submit(in submissionInput) (submissionOutput, error) {
	var out submissionOutput
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	out.Submission, err = w.store.BrowserSubmission(a.Folder, in.SubmissionRequest)
	err = out.made(err)
	return out, err
}
