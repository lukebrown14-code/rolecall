package web_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestRecoveryBrowserAttempt(t *testing.T) {
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	const chosen = "%PDF-1.7\nchosen\n%%EOF"
	put(t, filepath.Join(folder, "attached/resume/Selected.pdf"), chosen)
	put(t, filepath.Join(folder, "out/Cover Letter.pdf"), "%PDF-1.7\nletter\n%%EOF")
	ws := openProduction(t, root)
	packet, err := ws.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare", AttachedResume: true})
	if err != nil {
		t.Fatal(err)
	}
	approve := store.SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true}
	if _, err = ws.BrowserSubmission(folder, approve); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	put(t, packet.Resume, "damaged")
	if err = ws.Backup(backup); err == nil {
		t.Fatal("accepted damaged upload awaiting confirmation")
	}
	put(t, packet.Resume, chosen)
	if err = ws.Backup(backup); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err = store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	restored := openProduction(t, dest)
	folder = filepath.Join(dest, "jobs", restartID)
	desktop := signedInMover(t, startWithStore(t, restored), dest)
	says(t, desktop.get("/leads?app=SWE%2Ffern"), "Check the submission with your Harness")
	call := restartClient(t, openProduction(t, dest))
	status := eventOutput[store.Submission](t, call("browser_submission", map[string]any{"id": restartID, "action": "status"}).StructuredContent)
	if status.State != store.SubmissionVerify || status.Attempt != packet.Attempt {
		t.Fatal(status)
	}
	if _, err = restored.BrowserSubmission(folder, approve); !errors.Is(err, store.ErrSubmission) {
		t.Fatal("replayed approval", err)
	}
	call("browser_submission", map[string]any{"id": restartID, "action": "confirm", "attempt": packet.Attempt, "confirmed": true, "receipt": "Synthetic receipt"})
	if got := restartFile(t, folder, "sent/out/Resume.pdf"); got != chosen {
		t.Fatal(got)
	}
}
