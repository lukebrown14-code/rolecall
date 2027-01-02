package store

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const formURL = "https://jobs.example.test/apply/1"

// newColumns undoes the step to version 6, and is run before anything of a step before it.
var newColumns = []string{"ALTER TABLE applications DROP COLUMN offer_pay", "ALTER TABLE status_history DROP COLUMN corrects"}

// newFormTables undoes the steps to versions 5 and 6.
var newFormTables = append(slices.Clone(newColumns), "DROP TABLE application_form_files", "DROP TABLE application_form_items", "DROP TABLE application_forms")

func finishedForm() FormContent {
	ticked, unticked, safe := true, false, false
	return FormContent{URL: formURL,
		Questions: []FormQuestion{
			{Question: "Why do you want this job?", Answer: "I like ferns.\nAnd <b>engineers</b>.", Sensitive: &safe},
			{Question: "Portfolio", Blank: "Optional"},
		},
		Consents: []FormConsent{{Text: "I agree to the privacy policy", Ticked: &ticked, Sensitive: &safe}, {Text: "Send me news", Ticked: &unticked, Sensitive: &safe}},
	}
}

// reviewedForm is the revision of folder's form record, after saving one when it has none.
func reviewedForm(t *testing.T, s *Store, folder string) int64 {
	t.Helper()
	if r, err := s.FormRecord(folder); err == nil {
		return r.Revision
	}
	r, err := s.applicationRow(folder)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := s.currentSubmission(r.id)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	if cur.resume != nil {
		files = append(files, AttachedResume)
	}
	if cur.letter != nil {
		files = append(files, AttachedCoverLetter)
	}
	return saveForm(t, s, folder, finishedForm(), files, 0).Revision
}

func saveForm(t *testing.T, s *Store, folder string, c FormContent, files []string, revision int64) FormRecord {
	t.Helper()
	r, err := s.SaveFormRecord(folder, c, files, revision)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func wantFormState(t *testing.T, s *Store, folder, state, reason string) FormRecord {
	t.Helper()
	r, err := s.FormRecord(folder)
	if err != nil || r.State != state || !strings.Contains(r.Reason, reason) {
		t.Errorf("form = %s %q, %v; want %s %q", r.State, r.Reason, err, state, reason)
	}
	return r
}

func approval(attempt string, revision int64) SubmissionRequest {
	return SubmissionRequest{Action: submissionApprove, Attempt: attempt, Approved: true, FormRevision: revision}
}

func saveAnswer(t *testing.T, s *Store, key, value string) {
	t.Helper()
	doc, err := s.FormAnswersDocument()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeFormAnswer(key, &value, doc.Revision()); err != nil {
		t.Fatal(err)
	}
}

// databaseHolds reports that text is anywhere in the Workspace's database files.
func databaseHolds(t *testing.T, s *Store, text string) bool {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(s.root, databaseName+"*"))
	if err != nil || len(paths) == 0 {
		t.Fatal(paths, err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(text)) {
			return true
		}
	}
	return false
}

// A sensitive answer is kept only under a key the Owner chose to save, however the client
// describes it.
func TestFormRecordKeepsSensitiveAnswersOnlyWhenChosen(t *testing.T) {
	t.Parallel()
	const secret = "SYNTHETIC-SECRET"
	yes, no := true, false
	for name, c := range map[string]struct {
		q           FormQuestion
		saved, want string // saved is the Owner's answer to q.Key, want what the record keeps
	}{
		"plain":                      {q: FormQuestion{Question: "Favourite fern", Sensitive: &no}, want: secret},
		"plain, always ask":          {q: FormQuestion{Question: "Notice period", Key: "work_rights.notice", Sensitive: &no}, saved: FormAlwaysAsk},
		"marked, no key":             {q: FormQuestion{Question: "Anything else?", Sensitive: &yes}},
		"marked, saved":              {q: FormQuestion{Question: "Medicines", Key: "questions.medicines", Sensitive: &yes}, saved: secret, want: secret},
		"marked, not saved":          {q: FormQuestion{Question: "Medicines", Key: "questions.medicines", Sensitive: &yes}},
		"unmarked visa":              {q: FormQuestion{Question: "What visa do you hold?", Sensitive: &no}},
		"unmarked visa key":          {q: FormQuestion{Question: "Permission", Key: "work_rights.visa_expiry", Sensitive: &no}},
		"visa saved":                 {q: FormQuestion{Question: "When does your visa expire?", Key: "work_rights.visa_expiry", Sensitive: &no}, saved: secret, want: secret},
		"visa, always ask":           {q: FormQuestion{Question: "When does your visa expire?", Key: "work_rights.visa_expiry", Sensitive: &no}, saved: FormAlwaysAsk},
		"visa status not saved":      {q: FormQuestion{Question: "Visa type", Key: "work_rights.visa", Sensitive: &no}},
		"unmarked health":            {q: FormQuestion{Question: "Do you have a health condition?", Sensitive: &no}},
		"unmarked disability":        {q: FormQuestion{Question: "Any disability or injury?", Sensitive: &no}},
		"unmarked convictions":       {q: FormQuestion{Question: "Have you been convicted of an offence?", Sensitive: &no}},
		"convictions key, not saved": {q: FormQuestion{Question: "Declaration 4", Key: "declarations.criminal_convictions", Sensitive: &no}},
		"asked on the form":          {q: FormQuestion{Question: "Know anyone here?", Key: "questions.relatives_at_company", Sensitive: &no}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder := submissionBench(t)
			if c.saved != "" {
				saveAnswer(t, s, c.q.Key, c.saved)
			}
			c.q.Answer = secret
			got := saveForm(t, s, folder, FormContent{URL: formURL, Questions: []FormQuestion{c.q}}, nil, 0).Questions[0]
			if got.Answer != c.want || got.NotKept != (c.want == "") {
				t.Errorf("kept %q, not kept %v; want %q", got.Answer, got.NotKept, c.want)
			}
			if held := databaseHolds(t, s, secret); held != (c.want != "" || c.saved == secret) {
				t.Errorf("the database holds the answer: %v", held)
			}
		})
	}
}

// A box is recorded as ticked or not, unless ticking it answers a sensitive question.
func TestFormRecordConsents(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	yes, no := true, false
	r := saveForm(t, s, folder, FormContent{URL: formURL, Consents: []FormConsent{
		{Text: "I agree to the privacy policy", Key: "consents.privacy_statement", Ticked: &yes},
		{Text: "My answers are true", Key: declarationTrue, Ticked: &yes},
		{Text: "Send me news", Ticked: &no, Sensitive: &no},
		{Text: "I have no criminal convictions", Ticked: &yes, Sensitive: &no},
		{Text: "Declaration 4", Key: "declarations.criminal_convictions", Ticked: &yes},
		{Text: "Other", Sensitive: &yes, Ticked: &no},
	}}, nil, 0)
	for i, want := range []*bool{&yes, &yes, &no, nil, nil, nil} {
		c := r.Consents[i]
		if (c.Ticked == nil) != (want == nil) || want != nil && *c.Ticked != *want || c.NotKept != (want == nil) {
			t.Errorf("%q = %+v, want ticked %v", c.Text, c, want)
		}
	}
}

func TestFormRecordRefusesWhatIsNotAForm(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	yes := true
	for name, c := range map[string]FormContent{
		"no address":         {},
		"not web":            {URL: "file:///etc/passwd"},
		"password":           {URL: "https://" + "a:b@" + "jobs.example.test/"},
		"no question":        {URL: formURL, Questions: []FormQuestion{{Answer: "x"}}},
		"no outcome":         {URL: formURL, Questions: []FormQuestion{{Question: "x"}}},
		"two outcomes":       {URL: formURL, Questions: []FormQuestion{{Question: "x", Answer: "y", Blank: "z"}}},
		"answered, waiting":  {URL: formURL, Questions: []FormQuestion{{Question: "x", Answer: "y", NeedsAnswer: true}}},
		"unknown key":        {URL: formURL, Questions: []FormQuestion{{Question: "x", Answer: "y", Key: "nothing.here"}}},
		"consent, no state":  {URL: formURL, Consents: []FormConsent{{Text: "x"}}},
		"ticked and waiting": {URL: formURL, Consents: []FormConsent{{Text: "x", Ticked: &yes, NeedsAnswer: true}}},
		"too many":           {URL: formURL, Questions: slices.Repeat([]FormQuestion{{Question: "x", Answer: "y"}}, maxFormItems+1)},
		"too large":          {URL: formURL, Questions: []FormQuestion{{Question: "x", Answer: strings.Repeat("y", maxFormBytes), Sensitive: new(bool)}}},
	} {
		var bad *FormRecordError
		if _, err := s.SaveFormRecord(folder, c, nil, 0); !errors.As(err, &bad) || !bad.Invalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.SaveFormRecord(folder, finishedForm(), []string{AttachedResume}, 0); !errors.Is(err, errFormNoFiles) {
		t.Errorf("a file that is not prepared: %v", err)
	}
	if _, err := s.FormRecord(folder); !errors.Is(err, ErrNoFormRecord) {
		t.Errorf("a refused record was saved: %v", err)
	}
}

// Each state, in the order a form meets them.
func TestFormRecordStates(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	c := finishedForm()
	c.Blocked = "Sign in"
	r := saveForm(t, s, folder, c, nil, 0)
	wantFormState(t, s, folder, FormBlocked, "Sign in")
	c.Blocked = ""
	c.Questions[1].NeedsAnswer = true
	c.Consents[1].NeedsAnswer = true
	r = saveForm(t, s, folder, c, nil, r.Revision)
	if got := wantFormState(t, s, folder, FormNeedsAnswers, "").Waiting(); !slices.Equal(got, []string{"Portfolio", "Send me news"}) {
		t.Errorf("waiting = %q", got)
	}
	r = saveForm(t, s, folder, finishedForm(), nil, r.Revision)
	wantFormState(t, s, folder, FormBlocked, "no PDFs are prepared")
	packet := preparePacket(t, s, folder)
	r = saveForm(t, s, folder, finishedForm(), []string{AttachedCoverLetter, AttachedResume}, r.Revision)
	got := wantFormState(t, s, folder, FormReady, "")
	if len(got.Files) != 2 || got.Files[0].Name != "Cover Letter.pdf" || got.Files[1].Document != AttachedResume {
		t.Errorf("files = %+v", got.Files)
	}
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, r.Revision)); err != nil {
		t.Fatal(err)
	}
	wantFormState(t, s, folder, FormBlocked, "outcome is not settled")
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: submissionConfirm, Attempt: packet.Attempt, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	wantFormState(t, s, folder, FormSubmitted, "")
	if _, err := s.SaveFormRecord(folder, finishedForm(), nil, r.Revision); !errors.Is(err, errFormFinal) {
		t.Errorf("a submitted record changed: %v", err)
	}
}

// An approval is of one revision of the record: anything changed since needs another.
func TestApprovalIsOfTheReviewedForm(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	refused := func(why string, revision int64, want error) {
		t.Helper()
		if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, revision)); !errors.Is(err, want) || !errors.Is(err, ErrSubmission) {
			t.Errorf("%s: %v", why, err)
		}
	}
	refused("no record", 0, errFormMissing)
	waiting := finishedForm()
	waiting.Questions[1].NeedsAnswer = true
	r := saveForm(t, s, folder, waiting, nil, 0)
	refused("a question waits", r.Revision, ErrSubmission)

	reviewed := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, r.Revision)
	again := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, reviewed.Revision)
	if again.Revision != reviewed.Revision {
		t.Errorf("saving the same record made revision %d of %d", again.Revision, reviewed.Revision)
	}
	changed := finishedForm()
	changed.Questions[0].Answer = "Another answer"
	if _, err := s.SaveFormRecord(folder, changed, nil, reviewed.Revision-1); !errors.Is(err, errFormChanged) {
		t.Errorf("a stale save: %v", err)
	}
	now := saveForm(t, s, folder, changed, []string{AttachedResume}, reviewed.Revision)
	refused("an answer changed", reviewed.Revision, errFormChanged)
	files := saveForm(t, s, folder, changed, []string{AttachedResume, AttachedCoverLetter}, now.Revision)
	refused("a file was added", now.Revision, errFormChanged)
	refused("no revision", 0, errFormChanged)

	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, files.Revision)); err != nil {
		t.Fatal(err)
	}
	// Approved: the record holds what the Owner said yes to, until the attempt is settled.
	if _, err := s.SaveFormRecord(folder, finishedForm(), nil, files.Revision); !errors.Is(err, errFormSettle) {
		t.Errorf("an approved record changed: %v", err)
	}
	if same, err := s.SaveFormRecord(folder, changed, []string{AttachedResume, AttachedCoverLetter}, files.Revision); err != nil || same.Revision != files.Revision {
		t.Errorf("repeating the save = %+v, %v", same, err)
	}
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "not_received", Attempt: packet.Attempt, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	packet = preparePacket(t, s, folder)
	last := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, files.Revision)
	refused("the earlier approval", files.Revision, errFormChanged)
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, last.Revision)); err != nil {
		t.Errorf("the new approval: %v", err)
	}
}

// Rolecall cannot see whether an answer it does not keep changed, so it takes it as changed.
func TestAnAnswerNotKeptNeedsANewApproval(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	form := func(answer string) FormContent {
		q := FormQuestion{Question: "Which visa?", Answer: answer, NotKept: answer == ""}
		return FormContent{URL: formURL, Questions: []FormQuestion{q}}
	}
	reviewed := saveForm(t, s, folder, form("A"), nil, 0)
	if sent := saveForm(t, s, folder, form(""), nil, reviewed.Revision); sent.Revision != reviewed.Revision {
		t.Error("sending the record back unchanged made a new revision")
	}
	now := saveForm(t, s, folder, form("B"), nil, reviewed.Revision)
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, reviewed.Revision)); !errors.Is(err, errFormChanged) {
		t.Errorf("approved a changed answer: %v", err)
	}
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, now.Revision)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveFormRecord(folder, form("C"), nil, now.Revision); !errors.Is(err, errFormSettle) {
		t.Errorf("changed after approval: %v", err)
	}
}

// Another PDF prepared since the record was saved is not the file the Owner reviewed.
func TestAnotherPreparedFileNeedsTheRecordSavedAgain(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	packet := preparePacket(t, s, folder)
	r := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, 0)
	if _, err := s.PublishPDF(folder, "Resume.pdf", []byte("%PDF-1.7\nother\n%%EOF")); err != nil {
		t.Fatal(err)
	}
	wantFormState(t, s, folder, FormBlocked, "changed since they were prepared")
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: submissionCancel, Attempt: packet.Attempt}); err != nil {
		t.Fatal(err)
	}
	packet = preparePacket(t, s, folder)
	wantFormState(t, s, folder, FormBlocked, "not the prepared ones")
	if _, err := s.BrowserSubmission(folder, approval(packet.Attempt, r.Revision)); !errors.Is(err, ErrSubmission) {
		t.Errorf("approved another file: %v", err)
	}
	next := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, r.Revision)
	if next.Revision == r.Revision || next.State != FormReady {
		t.Errorf("saved again = revision %d, %s", next.Revision, next.State)
	}
}

// The record goes into sent/ with the PDFs, however the Application becomes Applied.
func TestFormRecordIsKeptWithWhatWasSent(t *testing.T) {
	t.Parallel()
	for name, send := range map[string]func(*Store, string, string) error{
		"confirm": func(s *Store, folder, attempt string) error {
			_, err := s.BrowserSubmission(folder, approval(attempt, 1))
			if err != nil {
				return err
			}
			s.files = interruptedSubmission{}
			confirm := SubmissionRequest{Action: submissionConfirm, Attempt: attempt, Confirmed: true}
			if _, err := s.BrowserSubmission(folder, confirm); err == nil {
				return errors.New("not interrupted")
			}
			s.files = nil
			_, err = s.BrowserSubmission(folder, confirm)
			return err
		},
		"owner_submitted": func(s *Store, folder, attempt string) error {
			in := ownerSent(attempt, AttachedResume)
			for range 2 {
				if _, err := s.BrowserSubmission(folder, in); err != nil {
					return err
				}
			}
			return nil
		},
		"manual move": func(s *Store, folder, attempt string) error {
			if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: submissionCancel, Attempt: attempt}); err != nil {
				return err
			}
			_, err := s.Move(folder, StatusApplied, time.Now())
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, folder := submissionBench(t)
			packet := preparePacket(t, s, folder)
			c := finishedForm()
			c.Questions = append(c.Questions, FormQuestion{Question: "Which visa?", Answer: "SYNTHETIC-SECRET"})
			saveForm(t, s, folder, c, []string{AttachedResume}, 0)
			if err := send(s, folder, packet.Attempt); err != nil {
				t.Fatal(err)
			}
			text, err := s.ReadText(folder, sentDir+"/"+formRecordFile)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{formURL, "### Why do you want this job?", "> I like ferns.\n> And \\<b\\>engineers\\</b\\>.", "Left blank: Optional",
				"- Ticked: I agree to the privacy policy", "- Not ticked: Send me news", "Attached resume: Resume.pdf", "sensitive and was not saved"} {
				if !strings.Contains(string(text), want) {
					t.Errorf("sent/%s lacks %q:\n%s", formRecordFile, want, text)
				}
			}
			if strings.Contains(string(text), "SECRET") {
				t.Error("a sensitive answer was sent to sent/")
			}
			manifest, err := s.ReadText(folder, sentDir+"/"+sentManifest)
			if err != nil || !strings.Contains(string(manifest), `path: "form-record.md"`) {
				t.Errorf("manifest = %s, %v", manifest, err)
			}
			sent, err := s.SentCopy(folder)
			if err != nil || !slices.ContainsFunc(sent.Files, func(f SentFile) bool { return f.Name == formRecordFile }) {
				t.Errorf("sent files = %+v, %v", sent, err)
			}
			wantFormState(t, s, folder, FormSubmitted, "")
			if err := s.Backup(filepath.Join(t.TempDir(), "backup")); err != nil {
				t.Errorf("backup: %v", err)
			}
		})
	}
}

// While an owner_submitted is unfinished the form is already sent, so its record is fixed.
func TestAnUnfinishedOwnerSubmissionFixesTheRecord(t *testing.T) {
	t.Parallel()
	s, folder, _ := interruptPublished(t)
	changed := finishedForm()
	changed.Questions[0].Answer = "Another answer"
	if _, err := s.SaveFormRecord(folder, changed, nil, reviewedForm(t, s, folder)); !errors.Is(err, errFormSettle) {
		t.Errorf("save = %v", err)
	}
}

func TestFormRecordInBackupAndExport(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	preparePacket(t, s, folder)
	want := saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, 0)
	dir := t.TempDir()
	if err := errors.Join(s.Backup(filepath.Join(dir, "backup")), RestoreBackup(filepath.Join(dir, "backup"), filepath.Join(dir, "restored"))); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenWorkspace(filepath.Join(dir, "restored"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restored.Close() }()
	got, err := restored.FormRecord(filepath.Join(restored.root, s.relativePath(folder)))
	a, _ := json.Marshal(want)
	b, _ := json.Marshal(got)
	if err != nil || !bytes.Equal(a, b) {
		t.Errorf("restored %s, %v; want %s", b, err, a)
	}

	var out bytes.Buffer
	if err := s.WritePortableExport(t.Context(), &out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("applications.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	var apps []struct {
		Form *FormRecord `json:"form"`
	}
	if err := json.Unmarshal(data, &apps); err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].Form == nil || apps[0].Form.State != FormReady || apps[0].Form.Questions[0].Answer != want.Questions[0].Answer {
		t.Errorf("exported %s", data)
	}
}

func TestFormRecordGoesWithItsApplication(t *testing.T) {
	t.Parallel()
	s, folder := submissionBench(t)
	preparePacket(t, s, folder)
	saveForm(t, s, folder, finishedForm(), []string{AttachedResume}, 0)
	for _, statement := range []string{"DROP TRIGGER immutable_delete", "DELETE FROM status_history", "DELETE FROM application_contacts", "DELETE FROM document_versions",
		"DELETE FROM browser_submissions", "DELETE FROM applications"} {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	for _, table := range []string{"application_forms", "application_form_items", "application_form_files"} {
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s holds %d rows, %v", table, n, err)
		}
	}
}

// The step to version 5 changes nothing that was there.
func TestAddingFormRecordsChangesNothingElse(t *testing.T) {
	t.Parallel()
	root := populated(t)
	execAll(t, root, append(slices.Clone(newFormTables), "PRAGMA user_version=4")...)
	before, files := databaseContents(t, root), ownerFiles(t, root)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v := versionOf(t, root); v != schemaVersion || !hasTable(t, root, "application_forms") {
		t.Fatalf("version = %d", v)
	}
	if backups := backupsOf(t, root); len(backups) != 1 || versionOf(t, backups[0]) != 4 {
		t.Errorf("backups = %v", backups)
	}
	execAll(t, root, newFormTables...)
	if !maps.Equal(before, databaseContents(t, root)) || !maps.Equal(files, ownerFiles(t, root)) {
		t.Error("the upgrade changed existing data")
	}
}

// testdata/released holds databases written by released Rolecalls, as SQL dumps: the
// restart fixture with a prepared submission. Each upgrades with its rows intact, and the
// submission the Owner had open can be recorded, approved and confirmed.
func TestReleasedWorkspacesUpgrade(t *testing.T) {
	t.Parallel()
	for release, version := range map[string]int{"v0.10.1": 2, "v0.11.2": 3} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			root, folder := releasedWorkspace(t, release)
			if v := versionOf(t, root); v != version {
				t.Fatalf("the dump is version %d, want %d", v, version)
			}
			before, files := databaseContents(t, root), ownerFiles(t, root)
			s, err := OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			// The first open also records where the backup is, which the upgrade does not.
			if _, err := s.db.Exec("DELETE FROM preferences WHERE name LIKE 'first_open_backup%'"); err != nil {
				t.Fatal(err)
			}
			execAll(t, root, newColumns...)
			after := databaseContents(t, root)
			execAll(t, root, offerSchema)
			for name, was := range before {
				if after[name] != was && !strings.HasSuffix(name, "skipped_ads") {
					t.Errorf("the upgrade changed %s", name)
				}
			}
			if !maps.Equal(files, ownerFiles(t, root)) {
				t.Error("the upgrade changed files")
			}
			backups := backupsOf(t, root)
			if len(backups) != 1 || versionOf(t, backups[0]) != version {
				t.Fatalf("backups = %v", backups)
			}
			if !maps.Equal(before, databaseContents(t, backups[0])) {
				t.Error("the backup is not the database as it was")
			}
			status, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "status"})
			if err != nil || status.State != SubmissionPrepared {
				t.Fatalf("status = %+v, %v", status, err)
			}
			r := saveForm(t, s, folder, finishedForm(), []string{AttachedResume, AttachedCoverLetter}, 0)
			for _, in := range []SubmissionRequest{approval(status.Attempt, r.Revision), {Action: submissionConfirm, Attempt: status.Attempt, Confirmed: true}} {
				if _, err := s.BrowserSubmission(folder, in); err != nil {
					t.Fatalf("%s: %v", in.Action, err)
				}
			}
		})
	}
}

// releasedWorkspace is the Workspace a release left: its database from the dump, and the
// files that database refers to.
func releasedWorkspace(t *testing.T, release string) (root, folder string) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "workspace")
	fixture := os.DirFS("../../fixtures/restart-workspace")
	if err := errors.Join(os.CopyFS(root, fixture), os.CopyFS(filepath.Join(root, originalDir), fixture)); err != nil {
		t.Fatal(err)
	}
	dump, err := os.ReadFile(filepath.Join("testdata", "released", release+".sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, databaseName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(string(dump)); err != nil {
		t.Fatal(err)
	}
	var attempt string
	if err := db.QueryRow("SELECT attempt FROM browser_submissions").Scan(&attempt); err != nil {
		t.Fatal(err)
	}
	folder = filepath.Join(root, "jobs/SWE/fern")
	for name, text := range map[string]string{"Resume.pdf": "Resume", "Cover Letter.pdf": "Cover Letter"} {
		data := []byte("%PDF-1.7\n" + text + "\n%%EOF")
		sum := sha256.Sum256(data)
		for _, path := range []string{filepath.Join(folder, outDir, name), filepath.Join(folder, submissionPrefix+attempt, outDir, name),
			filepath.Join(root, versionsDir, "1", hex.EncodeToString(sum[:]))} {
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, data, 0o600)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root, folder
}
