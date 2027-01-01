package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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

// keptAside is the text of the one name in a sent.unfinished-* folder.
func keptAside(t *testing.T, folder, name string) string {
	t.Helper()
	kept, err := filepath.Glob(filepath.Join(folder, sentUnfinishedPrefix+"*", filepath.FromSlash(name)))
	if err != nil || len(kept) != 1 {
		t.Fatalf("copies of %s set aside = %v, %v; want one", name, kept, err)
	}
	data, err := os.ReadFile(kept[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// wantTold checks that got, a later status and the Application all name the folder set aside.
func wantTold(t *testing.T, s *Store, folder string, got Submission) {
	t.Helper()
	kept, err := filepath.Glob(filepath.Join(folder, sentUnfinishedPrefix+"*"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("folders set aside = %v, %v; want one", kept, err)
	}
	later, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "status"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Rescan(folder)
	if err != nil {
		t.Fatal(err)
	}
	for who, name := range map[string]string{"the call": got.SetAside, "status": later.SetAside, "the Application": a.SentSetAside} {
		if name != filepath.Base(kept[0]) {
			t.Errorf("%s names %q as set aside, want %s", who, name, filepath.Base(kept[0]))
		}
	}
}

// An unchanged sent/ is only a copy of the staged files, so making it again keeps none of it.
func TestAnUnchangedSentIsNotKept(t *testing.T) {
	t.Parallel()
	s, folder, in := killPublished(t, false, ownerSent("", AttachedResume))
	got, err := s.BrowserSubmission(folder, ownerSent(in.Attempt, AttachedResume, AttachedCoverLetter))
	if err != nil || got.SetAside != "" {
		t.Fatalf("owner_submitted = %+v, %v", got, err)
	}
	wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
	if kept, err := filepath.Glob(filepath.Join(folder, "sent.*")); err != nil || len(kept) != 0 {
		t.Errorf("left beside sent/: %v, %v", kept, err)
	}
}

// Two copies changed on one day are both kept.
func TestEveryChangedSentIsKept(t *testing.T) {
	t.Parallel()
	s, folder, in := killPublished(t, false, ownerSent("", AttachedResume))
	earlier := filepath.Join(folder, sentUnfinishedPrefix+time.Now().Format(time.DateOnly))
	if err := os.Mkdir(earlier, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, sentDir, "note.md"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.BrowserSubmission(folder, SubmissionRequest{Action: submissionCancel, Attempt: in.Attempt})
	if err != nil {
		t.Fatal(err)
	}
	if data := keptAside(t, folder, "note.md"); data != "mine" {
		t.Errorf("kept note = %q", data)
	}
	if want := filepath.Base(earlier) + ", " + filepath.Base(earlier) + "-2"; got.SetAside != want {
		t.Errorf("set aside = %q, want %q", got.SetAside, want)
	}
}

// interruptedSubmissions are the requests that publish sent/.
func interruptedSubmissions() map[string]SubmissionRequest {
	return map[string]SubmissionRequest{
		submissionConfirm: confirmWith("SIM-42"),
		ownerSubmitted:    ownerSent("", AttachedResume, AttachedCoverLetter),
	}
}

// A form record edited to the same length is still an edited copy: it is kept, and never recorded.
func TestAnEditedFormRecordOfTheSameSizeIsKept(t *testing.T) {
	t.Parallel()
	for name, first := range interruptedSubmissions() {
		for _, finish := range []string{name, submissionCancel} {
			if name == submissionConfirm && finish == submissionCancel {
				continue // an approved attempt cannot be cancelled
			}
			t.Run(name+" then "+finish, func(t *testing.T) {
				t.Parallel()
				s, folder, in := killPublished(t, name == submissionConfirm, first)
				path := filepath.Join(folder, sentDir, formRecordFile)
				was, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				edited := strings.Replace(string(was), "Form record", "Form edited", 1)
				if len(edited) != len(was) || edited == string(was) {
					t.Fatalf("not a same-size edit: %s", edited)
				}
				if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
					t.Fatal(err)
				}
				if finish == submissionCancel {
					in = SubmissionRequest{Action: submissionCancel, Attempt: in.Attempt}
				}
				got, err := s.BrowserSubmission(folder, in)
				if err != nil {
					t.Fatal(err)
				}
				if got := keptAside(t, folder, formRecordFile); got != edited {
					t.Errorf("kept form record = %s", got)
				}
				wantTold(t, s, folder, got)
				if finish == submissionCancel {
					return
				}
				wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
				if now, err := os.ReadFile(path); err != nil || string(now) != string(was) {
					t.Errorf("sent form record = %s, %v", now, err)
				}
			})
		}
	}
}

// A file added to a published sent/ was not sent: it is kept aside, and never recorded.
func TestAFileAddedToAnInterruptedSentIsNotRecorded(t *testing.T) {
	t.Parallel()
	for name, first := range interruptedSubmissions() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder, in := killPublished(t, name == submissionConfirm, first)
			const added = "out/Other Resume.pdf"
			if err := os.WriteFile(filepath.Join(folder, sentDir, filepath.FromSlash(added)), []byte("added"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := s.BrowserSubmission(folder, in)
			if err != nil {
				t.Fatal(err)
			}
			wantTold(t, s, folder, got)
			wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
			wantOnlyListedRecorded(t, s, folder)
			if got := keptAside(t, folder, added); got != "added" {
				t.Errorf("kept file = %q", got)
			}
		})
	}
}

// Whatever is in sent/ when the Application becomes Applied, only what its manifest lists is recorded.
func TestOnlyListedFilesAreRecordedAsSubmitted(t *testing.T) {
	t.Parallel()
	s, folder, in := killPublished(t, true, confirmWith("SIM-42"))
	added := filepath.Join(folder, sentDir, outDir, "Other Resume.pdf")
	if err := os.WriteFile(added, []byte("added"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.recordAttemptApplied(folder, in.Attempt, time.Now()); err != nil {
		t.Fatal(err)
	}
	wantOnlyListedRecorded(t, s, folder)
	if _, err := os.Stat(added); err != nil {
		t.Error(err)
	}
}

// With the staged files gone, an edited sent/ cannot be made again: nothing is recorded or removed.
func TestAnEditedFormRecordIsRefusedWithoutTheStagedFiles(t *testing.T) {
	t.Parallel()
	s, folder, in := killPublished(t, true, confirmWith("SIM-42"))
	if err := os.RemoveAll(filepath.Join(folder, submissionPrefix+in.Attempt)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, sentDir, formRecordFile)
	was, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(was), "Form record", "Form edited", 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, in); !errors.Is(err, ErrSubmission) {
		t.Errorf("confirm = %v, want ErrSubmission", err)
	}
	if now, err := os.ReadFile(path); err != nil || string(now) != edited {
		t.Errorf("form record = %s, %v", now, err)
	}
	if err := os.WriteFile(path, was, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, in); err != nil {
		t.Errorf("confirm once put back = %v", err)
	}
}

func wantOnlyListedRecorded(t *testing.T, s *Store, folder string) {
	t.Helper()
	entries, err := manifestEntries([]byte(readSentManifest(t, folder)))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{sentManifest}
	for _, e := range entries {
		want = append(want, e["path"])
	}
	rows, err := s.db.Query("SELECT path FROM application_sent_files WHERE instr(path,?)=1", s.relativePath(folder)+"/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.TrimPrefix(path, s.relativePath(filepath.Join(folder, sentDir))+"/"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if slices.Sort(want); !slices.Equal(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
}

// A manifest that was changed is as much an edit as any other: the copy is kept, and the attempt
// goes on from the staged files, with the receipt first given.
func TestAChangedManifestDoesNotBlockTheAttempt(t *testing.T) {
	t.Parallel()
	const receipt = "SIM-42"
	for name, change := range map[string]func(path string) error{
		"edited": func(path string) error {
			was, err := os.ReadFile(path)
			return errors.Join(err, os.WriteFile(path, append(was, '\n'), 0o600))
		},
		"removed": os.Remove,
	} {
		for _, finish := range []string{submissionConfirm, ownerSubmitted, submissionCancel} {
			t.Run(name+" then "+finish, func(t *testing.T) {
				t.Parallel()
				first := confirmWith(receipt)
				if finish != submissionConfirm {
					first = ownerSent("", AttachedResume, AttachedCoverLetter)
					first.Receipt = receipt
				}
				s, folder, in := killPublished(t, finish == submissionConfirm, first)
				was := readSentManifest(t, folder)
				if err := change(filepath.Join(folder, sentDir, sentManifest)); err != nil {
					t.Fatal(err)
				}
				if finish == submissionCancel {
					in = SubmissionRequest{Action: submissionCancel, Attempt: in.Attempt}
				} else {
					in.Receipt = ""
				}
				if finish == submissionConfirm {
					other := in
					other.Receipt = "SIM-43"
					if _, err := s.BrowserSubmission(folder, other); !errors.Is(err, ErrSubmission) {
						t.Errorf("another receipt = %v, want ErrSubmission", err)
					}
				}
				got, err := s.BrowserSubmission(folder, in)
				if err != nil {
					t.Fatal(err)
				}
				wantTold(t, s, folder, got)
				if name == "edited" {
					if kept := keptAside(t, folder, sentManifest); kept != was+"\n" {
						t.Errorf("kept manifest = %s", kept)
					}
				}
				if finish == submissionCancel {
					return
				}
				wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
				if now := readSentManifest(t, folder); now != was {
					t.Errorf("manifest = %s, want %s", now, was)
				}
			})
		}
	}
}

// With the staged files gone too, a sent/ with a changed manifest is the only copy: it is left.
func TestAChangedManifestIsRefusedWithoutTheStagedFiles(t *testing.T) {
	t.Parallel()
	for name, first := range interruptedSubmissions() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder, in := killPublished(t, name == submissionConfirm, first)
			if err := os.RemoveAll(filepath.Join(folder, submissionPrefix+in.Attempt)); err != nil {
				t.Fatal(err)
			}
			edited := readSentManifest(t, folder) + "\n"
			if err := os.WriteFile(filepath.Join(folder, sentDir, sentManifest), []byte(edited), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.BrowserSubmission(folder, in); err == nil {
				t.Error("recorded with no staged files")
			}
			if now := readSentManifest(t, folder); now != edited {
				t.Errorf("manifest = %s", now)
			}
		})
	}
}

// Making sent/ again does not change when it says the Application was sent.
func TestARemadeSentKeepsItsTime(t *testing.T) {
	t.Parallel()
	for name, first := range interruptedSubmissions() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder, in := killPublished(t, name == submissionConfirm, first)
			// As if the interruption was long ago.
			lines := strings.SplitAfter(readSentManifest(t, folder), "\n")
			i := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "at: ") })
			lines[i] = "at: 2026-01-02T03:04:05Z\n"
			was := strings.Join(lines, "")
			for _, dir := range []string{sentDir, submissionPrefix + in.Attempt} {
				if err := os.WriteFile(filepath.Join(folder, dir, sentManifest), []byte(was), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec("UPDATE browser_submissions SET manifest=?", sumDocument([]byte(was))); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, sentDir, ".DS_Store"), []byte("finder"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := s.BrowserSubmission(folder, in)
			if err != nil {
				t.Fatal(err)
			}
			wantTold(t, s, folder, got)
			wantSent(t, s, folder, AttachedResume, AttachedCoverLetter)
			if now := readSentManifest(t, folder); now != was {
				t.Errorf("manifest = %s, want %s", now, was)
			}
		})
	}
}

// Whichever step of the retry is killed, a changed manifest still does not block the next one,
// also when the retry corrects which files were received.
func TestAChangedManifestSurvivesAnInterruptedRetry(t *testing.T) {
	t.Parallel()
	for fail := 1; ; fail++ {
		s, folder, in := killPublished(t, false, ownerSent("", AttachedResume))
		edited := readSentManifest(t, folder) + "\n"
		if err := os.WriteFile(filepath.Join(folder, sentDir, sentManifest), []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		in.Sent = []string{AttachedResume, AttachedCoverLetter}
		killed, n, step := filepath.Join(t.TempDir(), "killed"), 0, ""
		s.files = steppedFiles{before: func(op, path string) error {
			if n++; n != fail {
				return nil
			}
			step = op + " " + filepath.Base(path)
			return os.CopyFS(killed, os.DirFS(s.root))
		}}
		if _, err := s.BrowserSubmission(folder, in); err != nil {
			t.Fatal(err)
		}
		if n < fail {
			return
		}
		again, err := OpenWorkspace(killed)
		if err != nil {
			t.Fatalf("killed before %q: %v", step, err)
		}
		at := filepath.Join(killed, s.relativePath(folder))
		if _, err := again.BrowserSubmission(at, in); err != nil {
			t.Errorf("killed before %q: %v", step, err)
		} else {
			if got := keptAside(t, at, sentManifest); got != edited {
				t.Errorf("killed before %q: kept manifest = %s", step, got)
			}
			wantSent(t, again, at, AttachedResume, AttachedCoverLetter)
		}
		_ = again.Close()
	}
}
