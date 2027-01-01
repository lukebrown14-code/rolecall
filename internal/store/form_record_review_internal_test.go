package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Saving one answer under a key is no leave to keep another one.
func TestASensitiveAnswerIsKeptOnlyAsTheOwnerSavedIt(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	saveAnswer(t, s, "declarations.criminal_convictions", "No")
	saveAnswer(t, s, "work_rights.needs_sponsorship", "true")
	revision := int64(0)
	for _, c := range []struct {
		question, key, answer string
		kept                  bool
	}{
		{"Any convictions?", "declarations.criminal_convictions", "Yes, SYNTHETIC-SECRET in 2019", false},
		{"Any convictions?", "declarations.criminal_convictions", " no ", true},
		{"Do you need sponsorship?", "work_rights.needs_sponsorship", "Yes", true},
		{"Do you need sponsorship?", "work_rights.needs_sponsorship", "No", false},
	} {
		r := saveForm(t, s, folder, FormContent{URL: formURL, Questions: []FormQuestion{{Question: c.question, Key: c.key, Answer: c.answer}}}, nil, revision)
		revision = r.Revision
		if got := r.Questions[0]; got.NotKept == c.kept || (got.Answer != "") != c.kept {
			t.Errorf("%q to %q = %+v, want kept %v", c.answer, c.question, got, c.kept)
		}
	}
	if databaseHolds(t, s, "SYNTHETIC-SECRET") {
		t.Error("the database holds an answer the Owner did not choose to save")
	}
}

// With neither flag nor key, a question is not taken as safe.
func TestAnUnmarkedQuestionIsNotTakenAsSafe(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	r := saveForm(t, s, folder, FormContent{URL: formURL, Questions: []FormQuestion{
		{Question: "Health history", Answer: "x"},
		{Question: "Are you legally authorised to work in Australia?", Answer: "x"},
		{Question: "Something no list has", Answer: "x"},
	}}, nil, 0)
	for _, q := range r.Questions {
		if !q.NotKept || q.Answer != "" {
			t.Errorf("kept %+v", q)
		}
	}
}

// An approval is of the file names the Owner read, as well as the bytes.
func TestApprovalRefusesARenamedFile(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	r := saveForm(t, s, folder, finishedForm(), []string{AttachedResume, AttachedCoverLetter}, 0)
	if err := os.Rename(packet.Resume, filepath.Join(filepath.Dir(packet.Resume), "Resume Other Employer.pdf")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.BrowserSubmission(folder, approval(packet.Attempt, r.Revision)); !errors.Is(err, ErrSubmission) {
		t.Errorf("approve = %+v, %v", got, err)
	}
	wantFormState(t, s, folder, FormBlocked, "not the prepared ones")
}

// sent/ holds just the files the reviewed record lists.
func TestConfirmSavesOnlyTheReviewedFiles(t *testing.T) {
	t.Parallel()
	for name, files := range map[string][]string{
		"none": nil, "resume": {AttachedResume}, "letter": {AttachedCoverLetter}, "both": {AttachedCoverLetter, AttachedResume},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder := submissionBench(t)
			packet := preparePacket(t, s, folder)
			r := saveForm(t, s, folder, finishedForm(), files, 0)
			for _, in := range []SubmissionRequest{approval(packet.Attempt, r.Revision), {Action: submissionConfirm, Attempt: packet.Attempt, Confirmed: true}} {
				if _, err := s.BrowserSubmission(folder, in); err != nil {
					t.Fatalf("%s: %v", in.Action, err)
				}
			}
			wantSent(t, s, folder, files...)
			manifest, err := s.ReadText(folder, sentDir+"/"+sentManifest)
			if err != nil || strings.Count(string(manifest), ".pdf") != len(files) {
				t.Errorf("manifest = %s, %v", manifest, err)
			}
		})
	}
}

// What the Owner says they sent is what the record says was attached.
func TestOwnerSubmittedCorrectsTheRecordsFiles(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	saveForm(t, s, folder, finishedForm(), []string{AttachedResume, AttachedCoverLetter}, 0)
	if _, err := s.BrowserSubmission(folder, ownerSent(packet.Attempt, AttachedResume)); err != nil {
		t.Fatal(err)
	}
	r := wantFormState(t, s, folder, FormSubmitted, "")
	text, err := s.ReadText(folder, sentDir+"/"+formRecordFile)
	if len(r.Files) != 1 || r.Files[0].Document != AttachedResume || err != nil || strings.Contains(string(text), "Attached cover-letter") {
		t.Errorf("files = %+v; sent copy %s, %v", r.Files, text, err)
	}
}

// Killed at any step of confirm, the Workspace opens, backs up and finishes.
func TestConfirmKilledAtAnyStep(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	r := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, 0)
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, r.Revision)); err != nil {
		t.Fatal(err)
	}
	kills := t.TempDir()
	var roots []string
	s.files = steppedFiles{before: func(op, path string) error {
		root := filepath.Join(kills, time.Now().Format("150405.000000000"), "w")
		roots = append(roots, root)
		return os.CopyFS(root, os.DirFS(s.root))
	}}
	confirm := SubmissionRequest{Action: submissionConfirm, Attempt: packet.Attempt, Confirmed: true}
	if _, err := s.BrowserSubmission(folder, confirm); err != nil {
		t.Fatal(err)
	}
	wantSent(t, s, folder, AttachedResume)
	if len(roots) == 0 {
		t.Fatal("no steps")
	}
	for i, root := range roots {
		killed, err := OpenWorkspace(root)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		at := filepath.Join(root, s.relativePath(folder))
		if err := killed.Backup(filepath.Join(filepath.Dir(root), "backup")); err != nil {
			t.Errorf("step %d: backup: %v", i, err)
		}
		if a, err := killed.Rescan(at); err != nil || a.Unsent() {
			if _, err := killed.BrowserSubmission(at, confirm); err != nil {
				t.Errorf("step %d: %v", i, err)
			}
			wantSent(t, killed, at, AttachedResume)
		}
		_ = killed.Close()
	}
}

// Moving a sent Application back to Draft does not reopen its record.
func TestASentRecordStaysFinalAfterAMoveBack(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	r := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, 0)
	for _, in := range []SubmissionRequest{approval(packet.Attempt, r.Revision), {Action: submissionConfirm, Attempt: packet.Attempt, Confirmed: true}} {
		if _, err := s.BrowserSubmission(folder, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Move(folder, StatusDraft, time.Now()); err != nil {
		t.Fatal(err)
	}
	changed := finishedForm()
	changed.Questions[0].Answer = "Another answer"
	if _, err := s.SaveFormRecord(folder, changed, nil, r.Revision); !errors.Is(err, errFormFinal) {
		t.Errorf("save = %v, want errFormFinal", err)
	}
}

// A staged file renamed after approval is still saved under the name the Owner reviewed.
func TestConfirmKeepsTheReviewedNames(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	r := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, 0)
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, r.Revision)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(packet.Resume, filepath.Join(filepath.Dir(packet.Resume), "Resume Other Employer.pdf")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: submissionConfirm, Attempt: packet.Attempt, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	wantSent(t, s, folder, AttachedResume)
	if _, err := os.Stat(filepath.Join(folder, sentDir, outDir, "Resume.pdf")); err != nil {
		t.Error(err)
	}
}
