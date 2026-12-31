package screens_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestBrowserSubmissionReviewInDesktop(t *testing.T) {
	t.Parallel()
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
	if _, err = ws.BrowserSubmission(folder, store.SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: testenv.ReviewedForm(t, ws, folder)}); err != nil {
		t.Fatal(err)
	}
	says(t, desktop.get(page), "Check the submission with your Harness")
}

func TestConcurrentApprovalAfterUpgrade(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	put(t, filepath.Join(folder, "out/Resume.pdf"), "%PDF-1.7\nresume\n%%EOF")
	put(t, filepath.Join(folder, "out/Cover Letter.pdf"), "%PDF-1.7\nletter\n%%EOF")
	downgradeWorkspace(t, root)
	first, second := openProduction(t, root), openProduction(t, root)
	packet, err := first.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	approve := store.SubmissionRequest{Action: "approve", Approved: true, FormRevision: testenv.ReviewedForm(t, first, folder), Attempt: packet.Attempt}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, ws := range []*store.Store{first, second} {
		go func() {
			<-start
			result, err := ws.BrowserSubmission(folder, approve)
			if err == nil && result.State != "submit_once" {
				t.Errorf("unexpected approval %q", result.State)
			}
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, store.ErrSubmission) {
		t.Fatalf("expected one approval and one refusal, got %v and %v", a, b)
	}
	if _, err := openProduction(t, root).BrowserSubmission(folder, approve); !errors.Is(err, store.ErrSubmission) {
		t.Fatalf("replayed approval after reopen: %v", err)
	}
}

func TestDesktopNamesTheSentCopySetAside(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "jobs", restartID, "sent.unfinished-2026-10-01/out/Resume.pdf"), "changed")
	desktop := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	says(t, desktop.get("/leads?app=SWE%2Ffern"), "Rolecall kept it in sent.unfinished-2026-10-01")
}
