package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ownerSent is an owner_submitted request that names the files the employer received.
func ownerSent(attempt string, sent ...string) SubmissionRequest {
	return SubmissionRequest{Action: "owner_submitted", Attempt: attempt, Confirmed: true, Sent: sent}
}

func preparePacket(t *testing.T, s *Store, folder string) Submission {
	t.Helper()
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	return packet
}

// wantSent checks folder is Applied once, with no attempt left, and that sent/ holds just
// the PDFs of documents.
func wantSent(t *testing.T, s *Store, folder string, documents ...string) {
	t.Helper()
	a, err := s.Rescan(folder)
	if err != nil {
		t.Fatal(err)
	}
	applied := 0
	for _, entry := range a.StatusLog {
		if entry.Status == StatusApplied {
			applied++
		}
	}
	if a.Status != StatusApplied || applied != 1 || a.SubmissionState != "" {
		t.Errorf("Status %s, %d Applied entries, submission %q", a.Status, applied, a.SubmissionState)
	}
	for _, document := range attachedDocuments {
		pdfs, err := s.PDFs(folder, document, PDFSent)
		if err != nil {
			t.Fatal(err)
		}
		if want := slices.Contains(documents, document); want != (len(pdfs) == 1) {
			t.Errorf("%d %s PDFs saved as sent, want one: %v", len(pdfs), document, want)
		}
	}
	files, err := os.ReadDir(filepath.Join(folder, sentDir, outDir))
	if err != nil || len(files) != len(documents) {
		t.Errorf("sent/out holds %v, %v", files, err)
	}
	if left, _ := filepath.Glob(filepath.Join(folder, submissionPrefix+"*")); len(left) != 0 {
		t.Errorf("staged files remain: %v", left)
	}
}

// wantPrepared checks that nothing records folder as sent and its attempt is still there.
func wantPrepared(t *testing.T, s *Store, folder, attempt string) {
	t.Helper()
	got, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "status"})
	if err != nil || got.State != SubmissionPrepared || got.Attempt != attempt {
		t.Errorf("status = %+v, %v; want the prepared attempt", got, err)
	}
	a, err := s.Rescan(folder)
	if err != nil || !a.Unsent() || a.HasSent {
		t.Errorf("recorded as sent: %s, sent/ %v, %v", a.Status, a.HasSent, err)
	}
}

func TestOwnerSubmittedSavesOnlyWhatWasSent(t *testing.T) {
	t.Parallel()
	for name, sent := range map[string][]string{
		"resume": {AttachedResume}, "letter": {AttachedCoverLetter}, "both": {AttachedCoverLetter, AttachedResume},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder := submissionBench(t)
			packet := preparePacket(t, s, folder)
			// What the Owner sent is the staged file, whatever is built since.
			if err := os.WriteFile(filepath.Join(folder, outDir, "Resume.pdf"), []byte("%PDF-1.7\nlater\n%%EOF"), 0600); err != nil {
				t.Fatal(err)
			}
			in := ownerSent(packet.Attempt, sent...)
			in.Receipt = "SIM-42"
			got, err := s.BrowserSubmission(folder, in)
			if err != nil || got.State != "applied" {
				t.Fatalf("owner_submitted = %+v, %v", got, err)
			}
			wantSent(t, s, folder, sent...)
			manifest, err := s.ReadText(folder, sentDir+"/"+sentManifest)
			if err != nil || !strings.Contains(string(manifest), `application_id: "SIM-42"`) {
				t.Errorf("manifest %s, %v", manifest, err)
			}
			if pdfs, err := s.PDFs(folder, AttachedResume, PDFSent); err != nil || len(pdfs) == 1 && strings.Contains(string(pdfs[0].Data), "later") {
				t.Errorf("sent the later build, %v", err)
			}

			// A client that lost the answer may ask again, but not for another record.
			if got, err := s.BrowserSubmission(folder, in); err != nil || got.State != "applied" {
				t.Errorf("repeat = %+v, %v", got, err)
			}
			other := in
			other.Receipt = "SIM-43"
			if _, err := s.BrowserSubmission(folder, other); !errors.Is(err, ErrSubmission) {
				t.Errorf("repeat with another receipt = %v", err)
			}
			other = in
			other.Sent = []string{AttachedResume}
			if name == "resume" {
				other.Sent = []string{AttachedResume, AttachedCoverLetter}
			}
			if _, err := s.BrowserSubmission(folder, other); !errors.Is(err, ErrSubmission) {
				t.Errorf("repeat with other files = %v", err)
			}
			wantSent(t, s, folder, sent...)
		})
	}
}

func TestOwnerSubmittedRefusals(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	refused := func(why string, in SubmissionRequest) {
		t.Helper()
		if _, err := s.BrowserSubmission(folder, in); !errors.Is(err, ErrSubmission) {
			t.Errorf("%s: %v, want ErrSubmission", why, err)
		}
	}
	refused("nothing prepared", ownerSent("none", AttachedResume))
	packet := preparePacket(t, s, folder)
	unconfirmed := ownerSent(packet.Attempt, AttachedResume)
	unconfirmed.Confirmed = false
	refused("unconfirmed", unconfirmed)
	refused("no files", ownerSent(packet.Attempt))
	refused("unknown file", ownerSent(packet.Attempt, AttachedResume, "portfolio"))
	refused("another attempt", ownerSent(packet.Attempt+"x", AttachedResume))
	twoLines := ownerSent(packet.Attempt, AttachedResume)
	twoLines.Receipt = "a\nb"
	refused("receipt on two lines", twoLines)
	refused("sent with approve", SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: reviewedForm(t, s, folder), Sent: []string{AttachedResume}})
	wantPrepared(t, s, folder, packet.Attempt)

	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)}); err != nil {
		t.Fatal(err)
	}
	refused("an attempt to verify", ownerSent(packet.Attempt, AttachedResume))
}

func TestOwnerSubmittedRefusesALetterNotPrepared(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	if _, err := s.db.Exec("UPDATE applications SET resume_only=1,cover_letter_requirement='omitted' WHERE folder=?", s.relativePath(folder)); err != nil {
		t.Fatal(err)
	}
	packet := preparePacket(t, s, folder)
	if packet.Letter != "" {
		t.Fatal("staged a letter")
	}
	if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume, AttachedCoverLetter)); !errors.Is(err, ErrSubmission) {
		t.Fatalf("owner_submitted = %v, want ErrSubmission", err)
	}
	wantPrepared(t, s, folder, packet.Attempt)
}

// steppedFiles calls before ahead of each change to the disk, which its error stops.
type steppedFiles struct {
	osFiles
	before func(op, path string) error
}

func (f steppedFiles) CreateTemp(dir, pattern string) (AtomicFile, error) {
	if err := f.before("create", dir); err != nil {
		return nil, err
	}
	return f.osFiles.CreateTemp(dir, pattern)
}

func (f steppedFiles) Rename(from, to string) error {
	if err := f.before("rename", to); err != nil {
		return err
	}
	return f.osFiles.Rename(from, to)
}

func (f steppedFiles) Mkdir(path string, mode os.FileMode) error {
	if err := f.before("mkdir", path); err != nil {
		return err
	}
	return f.osFiles.Mkdir(path, mode)
}

func (f steppedFiles) RemoveAll(path string) error {
	if err := f.before("remove", path); err != nil {
		return err
	}
	return f.osFiles.RemoveAll(path)
}

func (f steppedFiles) SyncDir(path string) error {
	if err := f.before("sync", path); err != nil {
		return err
	}
	return f.osFiles.SyncDir(path)
}

// A program killed at any step leaves a Workspace that opens, backs up and finishes the
// record when the call is repeated, even with another choice of files.
func TestOwnerSubmittedKilledAtAnyStep(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	rel := s.relativePath(folder)
	packet := preparePacket(t, s, folder)
	reviewedForm(t, s, folder)
	kills := t.TempDir()
	var steps []string
	s.files = steppedFiles{before: func(op, path string) error {
		steps = append(steps, op+" "+filepath.Base(path))
		return os.CopyFS(filepath.Join(kills, strconv.Itoa(len(steps)-1)), os.DirFS(s.root))
	}}
	if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); err != nil {
		t.Fatal(err)
	}
	wantSent(t, s, folder, AttachedResume)

	published, applied := false, false
	for i, step := range steps {
		root := filepath.Join(kills, strconv.Itoa(i))
		folder := filepath.Join(root, rel)
		s, err := OpenWorkspace(root)
		if err != nil {
			t.Fatalf("killed before %q: %v", step, err)
		}
		if err := s.Backup(filepath.Join(t.TempDir(), "backup")); err != nil {
			t.Errorf("killed before %q: backup: %v", step, err)
		}
		a, err := s.Rescan(folder)
		if err != nil {
			t.Fatal(err)
		}
		sent := []string{AttachedResume}
		if a.Unsent() {
			sent = append(sent, AttachedCoverLetter)
			published = published || a.HasSent
			// Only a kill before the block's first write leaves nothing to know it by.
			if i > 0 {
				wantNoApproval(t, s, folder, packet.Attempt)
			}
		} else {
			applied = true
		}
		if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, sent...)); err != nil {
			t.Errorf("killed before %q: repeat: %v", step, err)
		}
		wantSent(t, s, folder, sent...)
		if t.Failed() {
			t.Fatalf("killed before %q", step)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if !published || !applied {
		t.Errorf("steps %q miss a kill after publishing (%v) or after Applied (%v)", steps, published, applied)
	}
}

// An error at any step changes nothing, and the same call then succeeds.
func TestOwnerSubmittedFailsWhole(t *testing.T) {
	t.Parallel()
	broken := errors.New("disk failed")
	for fail := 0; ; fail++ {
		s, folder := submissionBench(t)
		packet := preparePacket(t, s, folder)
		reviewedForm(t, s, folder)
		n := 0
		s.files = steppedFiles{before: func(string, string) error {
			n++
			if n == fail+1 {
				return broken
			}
			return nil
		}}
		_, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume))
		s.files = nil
		if n <= fail {
			if fail == 0 {
				t.Fatal("no step ran")
			}
			return
		}
		if err != nil {
			wantPrepared(t, s, folder, packet.Attempt)
			wantNoApproval(t, s, folder, packet.Attempt)
			if left, _ := filepath.Glob(filepath.Join(folder, sentStagingPrefix+"*")); len(left) != 0 {
				t.Errorf("step %d left %v", fail, left)
			}
		}
		if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); err != nil {
			t.Fatalf("step %d: repeat: %v", fail, err)
		}
		wantSent(t, s, folder, AttachedResume)
	}
}

func TestOwnerSubmittedUndoneWhenTheRecordFails(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	if _, err := s.db.Exec("CREATE TRIGGER refuse BEFORE DELETE ON browser_submissions BEGIN SELECT RAISE(ABORT,'refused'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); err == nil {
		t.Fatal("recorded despite the trigger")
	}
	wantPrepared(t, s, folder, packet.Attempt)
	if _, err := s.db.Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "cancel", Attempt: packet.Attempt}); err != nil {
		t.Fatalf("cancel afterwards: %v", err)
	}
}

// A sent/ that appears beside an interrupted record is not ours to replace.
func TestOwnerSubmittedKeepsAnotherSentFolder(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	if _, err := s.db.Exec("UPDATE browser_submissions SET manifest=?", sumDocument([]byte("ours"))); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(folder, sentDir, sentManifest)
	if err := os.Mkdir(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); !errors.Is(err, ErrSubmission) {
		t.Fatalf("owner_submitted = %v, want ErrSubmission", err)
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "theirs" {
		t.Errorf("the other sent/ changed: %q, %v", data, err)
	}
}

// wantNoApproval checks that a form the Owner said they sent cannot be submitted again.
func wantNoApproval(t *testing.T, s *Store, folder, attempt string) {
	t.Helper()
	approve := SubmissionRequest{Action: "approve", Attempt: attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)}
	if got, err := s.BrowserSubmission(folder, approve); !errors.Is(err, ErrSubmission) {
		t.Errorf("approve = %+v, %v; want ErrSubmission", got, err)
	}
}

// interruptPublished leaves folder as a program killed just after publishing sent/ does.
func interruptPublished(t *testing.T) (s *Store, folder, attempt string) {
	t.Helper()
	live, folder := submissionBench(t)
	packet := preparePacket(t, live, folder)
	reviewedForm(t, live, folder)
	root := filepath.Join(t.TempDir(), "killed")
	live.files = steppedFiles{before: killedAtPublish(live, folder, root)}
	if _, err := live.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); err != nil {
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
	return s, folder, packet.Attempt
}

// However often recovery itself fails, approve never grants a second click.
func TestOwnerSubmittedBlocksApprovalThroughRecovery(t *testing.T) {
	t.Parallel()
	for fail := 1; ; fail++ {
		s, folder, attempt := interruptPublished(t)
		n := 0
		s.files = steppedFiles{before: func(string, string) error {
			if n++; n == fail {
				return errors.New("disk failed")
			}
			return nil
		}}
		_, _ = s.BrowserSubmission(folder, ownerSent(attempt, AttachedResume))
		s.files = nil
		if n < fail {
			return
		}
		wantNoApproval(t, s, folder, attempt)
		if _, err := s.BrowserSubmission(folder, ownerSent(attempt, AttachedResume)); err != nil {
			t.Fatalf("step %d: repeat: %v", fail, err)
		}
		wantSent(t, s, folder, AttachedResume)
	}
}

// Only the attempt that made sent/, with the receipt it saved, is told it is applied.
func TestOwnerSubmittedRepeatIsBoundToItsAttempt(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	in := ownerSent(packet.Attempt, AttachedResume)
	in.Receipt = "SIM-42"
	if _, err := s.BrowserSubmission(folder, in); err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []string{packet.Attempt, "UNRELATED"} {
		if err := os.MkdirAll(filepath.Join(folder, submissionPrefix+attempt), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	unrelated, noReceipt := in, in
	unrelated.Attempt, noReceipt.Receipt = "UNRELATED", ""
	for why, other := range map[string]SubmissionRequest{"another attempt": unrelated, "no receipt": noReceipt} {
		if got, err := s.BrowserSubmission(folder, other); !errors.Is(err, ErrSubmission) {
			t.Errorf("%s = %+v, %v; want ErrSubmission", why, got, err)
		}
		if _, err := os.Stat(filepath.Join(folder, submissionPrefix+other.Attempt)); err != nil {
			t.Errorf("%s removed the staged folder: %v", why, err)
		}
	}
	if got, err := s.BrowserSubmission(folder, in); err != nil || got.State != "applied" {
		t.Errorf("repeat = %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(folder, submissionPrefix+"UNRELATED")); err != nil {
		t.Errorf("the repeat removed another attempt's folder: %v", err)
	}
}

// A backup of an interrupted record needs both its published manifest and staged PDFs whole.
func TestBackupChecksAnInterruptedOwnerSubmission(t *testing.T) {
	t.Parallel()
	s, folder, attempt := interruptPublished(t)
	backup := func() error { return s.Backup(filepath.Join(t.TempDir(), "backup")) }
	if err := backup(); err != nil {
		t.Fatal(err)
	}
	staged, err := filepath.Glob(filepath.Join(folder, submissionPrefix+attempt, outDir, "*.pdf"))
	if err != nil || len(staged) != 2 {
		t.Fatalf("staged %v, %v", staged, err)
	}
	for _, path := range append(staged, filepath.Join(folder, sentDir, sentManifest)) {
		whole, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := backup(); err == nil {
			t.Errorf("backed up a damaged %s", filepath.Base(path))
		}
		if err := os.WriteFile(path, whole, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The block on approve does not hang on the database taking the first write.
func TestOwnerSubmittedBlocksApprovalWhenTheDatabaseFails(t *testing.T) {
	t.Parallel()
	for name, finish := range map[string]func(attempt string) SubmissionRequest{
		"repeat": func(attempt string) SubmissionRequest { return ownerSent(attempt, AttachedResume) },
		"cancel": func(attempt string) SubmissionRequest { return SubmissionRequest{Action: "cancel", Attempt: attempt} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder := submissionBench(t)
			packet := preparePacket(t, s, folder)
			reviewedForm(t, s, folder)
			if _, err := s.db.Exec("CREATE TRIGGER refuse BEFORE UPDATE ON browser_submissions BEGIN SELECT RAISE(ABORT,'refused'); END"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); err == nil {
				t.Fatal("recorded despite the trigger")
			}
			if _, err := s.db.Exec("DROP TRIGGER refuse"); err != nil {
				t.Fatal(err)
			}
			wantPrepared(t, s, folder, packet.Attempt)
			wantNoApproval(t, s, folder, packet.Attempt)

			root := filepath.Join(t.TempDir(), "backup")
			if err := s.Backup(root); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(root, s.relativePath(folder), submissionPrefix+packet.Attempt, ownerSubmittedMark)); err != nil {
				t.Errorf("the backup lost the block: %v", err)
			}
			if _, err := s.BrowserSubmission(folder, finish(packet.Attempt)); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if left, _ := filepath.Glob(filepath.Join(folder, submissionPrefix+"*")); len(left) != 0 {
				t.Errorf("staged files remain: %v", left)
			}
		})
	}
}

// The block comes before the staged PDFs are read, which may fail too.
func TestOwnerSubmittedBlocksApprovalWhenStagedFilesFail(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	reviewedForm(t, s, folder)
	whole, err := os.ReadFile(packet.Letter)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(packet.Letter, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); err == nil {
		t.Fatal("recorded a damaged packet")
	}
	if err := os.WriteFile(packet.Letter, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	wantNoApproval(t, s, folder, packet.Attempt)
}

func TestSentIsRefusedWithAnyOtherAction(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	refused := func(when, attempt string, actions ...string) {
		t.Helper()
		for _, action := range actions {
			in := SubmissionRequest{Action: action, Attempt: attempt, Approved: true, Confirmed: true, Sent: []string{AttachedResume}}
			if _, err := s.BrowserSubmission(folder, in); !errors.Is(err, ErrSubmission) {
				t.Errorf("%s: %s with sent = %v, want ErrSubmission", when, action, err)
			}
		}
	}
	refused("idle", "", "status", "prepare")
	packet := preparePacket(t, s, folder)
	refused("prepared", packet.Attempt, "status", "approve", "cancel")
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)}); err != nil {
		t.Fatal(err)
	}
	refused("verify", packet.Attempt, "status", "confirm", "not_received")
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "confirm", Attempt: packet.Attempt, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	refused("applied", packet.Attempt, "status", "confirm")
}

// While the disk has not confirmed the record of Applied, a power cut may bring the attempt
// back, so the staged PDFs it needs stay. Repeating the call then removes them.
func TestStagedFilesStayWhileTheRecordIsUnconfirmed(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	s.files = steppedFiles{before: func(op, path string) error {
		if op != "sync" || path != filepath.Clean(s.root) {
			return nil
		}
		a, err := s.Rescan(folder)
		if err == nil && a.Status == StatusApplied {
			err = errors.New("disk failed")
		}
		return err
	}}
	in := ownerSent(packet.Attempt, AttachedResume)
	if got, err := s.BrowserSubmission(folder, in); err != nil || got.State != submissionApplied {
		t.Fatalf("owner_submitted = %+v, %v", got, err)
	}
	staged := filepath.Join(folder, submissionPrefix+packet.Attempt)
	if there, err := lexists(staged); err != nil || !there {
		t.Errorf("staged files there %v, %v", there, err)
	}
	s.files = nil
	if _, err := s.BrowserSubmission(folder, in); err != nil {
		t.Fatal(err)
	}
	if there, err := lexists(staged); err != nil || there {
		t.Errorf("staged files still there %v, %v", there, err)
	}
	wantSent(t, s, folder, AttachedResume)
}
