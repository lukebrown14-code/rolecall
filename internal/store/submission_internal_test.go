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
	t.Parallel()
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
	t.Cleanup(func() { _ = s.Close() })
	s.files = interruptedSubmission{}
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)}); err != nil {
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

// submissionBench is the restart fixture's fern with built PDFs, opened as Desktop opens it.
func submissionBench(t *testing.T) (*Store, string) {
	t.Helper()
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
	t.Cleanup(func() { _ = s.Close() })
	return s, folder
}

// status reports each step of a submission, and refuses nothing.
func TestBrowserSubmissionStatusFollowsEachStep(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	state := func(want string) {
		t.Helper()
		got, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "status"})
		if err != nil || got.State != want {
			t.Fatalf("status = %+v, %v; want %s", got, err, want)
		}
	}
	state(submissionIdle)
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	state(SubmissionPrepared)
	if _, err = s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)}); err != nil {
		t.Fatal(err)
	}
	state(SubmissionVerify)
	if _, err = s.BrowserSubmission(folder, SubmissionRequest{Action: "confirm", Attempt: packet.Attempt, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	state("applied")
	if _, err = s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"}); !errors.Is(err, ErrSubmission) {
		t.Errorf("prepare after applying = %v, want ErrSubmission", err)
	}
}

// Each step is refused out of turn, for another attempt, or without the Owner's word.
func TestBrowserSubmissionRefusesOutOfTurn(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	refused := func(why string, in SubmissionRequest) {
		t.Helper()
		if _, err := s.BrowserSubmission(folder, in); !errors.Is(err, ErrSubmission) {
			t.Errorf("%s: %v, want ErrSubmission", why, err)
		}
	}
	refused("approve before prepare", SubmissionRequest{Action: "approve", Approved: true})
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	refused("prepare twice", SubmissionRequest{Action: "prepare"})
	refused("another attempt", SubmissionRequest{Action: "cancel", Attempt: packet.Attempt + "x"})
	refused("unknown action", SubmissionRequest{Action: "send", Attempt: packet.Attempt})
	refused("approve without approval", SubmissionRequest{Action: "approve", Attempt: packet.Attempt})
	refused("confirm before approve", SubmissionRequest{Action: "confirm", Attempt: packet.Attempt, Confirmed: true})
	refused("not_received before approve", SubmissionRequest{Action: "not_received", Attempt: packet.Attempt, Confirmed: true})

	if err := os.Mkdir(filepath.Join(folder, sentDir), 0o700); err != nil {
		t.Fatal(err)
	}
	refused("a sent folder no confirmation made", SubmissionRequest{Action: "cancel", Attempt: packet.Attempt})
	if err := os.Remove(filepath.Join(folder, sentDir)); err != nil {
		t.Fatal(err)
	}

	if _, err = s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)}); err != nil {
		t.Fatal(err)
	}
	refused("cancel after approve", SubmissionRequest{Action: "cancel", Attempt: packet.Attempt})
	refused("confirm unverified", SubmissionRequest{Action: "confirm", Attempt: packet.Attempt})
	refused("receipt on two lines", SubmissionRequest{Action: "confirm", Attempt: packet.Attempt, Confirmed: true, Receipt: "a\nb"})
	got, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "not_received", Attempt: packet.Attempt, Confirmed: true})
	if err != nil || got.State != submissionIdle {
		t.Fatalf("not_received = %+v, %v; want idle", got, err)
	}
	if _, err := os.Stat(filepath.Join(folder, submissionPrefix+packet.Attempt)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the attempt's copies remain: %v", err)
	}
}

// The employer sees the built PDFs' own names, and sent/ keeps them.
func TestBrowserSubmissionKeepsPDFNames(t *testing.T) {
	for _, tc := range []struct{ name, resume, letter string }{
		{"current PDF names", "resume-fern.pdf", "cover-letter-fern.pdf"},
		{"earlier PDF names", "Alex Quinn Resume Fern.pdf", "Alex Quinn Fern Resume Writer Cover Letter.pdf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resume, letter := tc.resume, tc.letter
			s, folder := submissionBench(t)
			for _, name := range []string{resume, letter} {
				if _, err := s.PublishPDF(folder, name, []byte("%PDF-1.7\n"+name+"\n%%EOF")); err != nil {
					t.Fatal(err)
				}
			}
			packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(packet.Resume) != resume || filepath.Base(packet.Letter) != letter {
				t.Fatalf("staged %q and %q", packet.Resume, packet.Letter)
			}
			submitPacket(t, s, folder, packet.Attempt)
			for _, name := range []string{resume, letter} {
				if _, err := os.Stat(filepath.Join(folder, sentDir, outDir, name)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

// An attempt an earlier version staged as Resume.pdf and Cover Letter.pdf still completes.
func TestBrowserSubmissionAcceptsEarlierStagedNames(t *testing.T) {
	s, folder := submissionBench(t)
	for _, name := range []string{"Alex Quinn Resume Fern.pdf", "Alex Quinn Fern Cover Letter.pdf"} {
		if _, err := s.PublishPDF(folder, name, []byte("%PDF-1.7\n"+name+"\n%%EOF")); err != nil {
			t.Fatal(err)
		}
	}
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(packet.Resume)
	for from, to := range map[string]string{packet.Resume: "Resume.pdf", packet.Letter: "Cover Letter.pdf"} {
		if err := os.Rename(from, filepath.Join(dir, to)); err != nil {
			t.Fatal(err)
		}
	}
	submitPacket(t, s, folder, packet.Attempt)
}

func submitPacket(t *testing.T, s *Store, folder, attempt string) {
	t.Helper()
	for _, in := range []SubmissionRequest{
		{Action: "approve", Attempt: attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)},
		{Action: "confirm", Attempt: attempt, Confirmed: true},
	} {
		if _, err := s.BrowserSubmission(folder, in); err != nil {
			t.Fatalf("%s: %v", in.Action, err)
		}
	}
}

func TestBrowserSubmissionListsUppercaseAttachedPDF(t *testing.T) {
	s, folder := submissionBench(t)
	slot, err := ApplicationSlot(folder, AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	const name = "Jane Resume.PDF"
	if _, _, err := s.Attach(slot, Upload{name: name, data: []byte("%PDF-1.7\nattachment\n%%EOF")}, ""); err != nil {
		t.Fatal(err)
	}
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare", AttachedResume: true})
	if err != nil {
		t.Fatal(err)
	}
	submitPacket(t, s, folder, packet.Attempt)
	sent, err := s.SentCopy(folder)
	if err != nil || sent == nil {
		t.Fatalf("SentCopy = %v, %v", sent, err)
	}
	for _, file := range sent.Files {
		if file.Name == name && file.Document == AttachedResume && !file.Attached {
			return
		}
	}
	t.Errorf("submitted resume %q missing from %v", name, sent.Files)
}

func TestUploadName(t *testing.T) {
	for _, c := range []struct{ name, document, want string }{
		{"resume-acme.pdf", AttachedResume, "resume-acme.pdf"},
		{"cover-letter-acme.pdf", AttachedCoverLetter, "cover-letter-acme.pdf"},
		{"resume-cover-letter-co.pdf", AttachedResume, "resume-cover-letter-co.pdf"},
		{"Alex Quinn Resume Acme.pdf", AttachedResume, "Alex Quinn Resume Acme.pdf"},
		{"final v2.pdf", AttachedResume, "fallback.pdf"},
		{"Resume and Cover Letter.pdf", AttachedResume, "fallback.pdf"},
		{"Resume.pdf", AttachedCoverLetter, "fallback.pdf"},
	} {
		if got := uploadName(c.name, c.document, "fallback.pdf"); got != c.want {
			t.Errorf("uploadName(%q, %s) = %q, want %q", c.name, c.document, got, c.want)
		}
	}
	for _, forbidden := range "<>:\"|?*\\\x00\x1f\x7f\u0085" {
		name := "Alex Quinn Resume Engineer " + string(forbidden) + " Platform.pdf"
		if got := uploadName(name, AttachedResume, "Resume.pdf"); got != "Resume.pdf" {
			t.Errorf("uploadName(%q) = %q, want Resume.pdf", name, got)
		}
	}
}

// A backup needs both staged PDFs whole, whatever they are called.
func TestBackupChecksStagedPDFs(t *testing.T) {
	s, folder := submissionBench(t)
	const letter = "cover-letter-fern.pdf"
	if _, err := s.PublishPDF(folder, letter, []byte("%PDF-1.7\nletter\n%%EOF")); err != nil {
		t.Fatal(err)
	}
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(filepath.Join(t.TempDir(), "whole")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(packet.Letter, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(filepath.Join(t.TempDir(), "damaged")); err == nil {
		t.Fatal("backed up a damaged staged PDF")
	}
}

// A second copy of the resume does not stand in for the letter.
func TestBrowserSubmissionRefusesARepeatedResume(t *testing.T) {
	s, folder := submissionBench(t)
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	revision := reviewedForm(t, s, folder)
	if err := os.Remove(packet.Letter); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(packet.Resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(packet.Resume), "Resume 2.pdf"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: revision}); !errors.Is(err, ErrSubmission) {
		t.Errorf("approve = %v, want ErrSubmission", err)
	}
}
