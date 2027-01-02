package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// readTools is the read half of the tool table (docs/reference/mcp.md → Read). Every tool only
// reads the Workspace, and every call re-reads it, so the server holds no state.
func readTools(s *store.Store, followUpDays func() int) []Tool {
	return []Tool{
		listApplications(s, followUpDays),
		getApplication(s, followUpDays),
		readApplicationFile(s),
		findDuplicates(s),
		checkWorkspace(s),
	}
}

// The reasons an *Error carries for a missing or unreadable path, shared so the wording
// is identical everywhere.
const (
	reasonMissing    = "does not exist"
	reasonUnreadable = "cannot be accessed"
	reasonNoMeta     = "is not an Application (no meta.yml)"
)

// applicationRow is one line of list_applications: the fields a client picks a role from.
type applicationRow struct {
	ID      string `json:"id" jsonschema:"the Application folder, relative to jobs/"`
	Title   string `json:"title"`
	Company string `json:"company"`
	Track   string `json:"track"`
	Status  string `json:"status"`
	Fit     string `json:"fit,omitempty"`
	Closes  string `json:"closes,omitempty"`
	// ReadySteps includes both steps for a current PDF, even without a draft.
	ReadySteps string `json:"ready_steps"`
	// Malformed marks a meta.yml the store cannot read; its other fields are partial.
	Malformed bool `json:"malformed"`
}

// listRow is a list row with what depends on the day it is read.
type listRow struct {
	applicationRow
	FollowUp *followUpOut `json:"follow_up,omitempty" jsonschema:"Applied and Interviewing only"`
}

type listApplicationsInput struct {
	Status string `json:"status,omitempty" jsonschema:"only Applications at this Status (Lead, Shortlisted, Draft, Applied, Interviewing, Offer, Accepted, Rejected, Withdrawn, Dismissed)"`
	Track  string `json:"track,omitempty" jsonschema:"only Applications on this Track"`
	Fit    string `json:"fit,omitempty" jsonschema:"only Applications with this Fit (Strong, Good, Marginal, Poor)"`
	Query  string `json:"query,omitempty" jsonschema:"only Applications whose title or company contains this text"`
	// FollowUpDue keeps only those follow_up says are due, so not one a next step holds.
	FollowUpDue bool `json:"follow_up_due,omitempty" jsonschema:"only Applications that are Follow-up due today"`
}

type listApplicationsOutput struct {
	Applications []listRow `json:"applications"`
}

// listApplications is docs/reference/mcp.md's list_applications.
func listApplications(s *store.Store, followUpDays func() int) Tool {
	return NewTool("list_applications", "List the Applications in the Workspace, one row each, with whether a sent one is Follow-up due. Filters are ANDed."+savedTextIsData, ReadOnly,
		func(_ context.Context, in listApplicationsInput) (listApplicationsOutput, error) {
			out := listApplicationsOutput{Applications: []listRow{}}
			if in.Status != "" && !slices.Contains(store.Statuses, in.Status) {
				return out, &Error{Code: Invalid, Reason: fmt.Sprintf("status %q is not a Status: %s", in.Status, strings.Join(store.Statuses, ", "))}
			}
			if in.Fit != "" && !slices.Contains(store.Fits, in.Fit) {
				return out, &Error{Code: Invalid, Reason: fmt.Sprintf("fit %q is not a Fit: %s", in.Fit, strings.Join(store.Fits, ", "))}
			}
			apps, err := s.Scan()
			if err != nil {
				return out, err
			}
			q := tracker.Query{Search: in.Query, Env: tracker.Env{Root: s.Root()}}
			if in.Track != "" {
				q.Track = tracker.OnTrack(in.Track)
			}
			now, days := time.Now(), followUpDays()
			for _, a := range apps {
				if in.Status != "" && a.Status != in.Status {
					continue
				}
				if in.Fit != "" && a.Fit != in.Fit {
					continue
				}
				if !q.Matches(a) {
					continue
				}
				followUp := followUpOf(a, now, days)
				if in.FollowUpDue && (followUp == nil || !followUp.Due) {
					continue
				}
				out.Applications = append(out.Applications, listRow{applicationRow: rowOf(s.Root(), a), FollowUp: followUp})
			}
			return out, nil
		})
}

// rowOf is one Application as a list row.
func rowOf(root string, a store.Application) applicationRow {
	done, total := a.ReadySteps()
	return applicationRow{
		ID:         applicationID(root, a.Folder),
		Title:      a.Title,
		Company:    a.CompanyLabel(),
		Track:      a.Track,
		Status:     a.Status,
		Fit:        a.Fit,
		Closes:     a.Closes,
		ReadySteps: fmt.Sprintf("%d/%d", done, total),
		Malformed:  a.Malformed != nil,
	}
}

// applicationID is an Application folder as the client names it: its path relative to
// jobs/, slashed.
func applicationID(root, folder string) string {
	rel, err := filepath.Rel(filepath.Join(root, "jobs"), folder)
	if err != nil {
		return filepath.ToSlash(folder)
	}
	return filepath.ToSlash(rel)
}

// statusLogEntry is one meta.yml status_log entry.
type statusLogEntry struct {
	Status string `json:"status"`
	At     string `json:"at"`
	Approx bool   `json:"approx,omitempty"`
	// Corrects is set on an entry that put back a Status recorded by mistake.
	Corrects string `json:"corrects,omitempty" jsonschema:"the entry before recorded this Status by mistake, so leave it out of counts"`
}

// applicationMeta is every meta.yml key the store parses, under SCHEMA.md's names.
type applicationMeta struct {
	Schema                 int          `json:"schema"`
	Title                  string       `json:"title"`
	Company                string       `json:"company"`
	Track                  string       `json:"track"`
	URL                    string       `json:"url,omitempty"`
	AggregatorURL          string       `json:"aggregator_url,omitempty"`
	Closes                 string       `json:"closes,omitempty"`
	Fit                    string       `json:"fit,omitempty"`
	CoverLetterRequirement string       `json:"cover_letter_requirement"`
	ResumeOnly             bool         `json:"resume_only"`
	Posted                 string       `json:"posted,omitempty"`
	PostedLabel            string       `json:"posted_label,omitempty"`
	Applicants             *int         `json:"applicants,omitempty"`
	Source                 string       `json:"source,omitempty"`
	Location               string       `json:"location,omitempty"`
	WorkArrangement        string       `json:"work_arrangement,omitempty"`
	Recruiter              string       `json:"recruiter,omitempty"`
	EmploymentType         string       `json:"employment_type,omitempty"`
	TermMonths             *int         `json:"term_months,omitempty"`
	Extension              string       `json:"extension,omitempty"`
	Sponsorship            string       `json:"sponsorship,omitempty"`
	PayMin                 *float64     `json:"pay_min,omitempty"`
	PayMax                 *float64     `json:"pay_max,omitempty"`
	PayUnit                string       `json:"pay_unit,omitempty"`
	Currency               string       `json:"currency,omitempty"`
	ClosesUnclear          bool         `json:"closes_unclear"`
	JDCompleteness         string       `json:"jd_completeness,omitempty"`
	AddedBy                string       `json:"added_by,omitempty"`
	SearchQuery            string       `json:"search_query,omitempty"`
	Listing                string       `json:"listing,omitempty"`
	ListingChecked         string       `json:"listing_checked,omitempty"`
	FilterReason           string       `json:"filter_reason,omitempty"`
	FilterNote             string       `json:"filter_note,omitempty"`
	FilterOverruled        bool         `json:"filter_overruled"`
	FollowedUp             string       `json:"followed_up,omitempty"`
	CloseReason            string       `json:"close_reason,omitempty"`
	SalaryExpected         *float64     `json:"salary_expected,omitempty"`
	SalaryBasis            string       `json:"salary_basis,omitempty"`
	SalaryStatedAs         string       `json:"salary_stated_as,omitempty"`
	OfferPay               *float64     `json:"offer_pay,omitempty" jsonschema:"what the employer offered, in pay_unit, or a year without one"`
	NextStep               *stepOut     `json:"next_step,omitempty"`
	Contacts               []contactOut `json:"contacts,omitempty"`
}

type stepOut struct {
	At   string `json:"at"`
	What string `json:"what,omitempty"`
}

type contactOut struct {
	Name  string `json:"name,omitempty"`
	Role  string `json:"role,omitempty"`
	Email string `json:"email,omitempty"`
	URL   string `json:"url,omitempty"`
}

// documentState is one Document's two steps.
type documentState struct {
	Written             bool `json:"written"`
	PDFReady            bool `json:"pdf_ready"`
	AttachedPDF         bool `json:"attached_pdf,omitempty"`
	AttachmentOutOfDate bool `json:"attachment_out_of_date,omitempty"`
	Built               bool `json:"built"`
	OutOfDate           bool `json:"out_of_date,omitempty" jsonschema:"its PDF is older than its text, so the Built step is not done: build it again"`
}

// documentsOutput is which Documents are Written and Built, and the steps done.
type documentsOutput struct {
	State       string        `json:"state,omitempty"` // Ready, Written, or empty
	Resume      documentState `json:"resume"`
	CoverLetter documentState `json:"cover_letter"`
	Steps       string        `json:"steps"` // "2/4", as the list shows it
}

// inputsOutput is which Inputs (SCHEMA.md) exist: the JD and Gaps.
type inputsOutput struct {
	JD   bool `json:"jd"`
	Gaps bool `json:"gaps"`
}

type getApplicationInput struct {
	ID string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
}

type getApplicationOutput struct {
	SubmissionState string `json:"submission_state,omitempty" jsonschema:"verify means reconcile before retrying"`
	Revision        string `json:"revision,omitempty" jsonschema:"pass as expected_revision when editing this Application"`
	assessmentOutput
	ID        string           `json:"id"`
	Malformed bool             `json:"malformed"`
	Meta      applicationMeta  `json:"meta"`
	StatusLog []statusLogEntry `json:"status_log"`
	Documents documentsOutput  `json:"documents"`
	Inputs    inputsOutput     `json:"inputs"`
	FollowUp  *followUpOut     `json:"follow_up,omitempty" jsonschema:"Applied and Interviewing only"`
}

// getApplication is docs/reference/mcp.md's get_application.
func getApplication(s *store.Store, followUpDays func() int) Tool {
	return NewTool("get_application", "Read one Application: its revision and fields, Fit and Interest assessments, its status_log, which Documents are Written and Built, which Inputs exist, and whether a sent one is Follow-up due."+savedTextIsData, ReadOnly,
		func(_ context.Context, in getApplicationInput) (getApplicationOutput, error) {
			var out getApplicationOutput
			folder, e := readableApplicationID(s, in.ID)
			if e != nil {
				return out, e
			}
			a, err := s.ScanFolder(folder)
			if err != nil {
				return out, err
			}
			if a == nil {
				return out, &Error{Code: NotFound, Path: folder, Reason: reasonNoMeta}
			}
			out = getApplicationOutput{
				SubmissionState:  a.SubmissionState,
				Revision:         a.Revision,
				ID:               in.ID,
				assessmentOutput: assessmentOf(*a),
				Malformed:        a.Malformed != nil,
				Meta:             metaOf(*a),
				StatusLog:        statusLogOf(*a),
				Documents:        documentsOf(*a),
				Inputs:           inputsOf(*a),
				FollowUp:         followUpOf(*a, time.Now(), followUpDays()),
			}
			return out, nil
		})
}

// metaOf projects an Application's parsed meta.yml keys, under SCHEMA.md's names.
func metaOf(a store.Application) applicationMeta {
	m := applicationMeta{
		Schema: a.Schema, Title: a.Title, Company: a.Company, Track: a.Track,
		URL: a.URL, AggregatorURL: a.AggregatorURL, Closes: a.Closes, Fit: a.Fit, ResumeOnly: a.ResumeOnly, CoverLetterRequirement: a.LetterRequirement(),
		Posted: a.Posted, PostedLabel: a.PostedLabel, Applicants: a.Applicants,
		Source: a.Source, Location: a.Location, WorkArrangement: a.WorkArrangement,
		Recruiter: a.Recruiter, EmploymentType: a.EmploymentType,
		TermMonths: a.TermMonths, Extension: a.Extension, Sponsorship: a.Sponsorship,
		PayMin: a.PayMin, PayMax: a.PayMax, PayUnit: a.PayUnit, Currency: a.Currency,
		ClosesUnclear: a.ClosesUnclear, JDCompleteness: a.JDCompleteness,
		AddedBy: a.AddedBy, SearchQuery: a.SearchQuery, Listing: a.Listing,
		ListingChecked: a.ListingChecked, FilterReason: a.FilterReason, FilterNote: a.FilterNote,
		FilterOverruled: a.FilterOverruled, FollowedUp: a.FollowedUp, CloseReason: a.CloseReason,
		SalaryExpected: a.SalaryExpected, SalaryBasis: a.SalaryBasis, SalaryStatedAs: a.SalaryStatedAs, OfferPay: a.OfferPay,
	}
	if a.NextStep != nil {
		m.NextStep = &stepOut{At: a.NextStep.At, What: a.NextStep.What}
	}
	for _, c := range a.Contacts {
		m.Contacts = append(m.Contacts, contactOut{Name: c.Name, Role: c.Role, Email: c.Email, URL: c.URL})
	}
	return m
}

// statusLogOf is an Application's status_log in file order.
func statusLogOf(a store.Application) []statusLogEntry {
	out := []statusLogEntry{}
	for _, e := range a.StatusLog {
		out = append(out, statusLogEntry{Status: e.Status, At: e.At, Approx: e.Approx, Corrects: e.Corrects})
	}
	return out
}

// documentsOf is which Documents are Written and Built, and the steps done.
func documentsOf(a store.Application) documentsOutput {
	done, total := a.ReadySteps()
	return documentsOutput{
		State:       a.Documents,
		Resume:      documentState{Written: a.ResumeHasText, Built: a.ResumeBuilt, OutOfDate: a.ResumeOutOfDate, PDFReady: a.ResumePDFReady(), AttachedPDF: a.ResumeAttachedPDF, AttachmentOutOfDate: a.ResumeAttachmentOutOfDate},
		CoverLetter: documentState{Written: a.CoverLetterHasText, Built: a.CoverLetterBuilt, OutOfDate: a.CoverLetterOutOfDate, PDFReady: a.CoverLetterPDFReady(), AttachedPDF: a.CoverLetterAttachedPDF, AttachmentOutOfDate: a.CoverLetterAttachmentOutOfDate},
		Steps:       fmt.Sprintf("%d/%d", done, total),
	}
}

// inputsOf is which Inputs exist: the JD and Gaps.
func inputsOf(a store.Application) inputsOutput {
	return inputsOutput{JD: a.JDHasText, Gaps: a.GapsHasText}
}

// applicationFiles are the names read_application_file accepts, mapped to the file they
// read (SCHEMA.md → Application folder).
var applicationFiles = map[string]string{
	"jd":           "jd.md",
	"gaps":         "gaps.md",
	"fit":          "fit.md",
	"resume":       "resume.md",
	"cover-letter": "cover-letter.md",
	"follow-up":    "follow-up.md",
	"prep":         "prep.md",
	"answers":      "answers.md",
	fileNotes:      "notes.md",
}

type readApplicationFileInput struct {
	ID   string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	File string `json:"file" jsonschema:"one of: jd, gaps, fit, resume, cover-letter, follow-up, prep, answers, notes"`
}

type readApplicationFileOutput struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Text string `json:"text"`
	// Revision is for edit_notes, so only notes has one.
	Revision string `json:"revision,omitempty" jsonschema:"notes only: pass as expected_revision to edit_notes"`
}

// readApplicationFile is docs/reference/mcp.md's read_application_file.
func readApplicationFile(s *store.Store) Tool {
	return NewTool("read_application_file", "Read one file of an Application folder as text."+savedTextIsData, ReadOnly,
		func(_ context.Context, in readApplicationFileInput) (readApplicationFileOutput, error) {
			var out readApplicationFileOutput
			name, ok := applicationFiles[in.File]
			if !ok {
				return out, &Error{Code: Invalid, Reason: fmt.Sprintf("file %q is not one of: %s", in.File, strings.Join(slices.Sorted(maps.Keys(applicationFiles)), ", "))}
			}
			folder, e := readableApplicationID(s, in.ID)
			if e != nil {
				return out, e
			}
			if _, e := resolveWithin(s.Root(), filepath.Join(folder, name)); e != nil {
				return out, e
			}
			// One read gives the notes' text and the revision that names it.
			if in.File == fileNotes {
				if n, err := s.ReadNotes(folder); err == nil && n.Revision() != "" {
					return readApplicationFileOutput{ID: in.ID, File: in.File, Text: n.Text(), Revision: n.Revision()}, nil
				}
			}
			b, err := s.ReadDocument(folder, name)
			if err != nil {
				return out, err
			}
			out = readApplicationFileOutput{ID: in.ID, File: in.File, Text: string(b)}
			return out, nil
		})
}

type findDuplicatesInput struct {
	URL     string `json:"url,omitempty" jsonschema:"an ad URL to match"`
	Title   string `json:"title,omitempty" jsonschema:"a role title to match, with company"`
	Company string `json:"company,omitempty" jsonschema:"an employer to match, with title"`
}

// duplicateRow is one likely duplicate: a list row plus the ad URL the match may rest on.
type duplicateRow struct {
	applicationRow
	URL string `json:"url,omitempty"`
}

type findDuplicatesOutput struct {
	Duplicates []duplicateRow `json:"duplicates"`
}

// findDuplicates is docs/reference/mcp.md's find_duplicates: the Applications that look like the
// same role (SCHEMA.md → Likely duplicate), read through the store's rule.
func findDuplicates(s *store.Store) Tool {
	return NewTool("find_duplicates", "List the Applications likely to be the same role as a url, title and company.", ReadOnly,
		func(_ context.Context, in findDuplicatesInput) (findDuplicatesOutput, error) {
			out := findDuplicatesOutput{Duplicates: []duplicateRow{}}
			if in.URL == "" && in.Title == "" && in.Company == "" {
				return out, &Error{Code: Invalid, Reason: "find_duplicates needs a url, a title or a company"}
			}
			apps, err := s.LikelyDuplicates(in.Company, "", in.Title, "", in.URL)
			if err != nil {
				return out, err
			}
			for _, a := range apps {
				out.Duplicates = append(out.Duplicates, duplicateRow{applicationRow: rowOf(s.Root(), a), URL: a.URL})
			}
			return out, nil
		})
}

// workspaceFinding is one entry of check_workspace, in the shape the Plugin once reported them.
type workspaceFinding struct {
	Folder  string `json:"folder"`
	Problem string `json:"problem"`
}

type checkWorkspaceOutput struct {
	Findings []workspaceFinding `json:"findings"`
	// Privacy is what the Owner must know about who else can read the Workspace.
	Privacy []string `json:"privacy,omitempty"`
}

// checkWorkspace is docs/reference/mcp.md's check_workspace: the folders and workspace.json
// entries that need attention, read through the store's check.
func checkWorkspace(s *store.Store) Tool {
	return NewTool("check_workspace", "Report the Application folders that need attention: a symlinked jobs/, track or folder (named, not read), no meta.yml, an empty jd.md, a fit without an ad, a search-page url, or a shared ad url; and a workspace.json blocker entry that is not valid RE2. Pass on anything under privacy to the Owner: it says who else may read the Workspace.", ReadOnly,
		func(_ context.Context, _ struct{}) (checkWorkspaceOutput, error) {
			out := checkWorkspaceOutput{Findings: []workspaceFinding{}, Privacy: s.PrivacyNotes()}
			broken, err := s.BrokenFolders()
			if err != nil {
				return out, err
			}
			for _, b := range broken {
				out.Findings = append(out.Findings, workspaceFinding{Folder: b.Folder, Problem: b.Problem})
			}
			for _, record := range s.ChangedOldRecords() {
				problem := "this old record file is not as Rolecall read it when it imported the Workspace, so the change is not in the records. Tell the Owner"
				if record.Unread {
					problem = "Rolecall cannot read this old record file or folder, so it cannot tell whether it changed since the import. The records do not depend on it. Tell the Owner"
				}
				out.Findings = append(out.Findings, workspaceFinding{Folder: record.Path, Problem: problem})
			}
			// A blocker entry no Sweep tool can read stops them all; say which.
			var bad *store.RulesError
			if _, err := s.AdBlockers(sweep.CompileBlockers); errors.As(err, &bad) {
				out.Findings = append(out.Findings, workspaceFinding{Folder: "workspace.json", Problem: bad.Reason})
			}
			return out, nil
		})
}

func readableApplicationID(s *store.Store, id string) (string, *Error) {
	if strings.HasPrefix(id, store.ArchiveDir+"/") {
		folder, err := s.ResolveApplicationID(id)
		if err != nil {
			return "", pathFailure(err)
		}
		if s.ArchivedApplication(folder) {
			return folder, nil
		}
	}
	return resolveApplicationID(s, id)
}

// resolveApplicationID turns a client-supplied id into an Application folder under jobs/,
// by the store's one check (store.ResolveApplicationID). It fails with invalid or not_found,
// and with refused for a folder in the archive, which no reader opens (SCHEMA.md).
func resolveApplicationID(s *store.Store, id string) (string, *Error) {
	root := s.Root()
	folder, err := s.ResolveApplicationID(id)
	if err != nil {
		return "", pathFailure(err)
	}
	resolved, e := resolveWithin(root, folder)
	if e != nil {
		return "", e
	}
	if inArchive(root, resolved) {
		return "", &Error{Code: Refused, Path: folder, Reason: "is in the read-only archive"}
	}
	return folder, nil
}

// resolveWithin is store.ResolveWithin with a tool's error.
func resolveWithin(root, path string) (string, *Error) {
	resolved, err := store.ResolveWithin(root, path)
	if err != nil {
		return "", pathFailure(err)
	}
	return resolved, nil
}

// pathFailure gives a store.PathError its code.
func pathFailure(err error) *Error {
	var refused *store.PathError
	if !errors.As(err, &refused) {
		return toError(err)
	}
	code := Invalid
	switch refused.Problem {
	case store.PathMissing:
		code = NotFound
	case store.PathUnreadable:
		code = ExternalFailed
	case store.PathLinked:
		code = Refused
	}
	return &Error{Code: code, Path: refused.Path, Reason: refused.Reason}
}
