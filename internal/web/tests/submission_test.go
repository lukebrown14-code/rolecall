package web_test

import (
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestBrowserSubmissionReviewInDesktop(t *testing.T) {
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	put(t, filepath.Join(folder, "attached/resume/Selected.pdf"), "%PDF-1.7\nselected\n%%EOF")
	put(t, filepath.Join(folder, "out/Cover Letter.pdf"), "%PDF-1.7\nletter\n%%EOF")
	ws, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	packet, err := ws.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare", AttachedResume: true})
	if err != nil {
		t.Fatal(err)
	}
	desktop := signedInMover(t, startWithStore(t, ws), root)
	const page = "/leads?app=SWE%2Ffern"
	says(t, desktop.get(page), "Review or cancel the prepared submission")
	if _, err = ws.BrowserSubmission(folder, store.SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true}); err != nil {
		t.Fatal(err)
	}
	says(t, desktop.get(page), "Check the submission with your Harness")
}
