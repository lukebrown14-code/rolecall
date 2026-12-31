package store

import (
	"cmp"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The record of an employer's form a client fills in the browser (ADR-0027). An
// Application has at most one, and it is final once the form is submitted. The PDFs and
// the single click are browser_submission's (submission.go), whose approve takes the
// revision of the record the Owner reviewed.

const (
	formQuestionKind = "question"
	formConsentKind  = "consent"
	// formRecordFile is the record as text, in sent/.
	formRecordFile = "form-record.md"
	// maxFormItems and maxFormBytes hold a record to what a real form could need.
	maxFormItems = 300
	maxFormBytes = 256 * 1024
)

// The states of a form record.
const (
	FormBlocked      = "blocked"
	FormNeedsAnswers = "needs_answers"
	FormReady        = "ready_for_approval"
	FormSubmitted    = "submitted"
)

// FormStates is every state of a form record.
var FormStates = []string{FormBlocked, FormNeedsAnswers, FormReady, FormSubmitted}

// formRecordSchema has the database hold each item to exactly one outcome.
const formRecordSchema = `
CREATE TABLE IF NOT EXISTS application_forms (
 application_id INTEGER PRIMARY KEY REFERENCES applications(id) ON DELETE CASCADE,
 revision INTEGER NOT NULL CHECK(revision>=1),
 url TEXT NOT NULL CHECK(url<>''),
 filled_at TEXT NOT NULL CHECK(filled_at<>''),
 blocked TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS application_form_items (
 application_id INTEGER NOT NULL REFERENCES application_forms(application_id) ON DELETE CASCADE,
 position INTEGER NOT NULL CHECK(position>=0),
 kind TEXT NOT NULL CHECK(kind IN ('question','consent')),
 text TEXT NOT NULL CHECK(trim(text)<>''),
 answer_key TEXT NOT NULL,
 sensitive INTEGER NOT NULL CHECK(sensitive IN (0,1)),
 answer TEXT CHECK(answer<>''),
 blank TEXT CHECK(blank<>''),
 ticked INTEGER CHECK(ticked IN (0,1)),
 not_kept INTEGER NOT NULL CHECK(not_kept IN (0,1)),
 needs_answer INTEGER NOT NULL CHECK(needs_answer IN (0,1)),
 PRIMARY KEY(application_id,position),
 CHECK((answer IS NOT NULL)+(blank IS NOT NULL)+(ticked IS NOT NULL)+not_kept=1),
 CHECK((kind='question' AND ticked IS NULL) OR (kind='consent' AND answer IS NULL AND blank IS NULL)),
 CHECK(needs_answer=0 OR blank IS NOT NULL OR ticked IS 0)
) STRICT;
CREATE TABLE IF NOT EXISTS application_form_files (
 application_id INTEGER NOT NULL REFERENCES application_forms(application_id) ON DELETE CASCADE,
 document TEXT NOT NULL CHECK(document IN ('resume','cover-letter')),
 name TEXT NOT NULL CHECK(name<>''),
 digest BLOB NOT NULL CHECK(length(digest)=32),
 PRIMARY KEY(application_id,document)
) STRICT;
`

// createFormRecords is the step to version 5. It only adds tables.
func (s *Store) createFormRecords(tx *sql.Tx) error {
	_, err := tx.Exec(formRecordSchema)
	return err
}

// FormQuestion is one question of a form. Exactly one of Answer, Blank and NotKept is set.
type FormQuestion struct {
	Question    string `json:"question"`
	Key         string `json:"key,omitempty" jsonschema:"the form-answers.yml key this question matches, such as work_rights.visa_expiry"`
	Sensitive   *bool  `json:"sensitive,omitempty" jsonschema:"false only when the question is certainly not about visa or work rights, health, convictions, diversity or anything as private. Omitted counts as true"`
	Answer      string `json:"answer,omitempty" jsonschema:"the answer entered. Send it even when sensitive: Rolecall drops it unless it is the answer the Owner chose to save"`
	Blank       string `json:"blank,omitempty" jsonschema:"why the question was left blank, without the answer"`
	NeedsAnswer bool   `json:"needs_answer,omitempty" jsonschema:"with blank: true when the form waits for the Owner's answer"`
	NotKept     bool   `json:"not_kept,omitempty" jsonschema:"the question was answered and the answer is not saved. Send it back only while the answer on the form is unchanged"`
}

// FormConsent is one consent or declaration box. Exactly one of Ticked and NotKept is set.
type FormConsent struct {
	Text        string `json:"text"`
	Key         string `json:"key,omitempty" jsonschema:"the form-answers.yml key it matches, such as consents.privacy_statement"`
	Sensitive   *bool  `json:"sensitive,omitempty" jsonschema:"false only when ticking it certainly says nothing about visa or work rights, health, convictions, diversity or anything as private. Omitted counts as true"`
	Ticked      *bool  `json:"ticked,omitempty"`
	NeedsAnswer bool   `json:"needs_answer,omitempty" jsonschema:"with ticked false: true when the form waits for the Owner's decision"`
	NotKept     bool   `json:"not_kept,omitempty" jsonschema:"the box was dealt with and its state is not saved. Send it back only while the box is unchanged"`
}

// FormFile is one prepared PDF attached to the form.
type FormFile struct {
	Document string `json:"document"`
	Name     string `json:"name"`
	digest   []byte
}

// FormContent is what the client reports of a form.
type FormContent struct {
	URL       string         `json:"url" jsonschema:"the form's http or https address, without any sign-in token"`
	Blocked   string         `json:"blocked,omitempty" jsonschema:"what stops the form, such as a login or a file Rolecall did not prepare. Omit it when nothing does"`
	Questions []FormQuestion `json:"questions" jsonschema:"every question on the form, in order"`
	Consents  []FormConsent  `json:"consents" jsonschema:"every consent and declaration box, ticked or not"`
}

// FormRecord is a saved form. State and Reason are worked out on each read.
type FormRecord struct {
	Revision int64  `json:"revision"`
	State    string `json:"state"`
	// Reason says why a blocked form cannot be approved.
	Reason   string `json:"reason,omitempty"`
	FilledAt string `json:"filled_at"`
	FormContent
	Files []FormFile `json:"files"`
}

// FormSummary is one Application's form record, with what names the Application.
type FormSummary struct {
	Folder, Title, Company string
	Record                 FormRecord
}

// Waiting is each question and consent that waits for the Owner.
func (r FormRecord) Waiting() []string {
	waiting := []string{}
	for _, q := range r.Questions {
		if q.NeedsAnswer {
			waiting = append(waiting, q.Question)
		}
	}
	for _, c := range r.Consents {
		if c.NeedsAnswer {
			waiting = append(waiting, c.Text)
		}
	}
	return waiting
}

// ErrNoFormRecord reports an Application with no form record.
var ErrNoFormRecord = errors.New("this Application has no form record")

// FormRecordError refuses a form record, or an approval of one. Reason never quotes the
// record. Invalid marks a record that is wrong in itself.
type FormRecordError struct {
	Reason  string
	Invalid bool
}

func (e *FormRecordError) Error() string { return e.Reason }

// Unwrap lets a caller treat a refused approval as any other refused submission.
func (e *FormRecordError) Unwrap() error {
	if e.Invalid {
		return nil
	}
	return ErrSubmission
}

func invalidForm(reason string) error { return &FormRecordError{Reason: reason, Invalid: true} }

var (
	errFormChanged = &FormRecordError{Reason: "the form record changed since that revision. Read it with read_form_record, have the Owner review it again, then use the new revision"}
	errFormMissing = &FormRecordError{Reason: "this Application has no form record to approve. Save the form with save_form_record and have the Owner review it first"}
	errFormNoFiles = &FormRecordError{Reason: "files names a PDF that is not prepared. Call browser_submission with prepare first, and name only what it returned"}
	errFormFinal   = &FormRecordError{Reason: "this Application is closed or was sent before, so its form record is final"}
	errFormSettle  = &FormRecordError{Reason: "this form was already approved or submitted, so its record cannot change. If Submit was certainly never clicked, use not_received, then prepare again, save the change and get a new approval. Otherwise settle that attempt first"}
)

// sensitiveQuestion finds plainly sensitive questions a client marked as safe. No list finds
// them all, so a question the client did not mark either way is sensitive too.
var sensitiveQuestion = regexp.MustCompile(`(?i)\b(visas?|sponsor(s|ship|ed)?|immigra(tion|nt)|citizen(s|ship)?|nationality|passport|resident|residency|right to work|` +
	`(authori[sz]|eligib|entitle|permi|allowed|legal)\w*\b.{0,60}\b(work|employ)\w*|work(ing)?\b.{0,20}\b(rights?|permits?|authori[sz]ation|eligibility)|` +
	`health|medic(al|ation|ations|ine|ines)|disab(led|ility|ilities)|impairments?|illness(es)?|diseases?|injur(y|ies|ed)|allerg(y|ies|ic)|vaccin\w*|pregnan(t|cy)|` +
	`reasonable (adjustments?|accommodations?)|convict\w*|criminal|crimes?|offen[cs]es?|arrest(s|ed)?|prosecut\w*|police|(criminal|background) (check|record|history)|relatives|` +
	`date of birth|marital|ethnic(ity)?|race|racial|religio(n|us)|gender|sex|sexual|sexuality|aboriginal|indigenous|torres strait|veteran)\b`)

// mayRecord applies the Owner's choice, FormAnswers.MayKeep, to an answer entered in a
// form. A sensitive one is kept only when it is the answer the Owner chose to save.
func mayRecord(answers FormAnswers, key string, sensitive bool, answer string) bool {
	return answers.MayKeep(key) && (!sensitive || answers.Saved(key) && sameAnswer(answers.value(key), answer))
}

// sameAnswer compares two answers apart from case and spacing. form-answers.yml writes
// some yes and no answers as true and false.
func sameAnswer(a, b string) bool {
	plain := func(s string) string {
		switch s = strings.ToLower(strings.Join(strings.Fields(s), " ")); s {
		case "true":
			return "yes"
		case "false":
			return "no"
		}
		return s
	}
	return plain(a) == plain(b)
}

// checked is c in the form it is saved in, with what may not be kept left out. dropped
// reports that it was given such an answer, so whether it changed cannot be told.
func (c FormContent) checked(answers FormAnswers) (out FormContent, dropped bool, err error) {
	line := func(s string) string { return strings.Join(strings.Fields(DocumentText(s)), " ") }
	address, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil || !webAddress(address) || address.User != nil {
		return out, false, invalidForm("url must be the form's http or https address, without a user name or password")
	}
	if len(c.Questions)+len(c.Consents) > maxFormItems {
		return out, false, invalidForm("a form record takes at most " + strconv.Itoa(maxFormItems) + " questions and consents")
	}
	out = FormContent{URL: address.String(), Blocked: line(c.Blocked), Questions: []FormQuestion{}, Consents: []FormConsent{}}
	size := len(out.URL) + len(out.Blocked)
	checkItem := func(what string, i int, text, key string) error {
		if text == "" {
			return invalidForm(what + " " + strconv.Itoa(i+1) + " has no text")
		}
		if key != "" {
			if _, _, err := formAnswerName(key); err != nil {
				return invalidForm(what + " " + strconv.Itoa(i+1) + " has a key that is not a form answer")
			}
		}
		return nil
	}
	for i, q := range c.Questions {
		q.Question, q.Blank = line(q.Question), line(q.Blank)
		q.Answer = strings.TrimSpace(DocumentText(q.Answer))
		if err := checkItem("question", i, q.Question, q.Key); err != nil {
			return out, false, err
		}
		if countTrue(q.Answer != "", q.Blank != "", q.NotKept) != 1 || q.NeedsAnswer && q.Blank == "" {
			return out, false, invalidForm("question " + strconv.Itoa(i+1) + " needs exactly one of answer, blank and not_kept, and needs_answer only with blank")
		}
		sensitive := q.Sensitive == nil || *q.Sensitive || SensitiveFormAnswer(q.Key) || sensitiveQuestion.MatchString(q.Question)
		q.Sensitive = &sensitive
		if q.Answer != "" && !mayRecord(answers, q.Key, sensitive, q.Answer) {
			q.Answer, q.NotKept, dropped = "", true, true
		}
		size += len(q.Question) + len(q.Key) + len(q.Answer) + len(q.Blank)
		out.Questions = append(out.Questions, q)
	}
	for i, b := range c.Consents {
		b.Text = line(b.Text)
		if err := checkItem("consent", i, b.Text, b.Key); err != nil {
			return out, false, err
		}
		if (b.Ticked != nil) == b.NotKept || b.NeedsAnswer && (b.Ticked == nil || *b.Ticked) {
			return out, false, invalidForm("consent " + strconv.Itoa(i+1) + " needs exactly one of ticked and not_kept, and needs_answer only with ticked false")
		}
		// Whether a box is ticked is recorded, unless the tick itself is a sensitive answer. No
		// saved answer says what a tick means, so none lets one be kept. One still waiting for
		// the Owner answers nothing yet.
		sensitive := sensitiveTick(b.Key) || sensitiveQuestion.MatchString(b.Text)
		if b.Sensitive != nil {
			sensitive = sensitive || *b.Sensitive
		} else {
			sensitive = sensitive || !plainTick(b.Key)
		}
		b.Sensitive = &sensitive
		if b.Ticked != nil && !b.NeedsAnswer && sensitive {
			b.Ticked, b.NotKept, dropped = nil, true, true
		}
		size += len(b.Text) + len(b.Key)
		out.Consents = append(out.Consents, b)
	}
	if size > maxFormBytes {
		return out, false, invalidForm("the form record is larger than 256 KiB")
	}
	return out, dropped, nil
}

// plainTick reports that key is a consent, or the declaration that the answers are true. The
// Owner has those recorded as ticked or not.
func plainTick(key string) bool {
	return strings.HasPrefix(key, consentsSection+".") || key == declarationTrue
}

// sensitiveTick reports that a box matching key answers a sensitive question.
func sensitiveTick(key string) bool { return SensitiveFormAnswer(key) && !plainTick(key) }

func countTrue(values ...bool) int {
	n := 0
	for _, v := range values {
		if v {
			n++
		}
	}
	return n
}

// SaveFormRecord replaces the form record of the Application in folder with content and the
// prepared PDFs of documents, at the revision read, 0 for none. A change gives it a new
// revision, which an approval must name. Saving the same record again changes only when it
// was last filled. An approved or submitted form's record cannot change.
func (s *Store) SaveFormRecord(folder string, content FormContent, documents []string, revision int64) (FormRecord, error) {
	return writing(s, func(s *Store) (FormRecord, error) {
		r, err := s.applicationRow(folder)
		if err != nil {
			return FormRecord{}, err
		}
		if s.ArchivedApplication(folder) || !r.app.Unsent() || r.app.EverSent() {
			return FormRecord{}, errFormFinal
		}
		answers, err := s.FormAnswers()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return FormRecord{}, err
		}
		next := FormRecord{}
		var dropped bool
		if next.FormContent, dropped, err = content.checked(answers); err != nil {
			return FormRecord{}, err
		}
		cur, err := s.currentSubmission(r.id)
		if err != nil {
			return FormRecord{}, err
		}
		if next.Files, err = preparedFiles(folder, documents, cur); err != nil {
			return FormRecord{}, err
		}
		was, err := s.savedForm(r.id)
		if err != nil && !errors.Is(err, ErrNoFormRecord) {
			return FormRecord{}, err
		}
		settled, err := attemptSettling(folder, cur)
		if err != nil {
			return FormRecord{}, err
		}
		same := was.Revision > 0 && !dropped && reflect.DeepEqual(was.FormContent, next.FormContent) && reflect.DeepEqual(was.Files, next.Files)
		switch {
		case settled && !same:
			return FormRecord{}, errFormSettle
		case settled:
			return s.formNow(folder, r, cur, was), nil
		case !same && revision != was.Revision:
			return FormRecord{}, errFormChanged
		}
		next.Revision = was.Revision
		if !same {
			next.Revision++
		}
		next.FilledAt = time.Now().UTC().Format(time.RFC3339)
		if err := s.writeForm(r.id, next); err != nil {
			return FormRecord{}, err
		}
		return s.formNow(folder, r, cur, next), nil
	})
}

// attemptSettling reports that the attempt was approved, or that the Owner said they
// submitted it, so the form may already be with the employer.
func attemptSettling(folder string, cur pendingSubmission) (bool, error) {
	if cur.State == submissionIdle {
		return false, nil
	}
	if cur.State == SubmissionVerify {
		return true, nil
	}
	return ownerSubmittedBegun(folder, cur)
}

// preparedFiles is the staged PDF of each of documents, as attached to the form.
func preparedFiles(folder string, documents []string, cur pendingSubmission) ([]FormFile, error) {
	files := []FormFile{}
	if len(documents) == 0 {
		return files, nil
	}
	if cur.State == submissionIdle || slices.ContainsFunc(documents, func(d string) bool { return !slices.Contains(attachedDocuments, d) }) {
		return nil, errFormNoFiles
	}
	dir := filepath.Join(folder, submissionPrefix+cur.Attempt)
	if cur.manifest != nil {
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			return nil, errFormSettle // already published as sent/
		}
	}
	copies, err := stagedCopies(dir, documents, cur)
	if errors.Is(err, ErrSubmission) {
		return nil, errFormNoFiles
	}
	if err != nil {
		return nil, err
	}
	for _, c := range copies {
		f := FormFile{Document: AttachedResume, Name: filepath.Base(c.path), digest: cur.resume}
		if pdfOf(f.Name, AttachedCoverLetter) {
			f.Document, f.digest = AttachedCoverLetter, cur.letter
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b FormFile) int { return cmp.Compare(a.Document, b.Document) })
	return files, nil
}

// writeForm replaces the whole record of the Application with SQLite id.
func (s *Store) writeForm(id int64, r FormRecord) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO application_forms(application_id,revision,url,filled_at,blocked) VALUES(?,?,?,?,?)
 ON CONFLICT(application_id) DO UPDATE SET revision=excluded.revision,url=excluded.url,filled_at=excluded.filled_at,blocked=excluded.blocked`,
		id, r.Revision, r.URL, r.FilledAt, r.Blocked); err != nil {
		return err
	}
	for _, table := range []string{"application_form_items", "application_form_files"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE application_id=?", id); err != nil {
			return err
		}
	}
	position := 0
	item := func(kind, text, key string, sensitive *bool, answer, blank string, ticked *bool, notKept, needsAnswer bool) error {
		_, err := tx.Exec(`INSERT INTO application_form_items(application_id,position,kind,text,answer_key,sensitive,answer,blank,ticked,not_kept,needs_answer)
 VALUES(?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''),?,?,?)`, id, position, kind, text, key, sensitive, answer, blank, ticked, notKept, needsAnswer)
		position++
		return err
	}
	for _, q := range r.Questions {
		if err := item(formQuestionKind, q.Question, q.Key, q.Sensitive, q.Answer, q.Blank, nil, q.NotKept, q.NeedsAnswer); err != nil {
			return err
		}
	}
	for _, c := range r.Consents {
		if err := item(formConsentKind, c.Text, c.Key, c.Sensitive, "", "", c.Ticked, c.NotKept, c.NeedsAnswer); err != nil {
			return err
		}
	}
	for _, f := range r.Files {
		if _, err := tx.Exec("INSERT INTO application_form_files(application_id,document,name,digest) VALUES(?,?,?,?)", id, f.Document, f.Name, f.digest); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// savedForm is the saved record of the Application with SQLite id, without its state, or
// ErrNoFormRecord.
func (s *Store) savedForm(id int64) (FormRecord, error) {
	r := FormRecord{Files: []FormFile{}, FormContent: FormContent{Questions: []FormQuestion{}, Consents: []FormConsent{}}}
	// One transaction, so that another writer cannot change the record between the reads.
	tx, err := s.db.Begin()
	if err != nil {
		return r, err
	}
	defer func() { _ = tx.Rollback() }()
	err = tx.QueryRow("SELECT revision,url,filled_at,blocked FROM application_forms WHERE application_id=?", id).
		Scan(&r.Revision, &r.URL, &r.FilledAt, &r.Blocked)
	if errors.Is(err, sql.ErrNoRows) {
		return FormRecord{}, ErrNoFormRecord
	}
	if err != nil {
		return r, err
	}
	if err := r.readItems(tx, id); err != nil {
		return r, err
	}
	return r, r.readFiles(tx, id)
}

func (r *FormRecord) readItems(tx *sql.Tx, id int64) error {
	rows, err := tx.Query(`SELECT kind,text,answer_key,sensitive,COALESCE(answer,''),COALESCE(blank,''),ticked,not_kept,needs_answer
 FROM application_form_items WHERE application_id=? ORDER BY position`, id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kind string
		var q FormQuestion
		var ticked sql.NullBool
		var sensitive bool
		if err := rows.Scan(&kind, &q.Question, &q.Key, &sensitive, &q.Answer, &q.Blank, &ticked, &q.NotKept, &q.NeedsAnswer); err != nil {
			return err
		}
		q.Sensitive = &sensitive
		if kind == formQuestionKind {
			r.Questions = append(r.Questions, q)
			continue
		}
		c := FormConsent{Text: q.Question, Key: q.Key, Sensitive: q.Sensitive, NotKept: q.NotKept, NeedsAnswer: q.NeedsAnswer}
		if ticked.Valid {
			c.Ticked = &ticked.Bool
		}
		r.Consents = append(r.Consents, c)
	}
	return rows.Err()
}

func (r *FormRecord) readFiles(tx *sql.Tx, id int64) error {
	rows, err := tx.Query("SELECT document,name,digest FROM application_form_files WHERE application_id=? ORDER BY document", id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var f FormFile
		if err := rows.Scan(&f.Document, &f.Name, &f.digest); err != nil {
			return err
		}
		r.Files = append(r.Files, f)
	}
	return rows.Err()
}

// FormRecord is the form record of the Application in folder, or ErrNoFormRecord.
func (s *Store) FormRecord(folder string) (FormRecord, error) {
	if !s.Imported() {
		return FormRecord{}, ErrNoFormRecord
	}
	r, err := s.applicationRow(folder)
	if err != nil {
		return FormRecord{}, err
	}
	saved, err := s.savedForm(r.id)
	if err != nil {
		return FormRecord{}, err
	}
	cur, err := s.currentSubmission(r.id)
	if err != nil {
		return FormRecord{}, err
	}
	return s.formNow(folder, r, cur, saved), nil
}

// FormRecords is every form record, by Application folder.
func (s *Store) FormRecords() ([]FormSummary, error) {
	if !s.Imported() {
		return nil, ErrNotImported
	}
	rows, err := s.db.Query("SELECT a.folder,a.title,a.company FROM application_forms f JOIN applications a ON a.id=f.application_id ORDER BY a.folder")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []FormSummary
	for rows.Next() {
		var f FormSummary
		if err := rows.Scan(&f.Folder, &f.Title, &f.Company); err != nil {
			return nil, err
		}
		f.Folder = filepath.Join(s.root, f.Folder)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Record, err = s.FormRecord(out[i].Folder)
		var unreadable *ParseError
		if errors.As(err, &unreadable) {
			// One damaged Application does not hide the others.
			out[i].Record = FormRecord{State: FormBlocked, Reason: "the Application cannot be read"}
		} else if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// formNow is saved with the state it is in now. Ready means that approve would go ahead.
func (s *Store) formNow(folder string, r applicationRecordRow, cur pendingSubmission, saved FormRecord) FormRecord {
	blocked := func(reason string) FormRecord {
		saved.State, saved.Reason = FormBlocked, reason
		return saved
	}
	switch {
	case SentStatus(r.app.Status):
		saved.State = FormSubmitted
		return saved
	case s.ArchivedApplication(folder) || !r.app.Unsent():
		return blocked("the Application is closed")
	case r.app.EverSent():
		return blocked("the Application was marked as sent before, so it cannot be submitted through the browser again")
	case cur.State == SubmissionVerify:
		return blocked("the form was approved and its outcome is not settled: use browser_submission with status, then confirm or not_received")
	case saved.Blocked != "":
		return blocked(saved.Blocked)
	case len(saved.Waiting()) > 0:
		saved.State = FormNeedsAnswers
		return saved
	case cur.State == submissionIdle:
		return blocked("no PDFs are prepared: use browser_submission with prepare")
	}
	approve := SubmissionRequest{Action: submissionApprove, Attempt: cur.Attempt}
	if err := checkAttempt(folder, approve, cur); err != nil {
		return blocked("the prepared submission cannot be approved: check it with browser_submission status. If the Owner submitted the form, repeat owner_submitted")
	}
	dir := filepath.Join(folder, submissionPrefix+cur.Attempt)
	if cur.revision != r.revision || s.checkPrepared(dir, r.app, cur) != nil {
		return blocked("the Application or its PDFs changed since they were prepared: use browser_submission with cancel, then prepare")
	}
	if !saved.attaches(folder, cur) {
		return blocked("the files in the record are not the prepared ones: attach the prepared files and save the record again")
	}
	saved.State = FormReady
	return saved
}

// attaches reports that every file in the record is one the attempt prepared, by the name
// and bytes the Owner reviewed.
func (r FormRecord) attaches(folder string, cur pendingSubmission) bool {
	now, err := preparedFiles(folder, r.documents(), cur)
	return err == nil && reflect.DeepEqual(now, r.Files)
}

// documents is the Document of each file in the record.
func (r FormRecord) documents() []string {
	var out []string
	for _, f := range r.Files {
		out = append(out, f.Document)
	}
	return out
}

// checkFormApproval refuses an approval that is not of the form record as it is now.
func (s *Store) checkFormApproval(folder string, r applicationRecordRow, cur pendingSubmission, revision int64) error {
	saved, err := s.savedForm(r.id)
	if errors.Is(err, ErrNoFormRecord) {
		return errFormMissing
	}
	if err != nil {
		return err
	}
	if saved.Revision != revision {
		return errFormChanged
	}
	if now := s.formNow(folder, r, cur, saved); now.State != FormReady {
		return &FormRecordError{Reason: "the form record is " + now.State + ", not " + FormReady + ". read_form_record says what is missing"}
	}
	return nil
}

// formOf is the saved form record of the Application in folder, or nil when it has none.
func (s *Store) formOf(folder string) (*FormRecord, error) {
	r, err := s.applicationRow(folder)
	if err != nil {
		return nil, err
	}
	saved, err := s.savedForm(r.id)
	if errors.Is(err, ErrNoFormRecord) {
		return nil, nil
	}
	return &saved, err
}

// correctFormFiles has the record of an attempt the Owner submitted list the files they say
// the employer received. It returns the record as it then is, or nil when there is none.
func (s *Store) correctFormFiles(folder string, documents []string, cur pendingSubmission, id int64) (*FormRecord, error) {
	form, err := s.formOf(folder)
	if err != nil || form == nil {
		return nil, err
	}
	files, err := preparedFiles(folder, documents, cur)
	if err != nil {
		return nil, err
	}
	if reflect.DeepEqual(files, form.Files) {
		return form, nil
	}
	form.Files = files
	form.Revision++
	return form, s.writeForm(id, *form)
}

// addSentForm writes the form record, when there is one, into dir, which becomes sent/.
func (s *Store) addSentForm(folder, dir string) ([]sentCopy, error) {
	form, err := s.formOf(folder)
	if err != nil || form == nil {
		return nil, err
	}
	text := form.markdown()
	if err := s.atomicWrite(filepath.Join(dir, formRecordFile), text, privateFileMode); err != nil {
		return nil, err
	}
	return []sentCopy{{formRecordFile, len(text)}}, nil
}

// markdown is the record for the Owner to read. An employer's page wrote the questions, so
// every text in it is escaped or quoted.
func (r FormRecord) markdown() []byte {
	var b strings.Builder
	b.WriteString("# Form record\n\nThe employer's form as the AI client last recorded it. Anything changed on the page after that is not here.\n\n")
	b.WriteString("- Form: <" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(r.URL) + ">\n- Last filled: " + r.FilledAt + "\n")
	for _, f := range r.Files {
		b.WriteString("- Attached " + f.Document + ": " + markdownText(f.Name) + "\n")
	}
	if r.Blocked != "" {
		b.WriteString("- Blocked: " + markdownText(r.Blocked) + "\n")
	}
	if len(r.Questions) > 0 {
		b.WriteString("\n## Questions\n")
	}
	const notKept = "Answered. The answer is sensitive and was not saved."
	for _, q := range r.Questions {
		b.WriteString("\n### " + markdownText(q.Question) + "\n\n")
		switch {
		case q.NotKept:
			b.WriteString(notKept + "\n")
		case q.Blank != "":
			b.WriteString("Left blank: " + markdownText(q.Blank) + "\n")
		default:
			for line := range strings.SplitSeq(q.Answer, "\n") {
				b.WriteString(strings.TrimRight("> "+markdownText(line), " ") + "\n")
			}
		}
	}
	if len(r.Consents) > 0 {
		b.WriteString("\n## Consents and declarations\n\n")
	}
	for _, c := range r.Consents {
		state := notKept
		if c.Ticked != nil {
			state = map[bool]string{true: "Ticked", false: "Not ticked"}[*c.Ticked]
		}
		b.WriteString("- " + state + ": " + markdownText(c.Text) + "\n")
	}
	return []byte(b.String())
}

var markdownSpecial = regexp.MustCompile("[\\\\`*_{}\\[\\]<>#|~&]|^[-+]|^[0-9]+[.)]")

// markdownText escapes one line of plain text for Markdown.
func markdownText(s string) string {
	return markdownSpecial.ReplaceAllStringFunc(s, func(m string) string {
		return m[:len(m)-1] + `\` + m[len(m)-1:]
	})
}
