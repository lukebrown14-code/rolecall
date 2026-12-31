package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// killedAtPublish copies live's Workspace to root at the first sync after sent/ is published.
func killedAtPublish(live *Store, folder, root string) func(op, path string) error {
	done := false
	return func(op, path string) error {
		if published, err := lexists(filepath.Join(folder, sentDir)); err != nil || done || op != "sync" || path != folder || !published {
			return err
		}
		done = true
		return os.CopyFS(root, os.DirFS(live.root))
	}
}

// killPublished runs in, and returns the Workspace as a program killed just after publishing
// sent/ leaves it. The approved attempt is in verify; the other is still prepared.
func killPublished(t *testing.T, approved bool, in SubmissionRequest) (s *Store, folder string, again SubmissionRequest) {
	t.Helper()
	live, folder := submissionBench(t)
	packet := preparePacket(t, live, folder)
	revision := reviewedForm(t, live, folder)
	if approved {
		if _, err := live.BrowserSubmission(folder, approval(packet.Attempt, revision)); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(t.TempDir(), "killed")
	live.files = steppedFiles{before: killedAtPublish(live, folder, root)}
	in.Attempt = packet.Attempt
	if _, err := live.BrowserSubmission(folder, in); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	folder = filepath.Join(root, live.relativePath(folder))
	if a, err := s.Rescan(folder); err != nil || !a.Unsent() || !a.HasSent {
		t.Fatalf("not interrupted after publishing: %s, %v", a.Status, err)
	}
	// The attempt finishes by itself, so the Owner is not told to look at its sent/.
	if notes := strings.Join(s.PrivacyNotes(), " "); strings.Contains(notes, "/"+sentDir) {
		t.Errorf("notes on opening = %s", notes)
	}
	return s, folder, in
}

// sent/ is the only copy left when the staged files are gone, so nothing may remove it, and
// a backup that could not finish the attempt is refused.
func TestSentIsKeptWhenTheStagedFilesAreGone(t *testing.T) {
	t.Parallel()
	s, folder, in := killPublished(t, false, ownerSent("", AttachedResume, AttachedCoverLetter))
	if err := os.RemoveAll(filepath.Join(folder, submissionPrefix+in.Attempt)); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(filepath.Join(t.TempDir(), "backup")); err == nil {
		t.Error("backed up an owner_submitted attempt with no staged files")
	}
	for _, request := range []SubmissionRequest{in, {Action: submissionCancel, Attempt: in.Attempt}} {
		if _, err := s.BrowserSubmission(folder, request); err == nil {
			t.Errorf("%s succeeded with no staged files", request.Action)
		}
		for _, name := range []string{"out/Resume.pdf", "out/Cover Letter.pdf", sentManifest} {
			if _, err := os.Stat(filepath.Join(folder, sentDir, name)); err != nil {
				t.Fatalf("%s removed sent/%s: %v", request.Action, name, err)
			}
		}
	}
}

func confirmWith(receipt string) SubmissionRequest {
	return SubmissionRequest{Action: submissionConfirm, Confirmed: true, Receipt: receipt}
}

func readSentManifest(t *testing.T, folder string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, sentDir, sentManifest))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A published manifest is what the attempt records, whatever the retry leaves out.
func TestConfirmRetryKeepsThePublishedManifest(t *testing.T) {
	t.Parallel()
	s, folder, in := killPublished(t, true, confirmWith("SIM-42"))
	was := readSentManifest(t, folder)
	if !strings.Contains(was, "SIM-42") {
		t.Fatalf("manifest = %s", was)
	}
	in.Receipt = "SIM-43"
	if _, err := s.BrowserSubmission(folder, in); !errors.Is(err, ErrSubmission) {
		t.Errorf("another receipt = %v, want ErrSubmission", err)
	}
	in.Receipt = ""
	if _, err := s.BrowserSubmission(folder, in); err != nil {
		t.Fatal(err)
	}
	wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
	if got := readSentManifest(t, folder); got != was {
		t.Errorf("manifest = %s, want %s", got, was)
	}
}

// An error after publishing, unlike a kill, runs the clean-up. It must not lose the receipt.
func TestConfirmKeepsThePublishedManifestAfterAnError(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, reviewedForm(t, s, folder))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER refuse BEFORE DELETE ON browser_submissions BEGIN SELECT RAISE(ABORT,'refused'); END"); err != nil {
		t.Fatal(err)
	}
	in := confirmWith("SIM-42")
	in.Attempt = packet.Attempt
	if _, err := s.BrowserSubmission(folder, in); err == nil {
		t.Fatal("recorded despite the trigger")
	}
	if _, err := s.db.Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	in.Receipt = ""
	if _, err := s.BrowserSubmission(folder, in); err != nil {
		t.Fatal(err)
	}
	wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
	if got := readSentManifest(t, folder); !strings.Contains(got, "SIM-42") {
		t.Errorf("manifest = %s", got)
	}
}

// A damaged sent/ is made again from the staged files, still with the receipt, and is itself kept.
func TestConfirmRetryRepairsADamagedCopy(t *testing.T) {
	t.Parallel()
	s, folder, in := killPublished(t, true, confirmWith("SIM-42"))
	sent := filepath.Join(folder, sentDir, outDir, "Resume.pdf")
	if err := os.WriteFile(sent, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	in.Receipt = ""
	if _, err := s.BrowserSubmission(folder, in); err != nil {
		t.Fatal(err)
	}
	wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
	data, err := os.ReadFile(sent)
	if err != nil || string(data) == "damaged" || !strings.Contains(readSentManifest(t, folder), "SIM-42") {
		t.Errorf("sent resume %q, %v; manifest %s", data, err, readSentManifest(t, folder))
	}
	kept, err := filepath.Glob(filepath.Join(folder, sentUnfinishedPrefix+"*", outDir, "Resume.pdf"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("damaged copies kept = %v, %v", kept, err)
	}
	if data, err := os.ReadFile(kept[0]); err != nil || string(data) != "damaged" {
		t.Errorf("kept copy = %q, %v", data, err)
	}
}

// The Owner may correct which files were received. That does not drop their receipt.
func TestOwnerSubmittedRetryKeepsTheReceipt(t *testing.T) {
	t.Parallel()
	first := ownerSent("", AttachedResume)
	first.Receipt = "SIM-42"
	s, folder, in := killPublished(t, false, first)
	if _, err := s.BrowserSubmission(folder, ownerSent(in.Attempt, AttachedResume, AttachedCoverLetter)); err != nil {
		t.Fatal(err)
	}
	wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
	if got := readSentManifest(t, folder); !strings.Contains(got, "SIM-42") {
		t.Errorf("manifest = %s", got)
	}
}

// Whichever step of making sent/ again fails or is killed, the next retry still has the
// receipt.
func TestReplacingSentNeverLosesTheReceipt(t *testing.T) {
	t.Parallel()
	owner := ownerSent("", AttachedResume)
	owner.Receipt = "SIM-42"
	for name, first := range map[string]SubmissionRequest{"confirm": confirmWith("SIM-42"), "owner_submitted": owner} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for fail := 1; ; fail++ {
				s, folder, in := killPublished(t, name == submissionConfirm, first)
				if err := os.WriteFile(filepath.Join(folder, sentDir, outDir, "Resume.pdf"), []byte("damaged"), 0o600); err != nil {
					t.Fatal(err)
				}
				in.Receipt = ""
				killed, n, step := filepath.Join(t.TempDir(), "killed"), 0, ""
				s.files = steppedFiles{before: func(op, path string) error {
					if n++; n != fail {
						return nil
					}
					step = op + " " + filepath.Base(path)
					return errors.Join(errors.New("no space left on device"), os.CopyFS(killed, os.DirFS(s.root)))
				}}
				_, _ = s.BrowserSubmission(folder, in)
				s.files = nil
				if n < fail {
					if fail == 1 {
						t.Fatal("no step ran")
					}
					return
				}
				again, err := OpenWorkspace(killed)
				if err != nil {
					t.Fatalf("killed before %q: %v", step, err)
				}
				for how, w := range map[string]*Store{"failed": s, "killed": again} {
					at := filepath.Join(w.root, s.relativePath(folder))
					a, err := w.Rescan(at)
					if err != nil {
						t.Fatal(err)
					}
					if a.Unsent() {
						if _, err := w.BrowserSubmission(at, in); err != nil {
							t.Errorf("%s at %q: retry: %v", how, step, err)
							continue
						}
					}
					if got := readSentManifest(t, at); !strings.Contains(got, "SIM-42") {
						t.Errorf("%s at %q: the receipt is lost", how, step)
					}
				}
				_ = again.Close()
			}
		})
	}
}
