package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type interruptedSubmission struct{ osFiles }

func (f interruptedSubmission) Rename(from, to string) error {
	if err := f.osFiles.Rename(from, to); err != nil {
		return err
	}
	if filepath.Base(to) == sentDir {
		return errors.New("interrupted after publishing the packet")
	}
	return nil
}

func TestBrowserSubmissionInterruptedConfirmation(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs/SWE/fern")
	if err := os.Mkdir(filepath.Join(folder, outDir), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Resume.pdf", "Cover Letter.pdf"} {
		if err := os.WriteFile(filepath.Join(folder, outDir, name), []byte("%PDF-1.7\n"+name+"\n%%EOF"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	s.files = interruptedSubmission{}
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true}); err != nil {
		t.Fatal(err)
	}
	confirm := SubmissionRequest{Action: "confirm", Attempt: packet.Attempt, Confirmed: true, Receipt: "SIM-42"}
	if _, err = s.BrowserSubmission(folder, confirm); err == nil {
		t.Fatal("expected interruption")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.BrowserSubmission(folder, confirm); err != nil {
		t.Fatal(err)
	}
	a, err := reopened.Rescan(folder)
	if err != nil || a.Status != StatusApplied || a.SubmissionState != "" {
		t.Fatal("confirmation not recovered", err)
	}
}
