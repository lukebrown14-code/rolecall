package upgrade

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// documentNames are the files of an Application folder that hold its Documents and ad.
var documentNames = []string{"jd.md", "fit.md", "gaps.md", "resume.md", "cover-letter.md", "follow-up.md", "prep.md", "answers.md"}

var profileNames = []string{"master-profile.md", "projects.md", "writing-preferences.md", "phrasing-bank.md", "form-answers.yml"}

func sum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// absent makes a file that is not there nothing to say, and leaves every other error.
func absent(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// shownFacts is what this build reads from the Workspace at root, through the functions its
// screens and MCP tools read with.
func shownFacts(root string) (found facts, err error) {
	s, err := store.Open(root)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	if !s.Imported() {
		return nil, errors.New("it has no database")
	}
	found = facts{}
	for _, read := range []func(*store.Store, facts) error{
		shownApplications, shownProfile, shownSettings, shownCVs, shownRecords, shownImportNotes,
	} {
		if err := read(s, found); err != nil {
			return nil, err
		}
	}
	return found, nil
}

func shownApplications(s *store.Store, f facts) error {
	apps, err := s.Scan()
	if err != nil {
		return err
	}
	for _, a := range apps {
		rel, err := filepath.Rel(s.Root(), a.Folder)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if a.Malformed != nil {
			return fmt.Errorf("%s: %w", rel, a.Malformed)
		}
		applicationFields(f, rel, a)
		f.set(string(a.Status), "status", rel)
		if err := shownReadiness(s, f, rel, a); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		for _, name := range documentNames {
			data, err := s.ReadDocument(a.Folder, name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return fmt.Errorf("%s/%s: %w", rel, name, err)
			}
			f.set(sum(data), "document", rel, name)
		}
		names := append(slices.Clone(documentNames), "attached/resume.pdf", "attached/cover-letter.pdf")
		for _, pdf := range a.PDFs {
			names = append(names, "out/"+filepath.Base(pdf))
		}
		for _, name := range names {
			if err := shownHistory(s, f, a.Folder, rel, name); err != nil {
				return fmt.Errorf("%s history of %s: %w", rel, name, err)
			}
		}
		if err := shownChanges(s, f, a.Folder, rel); err != nil {
			return fmt.Errorf("%s history: %w", rel, err)
		}
		notes, err := s.ReadNotes(a.Folder)
		if err != nil {
			return err
		}
		f.set(notes.Text(), "notes", rel)
		old, err := s.OldDetails(a.Folder)
		if err != nil {
			return fmt.Errorf("%s old details: %w", rel, err)
		}
		f.set(strings.Join(old, "\n"), "olddetails", rel)
		submission, err := s.BrowserSubmission(a.Folder, store.SubmissionRequest{Action: "status"})
		if err != nil {
			return fmt.Errorf("%s submission: %w", rel, err)
		}
		if submission.Attempt != "" {
			f.set(entry(submission.State, submission.Attempt), "submission", rel)
		}
		if err := shownForm(s, f, a.Folder, rel); err != nil {
			return fmt.Errorf("%s form: %w", rel, err)
		}
		if err := shownSent(s, f, a.Folder, rel); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
	}
	return nil
}

// shownForm is the record of the employer's form, each value written as the database holds it.
func shownForm(s *store.Store, f facts, folder, rel string) error {
	record, err := s.FormRecord(folder)
	if errors.Is(err, store.ErrNoFormRecord) {
		return nil
	}
	if err != nil {
		return err
	}
	bit := func(value *bool) string {
		if value == nil {
			return ""
		}
		return map[bool]string{false: "0", true: "1"}[*value]
	}
	f.set(entry(strconv.FormatInt(record.Revision, 10), record.URL, record.FilledAt, record.Blocked), "form", rel)
	for _, q := range record.Questions {
		f.add(entry("question", q.Question, q.Key, bit(q.Sensitive), q.Answer, q.Blank, "", bit(&q.NotKept), bit(&q.NeedsAnswer)), "form", rel, "items")
	}
	for _, c := range record.Consents {
		f.add(entry("consent", c.Text, c.Key, bit(c.Sensitive), "", "", bit(c.Ticked), bit(&c.NotKept), bit(&c.NeedsAnswer)), "form", rel, "items")
	}
	for _, file := range record.Files {
		f.add(entry(file.Document, file.Name), "form", rel, "files")
	}
	return nil
}

func applicationFields(f facts, rel string, a store.Application) {
	set := func(field, value string) { f.set(value, "application", rel, field) }
	set("title", a.Title)
	set("company", a.Company)
	set("track", a.Track)
	set("url", a.URL)
	set("aggregator_url", a.AggregatorURL)
	set("closes", a.Closes)
	set("fit", a.Fit)
	set("posted", a.Posted)
	set("posted_label", a.PostedLabel)
	if a.Applicants != nil {
		set("applicants", strconv.Itoa(*a.Applicants))
	}
	set("source", a.Source)
	set("filter_reason", a.FilterReason)
	set("filter_note", a.FilterNote)
	if a.FilterOverruled {
		set("filter_overruled", "true")
	}
	set("followed_up", a.FollowedUp)
	set("close_reason", a.CloseReason)
	// The older resume_only says it for a record that names no requirement.
	requirement := a.CoverLetterRequirement
	if requirement == "" && a.ResumeOnly {
		requirement = store.LetterOmitted
	}
	set("cover_letter_requirement", requirement)
	set("location", a.Location)
	set("work_arrangement", a.WorkArrangement)
	set("recruiter", a.Recruiter)
	set("employment_type", a.EmploymentType)
	if a.TermMonths != nil {
		set("term_months", strconv.Itoa(*a.TermMonths))
	}
	set("extension", a.Extension)
	set("sponsorship", a.Sponsorship)
	for field, value := range map[string]*float64{"pay_min": a.PayMin, "pay_max": a.PayMax, "salary_expected": a.SalaryExpected, "offer_pay": a.OfferPay} {
		if value != nil {
			set(field, strconv.FormatFloat(*value, 'f', -1, 64))
		}
	}
	set("pay_unit", a.PayUnit)
	set("currency", a.Currency)
	if a.ClosesUnclear {
		set("closes_unclear", "true")
	}
	set("jd_completeness", a.JDCompleteness)
	set("added_by", a.AddedBy)
	set("search_query", a.SearchQuery)
	set("listing", a.Listing)
	set("listing_checked", a.ListingChecked)
	set("salary_basis", a.SalaryBasis)
	set("salary_stated_as", a.SalaryStatedAs)
	if a.NextStep != nil {
		set("next_step", entry(a.NextStep.At, a.NextStep.What))
	}
	for _, c := range a.Contacts {
		f.add(entry(c.Name, c.Role, c.Email, c.URL), "application", rel, "contacts")
	}
	for _, e := range a.StatusLog {
		f.add(entry(e.Status, e.At, e.Approx, e.Corrects), "application", rel, "statuses")
	}
	f.set(assessment(a.Assessment.Fit, a.Assessment.FitEvidence, a.Assessment.TransferableSkills, a.Assessment.Gaps,
		a.Assessment.Uncertainty, a.Assessment.PredictedInterest, a.Assessment.InterestReasoning), "assessment", rel)
	f.set(string(a.OwnerInterest), "interest", rel)
}

func assessment(values ...any) string {
	line := entry(values...)
	if strings.Trim(line, `[]",`) == "" {
		return ""
	}
	return line
}

func shownHistory(s *store.Store, f facts, folder, rel, name string) error {
	versions, err := s.DocumentHistory(folder, name)
	if err != nil {
		return absent(err)
	}
	slices.SortFunc(versions, func(a, b store.DocumentVersion) int { return int(a.ID - b.ID) })
	for _, v := range versions {
		data, _, err := s.DownloadDocumentVersion(folder, name, v.ID)
		if err != nil {
			return fmt.Errorf("version %d: %w", v.ID, err)
		}
		f.add(entry(v.Actor, v.Reason, v.Recorded, v.AttachmentName, sum(data)), "history", rel, name)
	}
	return nil
}

// shownChanges reads what edits of the record and of notes.md replaced.
func shownChanges(s *store.Store, f facts, folder, rel string) error {
	changes, err := s.ApplicationChanges(folder)
	if err != nil {
		return err
	}
	slices.SortFunc(changes, func(a, b store.ApplicationChange) int { return int(a.Version - b.Version) })
	for _, c := range changes {
		if c.Err != nil {
			return c.Err
		}
		kept := sum(c.Notes)
		if c.Replaced != nil {
			data, err := json.Marshal(c.Replaced)
			if err != nil {
				return err
			}
			kept = canonical(data)
		}
		f.add(entry(c.Actor, c.Reason, c.Recorded, "", kept), "history", rel, c.Name)
	}
	return nil
}

func shownSent(s *store.Store, f facts, folder, rel string) error {
	sent, err := s.SentCopy(folder)
	if err != nil || sent == nil {
		return err
	}
	if !sent.At.IsZero() {
		f.set(sent.At.UTC().Format(time.RFC3339), "sentat", rel)
	}
	if err := shownManifest(s, f, folder, rel); err != nil {
		return err
	}
	for _, file := range sent.Files {
		open, _, err := s.OpenKept(folder, file.Path)
		if err != nil {
			return fmt.Errorf("%s: %w", file.Path, err)
		}
		data, err := io.ReadAll(open)
		if err := errors.Join(err, open.Close()); err != nil {
			return err
		}
		f.set(sum(data), "sent", rel, file.Path)
	}
	return nil
}

// shownManifest is what this build reads of the record of one submission: what
// sent/manifest.yml says, and the size of each file it lists, as this build opens it. What it
// cannot read is left out, so that it is named as not shown.
func shownManifest(s *store.Store, f facts, folder, rel string) error {
	data, err := s.ReadText(folder, "sent/manifest.yml")
	if err != nil {
		return nil //nolint:nilerr // Each thing the manifest said is then missing.
	}
	read := facts{}
	if err := manifest(read, rel, data); err != nil {
		return fmt.Errorf("sent/manifest.yml: %w", err)
	}
	// sentat is what SentCopy says.
	delete(read, "sentat/"+rel)
	listed := "manifest/" + rel + "/files/"
	for name := range read {
		file, ok := strings.CutPrefix(name, listed)
		if !ok {
			continue
		}
		delete(read, name)
		open, _, err := s.OpenKept(folder, "sent/"+file)
		if err != nil {
			continue
		}
		n, err := io.Copy(io.Discard, open)
		if err := errors.Join(err, open.Close()); err != nil {
			return err
		}
		read[name] = strconv.FormatInt(n, 10)
	}
	maps.Copy(f, read)
	return nil
}

func shownProfile(s *store.Store, f facts) error {
	for _, name := range profileNames {
		read := s.ReadProfileDocument
		switch name {
		case "master-profile.md":
			read = func(string) (store.ProfileDoc, error) { return s.ReadMasterProfile() }
		case "form-answers.yml":
			read = func(string) (store.ProfileDoc, error) { return s.FormAnswersDocument() }
		}
		doc, err := read(name)
		if err != nil {
			return fmt.Errorf("profile/%s: %w", name, err)
		}
		f.set(string(doc.Bytes()), "profile", name)
	}
	answers, err := s.FormAnswers()
	if err := absent(err); err != nil {
		return fmt.Errorf("profile/form-answers.yml: %w", err)
	}
	shownAnswers(f, "answer", answers.Answers)
	for _, w := range answers.Warnings {
		f.set(w.Message, "answerwarning", strconv.Itoa(w.Line))
	}
	profile, err := s.Profile()
	if err != nil {
		return err
	}
	for field, value := range profile.Contact {
		f.set(value, "contact", field)
	}
	return nil
}

func shownSettings(s *store.Store, f facts) error {
	tracks, err := s.Tracks()
	if err != nil {
		return err
	}
	f.set(strings.Join(tracks, "\n"), "tracks")
	values, _, err := s.SettingValues()
	if err != nil {
		return err
	}
	for key, value := range values {
		// The version of the file a setting came from, and the Tracks, have their own facts.
		if key != "tracks" && key != "schema" {
			f.set(canonical(value), "setting", key)
		}
	}
	if err := shownSourceTrust(s, f); err != nil {
		return err
	}
	catalogue, _, err := s.RoleCatalogue()
	if err := absent(err); err != nil {
		return err
	}
	f.set(canonical(catalogue), "roles")
	return nil
}

// shownSourceTrust is what the Owner confirmed of each Source, and how each board last read.
func shownSourceTrust(s *store.Store, f facts) error {
	set := func(value any, name ...string) error {
		b, err := json.Marshal(value)
		f.set(canonical(b), name...)
		return err
	}
	confirmed, err := s.SourceConfirmations()
	if err != nil {
		return err
	}
	for source, c := range confirmed {
		if err := set(c, "source confirmed", source); err != nil {
			return err
		}
	}
	boards, err := s.BoardReads()
	if err != nil {
		return err
	}
	for platform, targets := range boards {
		for target, read := range targets {
			if err := set(read, "board read", platform, target); err != nil {
				return err
			}
		}
	}
	return nil
}

func shownCVs(s *store.Store, f facts) error {
	cvs, err := s.CVs()
	if err != nil {
		return err
	}
	for _, cv := range cvs {
		f.set(cv.Body, "cv", cv.Name, "body")
		if cv.PDF != "" {
			f.set(filepath.Base(cv.PDF), "cv", cv.Name, "pdf")
			file, _, _, err := s.OpenCVPDF(cv)
			if err != nil {
				return err
			}
			data, err := io.ReadAll(file)
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
			f.set(sum(data), "cvpdfbytes", cv.Name)
		}
		if cv.Stale {
			f.set("stale", "cvstale", cv.Name)
		}
	}
	return nil
}

// shownAnswers is each parsed answer, by its section and key.
func shownAnswers(f facts, name string, answers map[string]any) {
	for key, value := range answers {
		if section, ok := value.(map[string]any); ok {
			shownAnswers(f, name+"/"+key, section)
			continue
		}
		f.set(fmt.Sprint(value), name, key)
	}
}

// shownReadiness is each attached file, and whether it and each built PDF still count.
func shownReadiness(s *store.Store, f facts, rel string, a store.Application) error {
	state := func(stale bool, current string) string {
		if stale {
			return "stale"
		}
		return current
	}
	if a.ResumeAttachedPDF {
		f.set(state(a.ResumeAttachmentOutOfDate, "ready"), "attachment", rel, store.AttachedResume)
	}
	if a.CoverLetterAttachedPDF {
		f.set(state(a.CoverLetterAttachmentOutOfDate, "ready"), "attachment", rel, store.AttachedCoverLetter)
	}
	if a.ResumeBuilt {
		f.set(state(a.ResumeOutOfDate, "current"), "export", rel, store.AttachedResume)
	}
	if a.CoverLetterBuilt {
		f.set(state(a.CoverLetterOutOfDate, "current"), "export", rel, store.AttachedCoverLetter)
	}
	for _, document := range []string{store.AttachedResume, store.AttachedCoverLetter} {
		slot, err := store.ApplicationSlot(a.Folder, document)
		if err != nil {
			return err
		}
		file, held, err := s.OpenAttached(slot)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		data, err := io.ReadAll(file)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
		f.set(entry(held.Name, sum(data)), "attached", rel, document)
	}
	return nil
}
