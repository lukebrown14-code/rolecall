package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// writer is the write half of the tool table (docs/mcp.md). permissions.go says what each
// tool may write; the store does the writing.
//
// The SDK runs a session's calls in parallel, and each of these reads, decides and then
// writes: two captures of one ad would both find no duplicate. So they take turns.
type writer struct {
	store *store.Store
	mu    sync.Mutex
}

func writeTools(s *store.Store) []Tool {
	w := &writer{store: s}
	return []Tool{
		writeTool(w, "capture_lead", "Save a job ad as a new Lead: its folder, meta.yml and jd.md. Refused when a saved Application is likely the same role.",
			Additive, w.captureLead),
		writeTool(w, "update_application", "Change some meta.yml keys of one Application. Every other line of the file is kept. "+
			"Keys: "+strings.Join(slices.Sorted(maps.Keys(updateRules)), ", ")+". null clears an optional one. "+
			"Write the salary_* keys only with what the Owner says they gave this employer.",
			Idempotent, w.updateApplication),
		writeTool(w, "set_fit", "Record how well the Owner fits a role: the Fit, and the reasoning as fit.md. Refused while jd.md is empty.",
			Idempotent, w.setFit),
		writeTool(w, "write_document", "Replace one Markdown file of an Application: "+strings.Join(agentDocuments, ", ")+".",
			Idempotent, w.writeDocument),
		writeTool(w, "move_application", "Move an Application to another Status. Only when the Owner asks for it in this session. "+
			"Moving to Applied also saves a copy of what was sent, and is refused while the Documents are not Ready. Only a Lead or a Draft can be Dismissed.",
			Destructive, w.moveApplication),
	}
}

// writeTool is NewTool for a tool that writes: it waits its turn, and a call cancelled
// while it waited writes nothing.
func writeTool[In, Out any](w *writer, name, description string, effect Effect, run func(In) (Out, error)) Tool {
	return NewTool(name, description, effect, func(ctx context.Context, in In) (Out, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if ctx.Err() != nil {
			var none Out
			return none, &Error{Code: ExternalFailed, Reason: "the call was cancelled before anything was written"}
		}
		return run(in)
	})
}

// about is err as the client sees it, naming path when err names none itself.
func about(path string, err error) error {
	e := *toError(err)
	if e.Path == "" {
		e.Path = path
	}
	return &e
}

// application resolves id for a write and reads the Application as it is now.
func (w *writer) application(id string) (store.Application, error) {
	folder, e := writableApplication(w.store.Root(), id)
	if e != nil {
		return store.Application{}, e
	}
	a, err := w.store.Rescan(folder)
	switch {
	case err != nil:
		return store.Application{}, about(folder, err)
	case a == nil:
		return store.Application{}, &Error{Code: NotFound, Path: folder, Reason: reasonMissing}
	case a.Malformed != nil:
		return store.Application{}, about(folder, a.Malformed)
	}
	return *a, nil
}

// values are the meta.yml values of the keys in fields, when rules allow them all.
func (w *writer) values(rules map[string]keyRule, fields map[string]any) (map[string]string, error) {
	keys, err := allowedKeys(rules, fields)
	if err != nil {
		return nil, err
	}
	track, ok := keys[keyTrack]
	if !ok {
		return keys, nil
	}
	tracks, err := w.store.Tracks()
	var list *store.TrackListError
	var path *fs.PathError
	switch {
	case errors.As(err, &list), errors.As(err, &path):
		return nil, err
	case err != nil: // workspace.json does not parse, or is too new
		return nil, &store.ParseError{Path: filepath.Join(w.store.Root(), "workspace.json"), Reason: err}
	}
	return keys, allowedTrack(track, tracks)
}

// captureLeadInput is a new Lead under SCHEMA.md's meta.yml names, which is how its fields
// reach captureRules.
type captureLeadInput struct {
	Title          string   `json:"title" jsonschema:"the role title as advertised"`
	Company        string   `json:"company" jsonschema:"the real employer; for an agency ad, the client"`
	Track          string   `json:"track" jsonschema:"one of the Workspace's Tracks (rolecall://settings)"`
	URL            string   `json:"url,omitempty" jsonschema:"the ad's own address, not a page of search results; leave out when it has none"`
	JDMarkdown     string   `json:"jd_markdown" jsonschema:"the ad's text, word for word, as Markdown"`
	JDCompleteness string   `json:"jd_completeness" jsonschema:"what jd_markdown holds: full, summary or blurb"`
	AggregatorURL  string   `json:"aggregator_url,omitempty" jsonschema:"the listing the ad was found on, when url is the employer's own posting"`
	Closes         string   `json:"closes,omitempty" jsonschema:"the close date, YYYY-MM-DD"`
	ClosesUnclear  bool     `json:"closes_unclear,omitempty" jsonschema:"the ad has a close date that could not be read; leave closes out"`
	Posted         string   `json:"posted,omitempty" jsonschema:"when the ad was posted, YYYY-MM-DD"`
	PostedLabel    string   `json:"posted_label,omitempty" jsonschema:"the age exactly as the site shows it, such as 14d ago"`
	Applicants     *float64 `json:"applicants,omitempty" jsonschema:"the applicant count the site shows"`
	Source         string   `json:"source,omitempty" jsonschema:"the Source registry name it was found on"`
	SearchQuery    string   `json:"search_query,omitempty" jsonschema:"the search that found it"`
	Recruiter      string   `json:"recruiter,omitempty" jsonschema:"the agency that posted the ad, when it is not the employer"`
	EmploymentType string   `json:"employment_type,omitempty" jsonschema:"permanent, contract, fixed-term, casual or part-time"`
	TermMonths     *float64 `json:"term_months,omitempty" jsonschema:"the contract or fixed term's length in months"`
	Extension      string   `json:"extension,omitempty" jsonschema:"yes, no or possible"`
	Sponsorship    string   `json:"sponsorship,omitempty" jsonschema:"what the ad says about visa sponsorship: offered, not-offered or unknown"`
	PayMin         *float64 `json:"pay_min,omitempty" jsonschema:"the lowest pay the ad states"`
	PayMax         *float64 `json:"pay_max,omitempty" jsonschema:"the highest pay the ad states"`
	PayUnit        string   `json:"pay_unit,omitempty" jsonschema:"hour, day, week, month or year"`
	Currency       string   `json:"currency,omitempty" jsonschema:"ISO 4217 code, such as AUD"`
}

type captureLeadOutput struct {
	ID       string   `json:"id" jsonschema:"the new Application folder, relative to jobs/"`
	Warnings []string `json:"warnings,omitempty"`
}

// fields are the meta.yml keys the client gave: all of the input but the ad's text.
func (in captureLeadInput) fields() (map[string]any, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = json.Unmarshal(b, &out)
	delete(out, "jd_markdown")
	return out, err
}

// captureLead is docs/mcp.md's capture_lead.
func (w *writer) captureLead(in captureLeadInput) (captureLeadOutput, error) {
	var out captureLeadOutput
	fields, err := in.fields()
	if err != nil {
		return out, err
	}
	keys, err := w.values(captureRules, fields)
	if err != nil {
		return out, err
	}
	if keys["jd_completeness"] == "" {
		return out, &Error{Code: Invalid, Reason: "jd_completeness must be " + captureRules["jd_completeness"].want}
	}
	if strings.TrimSpace(in.JDMarkdown) == "" {
		return out, &Error{Code: Invalid, Reason: "jd_markdown must be the ad's text"}
	}
	if e := writableTrack(w.store.Root(), keys[keyTrack]); e != nil {
		return out, e
	}
	same, err := w.store.LikelyDuplicates(keys[keyCompany], keys["recruiter"], keys[keyTitle], in.JDMarkdown, keys[keyURL])
	if err != nil {
		return out, err
	}
	if len(same) > 0 {
		return out, &Error{Code: Refused, Path: same[0].Folder, Reason: fmt.Sprintf("is likely the same role, so it was not saved again. Use %s", applicationID(w.store.Root(), same[0].Folder))}
	}
	keys[keyAddedBy] = "agent"
	folder, err := w.store.Capture(keys, in.JDMarkdown, time.Now())
	if err != nil {
		return out, about(filepath.Join(w.store.Root(), "jobs", keys[keyTrack]), err)
	}
	out.ID = applicationID(w.store.Root(), folder)
	if store.IsSearchURL(keys[keyURL]) {
		out.Warnings = append(out.Warnings, "url is a page of search results, not the ad: find the ad's own address and set it with update_application")
	}
	return out, nil
}

// writableTrack refuses a Track whose folder, or jobs/ itself, leads somewhere else.
func writableTrack(root, track string) *Error {
	jobs := filepath.Join(root, "jobs")
	if _, err := os.Lstat(jobs); err == nil {
		if _, e := resolveWithin(root, jobs); e != nil {
			return e
		}
	}
	return ownPath(root, filepath.Join(jobs, track), fs.ModeDir)
}

type updateApplicationInput struct {
	ID     string         `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Fields map[string]any `json:"fields" jsonschema:"meta.yml keys and their new values"`
}

type updateApplicationOutput struct {
	ID      string   `json:"id"`
	Updated []string `json:"updated" jsonschema:"the keys written"`
}

// updateApplication is docs/mcp.md's update_application.
func (w *writer) updateApplication(in updateApplicationInput) (updateApplicationOutput, error) {
	var out updateApplicationOutput
	if len(in.Fields) == 0 {
		return out, &Error{Code: Invalid, Reason: "fields must hold at least one key"}
	}
	keys, err := w.values(updateRules, in.Fields)
	if err != nil {
		return out, err
	}
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	if err := w.store.Patch(a.Folder, keys); err != nil {
		return out, about(a.Folder, err)
	}
	return updateApplicationOutput{ID: in.ID, Updated: slices.Sorted(maps.Keys(keys))}, nil
}

type setFitInput struct {
	ID        string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Fit       string `json:"fit" jsonschema:"Strong, Good, Marginal or Poor"`
	Reasoning string `json:"reasoning_markdown" jsonschema:"why, saved as fit.md; a ## Gaps section lists one gap per bullet"`
}

type setFitOutput struct {
	ID  string `json:"id"`
	Fit string `json:"fit"`
}

// setFit is docs/mcp.md's set_fit. The reasoning is saved first, so a failure between the
// two writes never leaves a verdict with no reasons.
func (w *writer) setFit(in setFitInput) (setFitOutput, error) {
	var out setFitOutput
	fit := choiceRule([]string{store.FitStrong, store.FitGood, store.FitMarginal, store.FitPoor})
	if _, ok := fit.read(in.Fit); !ok {
		return out, &Error{Code: Invalid, Reason: "fit must be " + fit.want}
	}
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	if !a.JDHasText {
		return out, &Error{Code: Refused, Path: filepath.Join(a.Folder, applicationFiles["jd"]), Reason: "is empty, so there is no ad to judge"}
	}
	if err := w.saveMarkdown(a, keyFit, "reasoning_markdown", in.Reasoning); err != nil {
		return out, err
	}
	if err := w.store.Patch(a.Folder, map[string]string{keyFit: in.Fit}); err != nil {
		return out, about(a.Folder, err)
	}
	return setFitOutput{ID: in.ID, Fit: in.Fit}, nil
}

type writeDocumentInput struct {
	ID       string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Kind     string `json:"kind" jsonschema:"one of: resume, cover-letter, gaps, follow-up, prep, answers"`
	Markdown string `json:"markdown" jsonschema:"the whole file"`
}

type writeDocumentOutput struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// writeDocument is docs/mcp.md's write_document.
func (w *writer) writeDocument(in writeDocumentInput) (writeDocumentOutput, error) {
	var out writeDocumentOutput
	if !slices.Contains(agentDocuments, in.Kind) {
		code := Invalid
		if _, known := applicationFiles[in.Kind]; known {
			code = Refused // the ad, the notes or fit.md: files, but not this tool's
		}
		return out, &Error{Code: code, Reason: fmt.Sprintf("kind %q is not one of: %s", in.Kind, strings.Join(agentDocuments, ", "))}
	}
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	if err := w.saveMarkdown(a, in.Kind, "markdown", in.Markdown); err != nil {
		return out, err
	}
	return writeDocumentOutput{ID: in.ID, Kind: in.Kind}, nil
}

// saveMarkdown replaces one of applicationFiles with text, the client's argument called
// argument. Blank text is refused: it would wipe the file.
func (w *writer) saveMarkdown(a store.Application, file, argument, text string) error {
	if strings.TrimSpace(text) == "" {
		return &Error{Code: Invalid, Reason: argument + " must not be empty"}
	}
	path := filepath.Join(a.Folder, applicationFiles[file])
	if e := ownPath(w.store.Root(), path, 0); e != nil {
		return e
	}
	if err := w.store.WriteDocument(a.Folder, applicationFiles[file], []byte(strings.TrimRight(text, "\n")+"\n")); err != nil {
		return about(path, err)
	}
	return nil
}

type moveApplicationInput struct {
	ID            string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Status        string `json:"status" jsonschema:"Lead, Draft, Applied, Interviewing, Offer, Rejected, Withdrawn or Dismissed"`
	ApplicationID string `json:"application_id,omitempty" jsonschema:"the employer's reference for this application, recorded with the copy of what was sent (Applied only)"`
	Force         bool   `json:"force,omitempty" jsonschema:"move to Applied although the Documents are not Ready; only when the Owner says so"`
}

type moveApplicationOutput struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Moved is false when the Application was already there, and nothing was written.
	Moved     bool   `json:"moved"`
	SentSaved bool   `json:"sent_saved" jsonschema:"a copy of what was sent was saved in sent/"`
	Warning   string `json:"warning,omitempty"`
}

// moveApplication is docs/mcp.md's move_application: `rolecall move`, except that only a
// Lead or a Draft can be Dismissed. There is no undo tool, so like that command each call
// is an app.Session of its own.
func (w *writer) moveApplication(in moveApplicationInput) (moveApplicationOutput, error) {
	var out moveApplicationOutput
	if !slices.Contains(store.Statuses, in.Status) {
		return out, &Error{Code: Invalid, Reason: fmt.Sprintf("status %q is not a Status: %s", in.Status, strings.Join(store.Statuses, ", "))}
	}
	reference, _ := readText(in.ApplicationID)
	if reference != "" && in.Status != store.StatusApplied {
		return out, &Error{Code: Invalid, Reason: "application_id is recorded only on a move to Applied"}
	}
	a, err := w.application(in.ID)
	if err != nil {
		return out, err
	}
	if e := ownPath(w.store.Root(), filepath.Join(a.Folder, "out"), fs.ModeDir); e != nil && in.Status == store.StatusApplied {
		return out, e // its PDFs are copied into sent/
	}
	session := app.NewSession(w.store, nil)
	var moved store.MoveResult
	if in.Status == store.StatusDismissed {
		moved, err = session.Dismiss(a)
	} else {
		moved, err = session.Move(a, in.Status, app.MoveOptions{Force: in.Force, ApplicationID: reference})
	}
	if err != nil {
		return out, about(a.Folder, err)
	}
	out = moveApplicationOutput{ID: in.ID, Status: in.Status, Moved: moved.Wrote, SentSaved: moved.MadeSent}
	if moved.KeptSent {
		out.Warning = "sent/ was already there and is unchanged, so it may not match what was sent now"
	}
	return out, nil
}
