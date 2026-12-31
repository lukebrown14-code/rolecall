package mcp

import (
	"bytes"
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

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// writer is the write half of the tool table (docs/reference/mcp.md). permissions.go says what each
// tool may write; the store does the writing.
//
// The SDK runs a session's calls in parallel, and each of these reads, decides and then
// writes: two captures of one ad would both find no duplicate. So they take turns, with
// apply_rules and the builds too (writerFor gives them all the same writer). Another program
// can write as well, so a call whose turn it is also takes the Workspace lock.
type writer struct {
	store *store.Store
	turn  turn
	// asks are the changes put to the Owner that wait for an answer (approvals.go).
	asks *asks
}

// turn holds one value while a call writes. It is a sync.Locker for the builds. A call
// waits for those before it however long they take; only the wait for other programs, which
// is store.Exclusively's, has a limit.
type turn chan struct{}

func (t turn) Lock()   { t <- struct{}{} }
func (t turn) Unlock() { <-t }

// errWriteCancelled is what a call cancelled while it waited to write returns.
var errWriteCancelled = &Error{Code: ExternalFailed, Reason: "the call was cancelled before anything was written"}

// exclusively runs change, on a writer that has the Workspace to itself, when it is this
// call's turn. One cancelled while it waited writes nothing.
func (w *writer) exclusively(ctx context.Context, change func(*writer) error) error {
	select {
	case w.turn <- struct{}{}:
		defer w.turn.Unlock()
	case <-ctx.Done():
		return errWriteCancelled
	}
	err := w.store.Exclusively(ctx, func(s *store.Store) error { return change(&writer{store: s.AsHarness(), turn: w.turn, asks: w.asks}) })
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return errWriteCancelled
	}
	return err
}

// replacing is the Store to replace a file of the Workspace through: it keeps the version
// that was there, and says in previous where, relative to the Workspace.
func (w *writer) replacing(previous *string) *store.Store {
	root := w.store.Root()
	return w.store.KeepingPrevious(func(path string) {
		if rel, err := filepath.Rel(root, path); err == nil {
			path = rel
		}
		*previous = filepath.ToSlash(path)
	})
}

// keepsPrevious ends the description of each tool that replaces a file through replacing.
const keepsPrevious = " The version replaced is kept in .previous/ beside the file, one copy that this session's own rewrites do not push out; " +
	"previous in the result says where, so tell the Owner when it was theirs."

// writers holds the one writer of each Store, so that Tools and BuildTools, which are
// made apart, take turns on the same lock.
var writers sync.Map

// Its Store records the versions it writes as the Harness's, never the Owner's.
func writerFor(s *store.Store) *writer {
	w, _ := writers.LoadOrStore(s, &writer{store: s.AsHarness(), turn: make(turn, 1), asks: newAsks()})
	return w.(*writer)
}

func writeTools(w *writer) []Tool {
	return []Tool{
		writeTool(w, "capture_lead", "Save a job ad as a new Lead: its record, folder and jd.md. For a web ad, call fetch_ad and send its ad_ref in place of jd_markdown and jd_completeness: "+
			"the text it read is saved whole, with url, title, company, posted and closes where you leave them out, and what you give wins. It makes no web request. "+
			"Otherwise send the pasted text as jd_markdown. Refused, saying why, when a saved Application is likely the same role, "+
			"or when the ad is past the Search rules' age limit or applicant cap, or its title matches an excluded word. allow_duplicate and ignore_search_rules override those, "+
			"only when the Owner asked for this ad to be saved anyway, and no Search rule dismisses it afterwards. Pass on any warnings to the Owner. "+
			textLimits+" jd_markdown takes at most "+markdownLimit+".",
			Additive, (*writer).captureLead),
		writeTool(w, "update_application", "Change fields of one Application. Pass expected_revision from get_application to refuse stale edits. "+
			"Keys: "+strings.Join(slices.Sorted(maps.Keys(updateRules)), ", ")+". null clears an optional one. "+textLimits+" "+
			"Write the salary_* keys only with what the Owner says they gave this employer.",
			Idempotent, (*writer).updateApplication),
		writeTool(w, "update_jd", "Replace the ad's text, jd.md, and say how complete it is, such as when the full ad is found for a blurb. "+
			"The Fit is left as it is; the result says when there is one to assess again. At most "+markdownLimit+"."+keepsPrevious,
			Destructive, (*writer).updateJD),
		writeTool(w, "set_fit", "Record how well the Owner fits a role: the Fit, and the reasoning as fit.md. Refused while jd.md is empty. The reasoning takes at most "+markdownLimit+"."+keepsPrevious,
			Destructive, (*writer).setFit),
		writeTool(w, "write_document", "Replace one Markdown file of an Application: "+strings.Join(agentDocuments, ", ")+". Read one that is there with read_application_file first. At most "+markdownLimit+"."+keepsPrevious,
			Destructive, (*writer).writeDocument),
		writeTool(w, "move_application", "Move an Application to another Status. Only when the Owner asks for it in this session. "+
			"Moving to Applied also saves a copy of what was sent, and is refused while the Documents are not Ready. Only a Lead or a Draft that was never sent can be Dismissed.",
			Destructive, (*writer).moveApplication),
	}
}

// writeTool is NewTool for a tool that writes: run has the Workspace to itself, from its
// first read to its last write (writer.exclusively), so it does nothing slow. This is the one
// place the Owner's Guardrails are checked, in that same turn (writer.guarded).
func writeTool[In, Out any](w *writer, name, description string, effect Effect, run func(*writer, In) (Out, error)) Tool {
	return newTool(name, description, effect, func(ctx context.Context, req *sdk.CallToolRequest, in In) (out Out, question *questionResult, err error) {
		ran := false
		question, err = w.guarded(ctx, req, name, in, func(w *writer) (err error) {
			out, err = run(w, in)
			ran = err == nil
			return err
		})
		// What the end of the write says is about all of the change that run made.
		if result, ok := any(&out).(interface{ made(error) error }); ok && ran {
			err = result.made(err)
		}
		return out, question, err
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
	folder, e := writableApplication(w.store, id)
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

// applicationAt runs under the write tool's Workspace lock, so a
// successful comparison stays valid until the change is committed.
func (w *writer) applicationAt(id, expected string) (store.Application, error) {
	a, err := w.application(id)
	if err == nil && expected != "" && a.Revision != expected {
		return store.Application{}, &Error{Code: Refused, Path: a.Folder, Reason: "Application changed since you read it. Read get_application again before editing"}
	}
	return a, err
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
	CoverLetterRequirement string   `json:"cover_letter_requirement,omitempty" jsonschema:"required if the employer requires it, requested if the Owner wants it, omitted if neither, unclear if you cannot tell"`
	Title                  string   `json:"title,omitempty" jsonschema:"the role title as advertised; required with jd_markdown, else taken from ad_ref when left out"`
	Company                string   `json:"company,omitempty" jsonschema:"the real employer; for an agency ad, the client; required with jd_markdown, else taken from ad_ref when left out"`
	Track                  string   `json:"track" jsonschema:"one of the Workspace's Tracks (rolecall://settings)"`
	URL                    string   `json:"url,omitempty" jsonschema:"the ad's own address, not a page of search results; leave out when it has none"`
	JDMarkdown             string   `json:"jd_markdown,omitempty" jsonschema:"the ad's text, word for word, as Markdown. Leave out when sending ad_ref; required by the other tools that take these fields"`
	JDCompleteness         string   `json:"jd_completeness,omitempty" jsonschema:"what jd_markdown holds: full, summary or blurb; required with jd_markdown, left out with ad_ref"`
	AggregatorURL          string   `json:"aggregator_url,omitempty" jsonschema:"the listing the ad was found on, when url is the employer's own posting"`
	Closes                 string   `json:"closes,omitempty" jsonschema:"the close date, YYYY-MM-DD"`
	ClosesUnclear          bool     `json:"closes_unclear,omitempty" jsonschema:"the ad has a close date that could not be read; leave closes out"`
	Posted                 string   `json:"posted,omitempty" jsonschema:"when the ad was posted, YYYY-MM-DD"`
	PostedLabel            string   `json:"posted_label,omitempty" jsonschema:"the age exactly as the site shows it, such as 14d ago"`
	Applicants             *float64 `json:"applicants,omitempty" jsonschema:"the applicant count the site shows"`
	Source                 string   `json:"source,omitempty" jsonschema:"the Source registry name it was found on"`
	SearchQuery            string   `json:"search_query,omitempty" jsonschema:"the search that found it"`
	Location               string   `json:"location,omitempty" jsonschema:"where the role is, as the ad states it, such as Melbourne, VIC; leave out when the ad does not say"`
	WorkArrangement        string   `json:"work_arrangement,omitempty" jsonschema:"on-site, hybrid or remote, only as the ad states it"`
	Recruiter              string   `json:"recruiter,omitempty" jsonschema:"the agency that posted the ad, when it is not the employer"`
	EmploymentType         string   `json:"employment_type,omitempty" jsonschema:"permanent, contract, fixed-term, casual or part-time"`
	TermMonths             *float64 `json:"term_months,omitempty" jsonschema:"the contract or fixed term's length in months"`
	Extension              string   `json:"extension,omitempty" jsonschema:"yes, no or possible"`
	Sponsorship            string   `json:"sponsorship,omitempty" jsonschema:"what the ad says about visa sponsorship: offered, not-offered or unknown"`
	PayMin                 *float64 `json:"pay_min,omitempty" jsonschema:"the lowest pay the ad states"`
	PayMax                 *float64 `json:"pay_max,omitempty" jsonschema:"the highest pay the ad states"`
	PayUnit                string   `json:"pay_unit,omitempty" jsonschema:"hour, day, week, month or year"`
	Currency               string   `json:"currency,omitempty" jsonschema:"ISO 4217 code, such as AUD"`
	// The two overrides are options of the call, not meta.yml keys.
	AllowDuplicate    bool `json:"allow_duplicate,omitempty" jsonschema:"save the ad although a saved Application is likely the same role or came from the same listing; set only when the Owner asked for this ad to be saved anyway"`
	IgnoreSearchRules bool `json:"ignore_search_rules,omitempty" jsonschema:"save the ad although it is past the Search rules' age limit or applicant cap, or its title matches an excluded word; set only when the Owner asked for this ad to be saved anyway"`

	AdRef string `json:"ad_ref,omitempty" jsonschema:"capture_lead only: the reference fetch_ad returned, to save the text it read"`
	// from is the kept ad AdRef named, once useKeptAd has filled the fields from it.
	from *keptAd
}

// The arguments of capture_lead that are not meta.yml keys.
const (
	argumentAllowDuplicate    = "allow_duplicate"
	argumentIgnoreSearchRules = "ignore_search_rules"
)

type captureLeadOutput struct {
	ID             string   `json:"id" jsonschema:"the new Application folder, relative to jobs/"`
	JDCompleteness string   `json:"jd_completeness,omitempty" jsonschema:"what was recorded for the text of ad_ref; left out when it cannot be told"`
	Warnings       []string `json:"warnings,omitempty"`
}

// made is warned.made for a result with a list of warnings.
func (o *captureLeadOutput) made(err error) error {
	if !store.Made(err) {
		return err
	}
	o.Warnings = append(o.Warnings, err.Error())
	return nil
}

// fields are the meta.yml keys the client gave: all of the input but the ad's text and the
// overrides.
func (in captureLeadInput) fields() (map[string]any, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = json.Unmarshal(b, &out)
	for _, argument := range []string{argumentJD, argumentAllowDuplicate, argumentIgnoreSearchRules, argumentAdRef} {
		delete(out, argument)
	}
	return out, err
}

// captureLead is docs/reference/mcp.md's capture_lead.
func (w *writer) captureLead(in captureLeadInput) (captureLeadOutput, error) {
	var out captureLeadOutput
	var notes []string
	if in.AdRef != "" {
		var err error
		if notes, err = w.useKeptAd(&in); err != nil {
			return out, err
		}
	}
	keys, err := w.captureFields(in)
	if err != nil {
		return out, err
	}
	// overridden is the refusals the Owner asked to have set aside.
	var overridden []string
	// A redirect or the client can change url, and one saved earlier may hold any address
	// fetch_ad went through.
	var others []string
	if in.from != nil {
		others = append([]string{in.from.Asked, in.from.URL}, in.from.Addresses...)
	}
	same, why, err := w.savedAlready(keys, in.JDMarkdown, others...)
	if err != nil {
		return out, err
	}
	if same != "" {
		id := applicationID(w.store.Root(), same)
		if !in.AllowDuplicate {
			return out, &Error{Code: Refused, Path: same, Reason: why + ", so the ad was not saved again. Use " + id +
				". To save it anyway, ask the Owner first, then set " + argumentAllowDuplicate}
		}
		overridden = append(overridden, argumentAllowDuplicate+": saved although "+id+" "+why)
	}
	now := time.Now()
	broken, warnings, err := w.ruleFindings(keys, in.JDMarkdown, now)
	if err != nil {
		return out, err
	}
	if len(broken) > 0 {
		rules := strings.Join(broken, "; ")
		if !in.IgnoreSearchRules {
			return out, &Error{Code: Refused, Reason: "a Search rule rules it out, so it was not saved (" + rules +
				"). To save it anyway, ask the Owner first, then set " + argumentIgnoreSearchRules}
		}
		overridden = append(overridden, argumentIgnoreSearchRules+": saved although a Search rule rules it out ("+rules+")")
	}
	out.Warnings = warnings
	keys[keyAddedBy] = "agent"
	if len(overridden) > 0 {
		// The Owner chose this ad despite a refusal, so no rule dismisses it (SCHEMA.md).
		keys[keyFilterOverruled] = "true"
	}
	folder, err := w.store.Capture(keys, in.JDMarkdown, now)
	if err != nil {
		return out, about(filepath.Join(w.store.Root(), "jobs", store.TrackFolder(keys[keyTrack])), err)
	}
	out.ID = applicationID(w.store.Root(), folder)
	if in.from != nil {
		out.JDCompleteness = keys[keyJDCompleteness]
		out.Warnings = append(out.Warnings, notes...)
	}
	if len(overridden) > 0 {
		out.Warnings = append(out.Warnings, overridden...)
		out.Warnings = append(out.Warnings, "no Search rule will dismiss "+out.ID+" (filter_overruled)")
	}
	if store.IsSearchURL(keys[keyURL]) {
		out.Warnings = append(out.Warnings, "url is a page of search results, not the ad: find the ad's own address and set it with update_application")
	}
	return out, nil
}

// savedAlready is the folder of a saved Application the ad looks like, and how, or "":
// a likely duplicate (SCHEMA.md), or one captured earlier from the same aggregator
// listing. Either address can be that listing: a client that did not follow it gives it
// as url. others are more addresses the same ad was reached by.
func (w *writer) savedAlready(keys map[string]string, jd string, others ...string) (folder, why string, err error) {
	check := w.store.DuplicateCheck()
	match, err := check.Find(keys, jd)
	for _, address := range others {
		if match != nil || err != nil {
			break
		}
		if address == keys[keyURL] || address == keys[keyAggregatorURL] {
			continue
		}
		other := maps.Clone(keys)
		other[keyURL], other[keyAggregatorURL] = address, ""
		match, err = check.Find(other, jd)
	}
	if err != nil || match == nil {
		return "", "", err
	}
	if match.FromListing {
		return match.Folder, "was captured from the same listing", nil
	}
	return match.Folder, "is likely the same role", nil
}

// ruleFindings is what search_rules says about a Lead before it is saved: past the age
// limit or over the applicant cap is broken, which refuses the Lead, and a borderline age
// is a warning for the Owner. What the ad itself says against it (a blocker, a close date
// gone by) is a warning too, and the Owner decides.
func (w *writer) ruleFindings(keys map[string]string, jd string, now time.Time) (broken, warnings []string, err error) {
	findings, err := w.store.CheckCapture(sweep.CompileBlockers, keys, jd, now)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range findings {
		finding := f.Reason + ": " + f.Note
		switch {
		case f.Certain && (f.Reason == store.FilterExpired || f.Reason == store.FilterApplicantCap || f.Reason == store.FilterTitle):
			broken = append(broken, finding)
		case f.Certain:
			warnings = append(warnings, "check this before spending time on it, "+finding)
		default:
			warnings = append(warnings, "ask the Owner whether to keep it, "+finding)
		}
	}
	return broken, warnings, nil
}

// writableTrack refuses a Track whose folder, or jobs/ itself, leads somewhere else.
func writableTrack(root, track string) *Error {
	jobs := filepath.Join(root, "jobs")
	if _, err := os.Lstat(jobs); err == nil {
		if _, e := resolveWithin(root, jobs); e != nil {
			return e
		}
	}
	return ownPath(root, filepath.Join(jobs, store.TrackFolder(track)), fs.ModeDir)
}

type updateApplicationInput struct {
	ExpectedRevision string         `json:"expected_revision,omitempty" jsonschema:"revision from get_application, refused if the record has changed"`
	ID               string         `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Fields           map[string]any `json:"fields" jsonschema:"Application fields and their new values"`
}

type updateApplicationOutput struct {
	ID      string   `json:"id"`
	Updated []string `json:"updated" jsonschema:"the keys written"`
}

// updateApplication is docs/reference/mcp.md's update_application.
func (w *writer) updateApplication(in updateApplicationInput) (updateApplicationOutput, error) {
	var out updateApplicationOutput
	if len(in.Fields) == 0 {
		return out, &Error{Code: Invalid, Reason: "fields must hold at least one key"}
	}
	keys, err := w.values(updateRules, in.Fields)
	if err != nil {
		return out, err
	}
	a, err := w.applicationAt(in.ID, in.ExpectedRevision)
	if err != nil {
		return out, err
	}
	// What it replaces is kept, for restore_application_version.
	if _, err := w.store.EditApplication(a.Folder, store.ApplicationEdit{Fields: keys}, "update_application"); err != nil {
		return out, about(a.Folder, err)
	}
	return updateApplicationOutput{ID: in.ID, Updated: slices.Sorted(maps.Keys(keys))}, nil
}

type updateJDInput struct {
	ExpectedRevision string `json:"expected_revision,omitempty" jsonschema:"revision from get_application, refused if the record has changed"`
	ID               string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	JDMarkdown       string `json:"jd_markdown" jsonschema:"the ad's whole text, word for word, as Markdown"`
	JDCompleteness   string `json:"jd_completeness" jsonschema:"what jd_markdown holds: full, summary or blurb"`
}

type updateJDOutput struct {
	ID             string `json:"id"`
	JDCompleteness string `json:"jd_completeness"`
	// Fit is the Fit the Application already had, judged on the text this replaced.
	Fit string `json:"fit,omitempty"`
	warned
	Previous string `json:"previous,omitempty" jsonschema:"where the ad's text as it was is kept, relative to the Workspace"`
}

// updateJD is docs/reference/mcp.md's update_jd.
func (w *writer) updateJD(in updateJDInput) (updateJDOutput, error) {
	var out updateJDOutput
	if e := allowedCompleteness(in.JDCompleteness); e != nil {
		return out, e
	}
	if e := allowedMarkdown(argumentJD, in.JDMarkdown); e != nil {
		return out, e
	}
	a, err := w.applicationAt(in.ID, in.ExpectedRevision)
	if err != nil {
		return out, err
	}
	if e := ownPath(w.store.Root(), filepath.Join(a.Folder, applicationFiles["jd"]), 0); e != nil {
		return out, e
	}
	var previous string
	if err := out.made(w.replacing(&previous).ReplaceJD(a.Folder, in.JDMarkdown, in.JDCompleteness)); err != nil {
		return out, about(a.Folder, err)
	}
	out.ID, out.JDCompleteness, out.Fit, out.Previous = in.ID, in.JDCompleteness, a.Fit, previous
	if a.Fit != "" {
		out.warn("the Application already has a Fit, " + a.Fit + ", judged on the earlier text: assess it again with set_fit")
	}
	return out, nil
}

type setFitInput struct {
	ExpectedRevision string `json:"expected_revision,omitempty" jsonschema:"revision from get_application, refused if the record has changed"`
	ID               string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Fit              string `json:"fit" jsonschema:"Strong, Good, Marginal or Poor"`
	Reasoning        string `json:"reasoning_markdown" jsonschema:"why, saved as fit.md; a ## Gaps section lists one gap per bullet"`
}

type setFitOutput struct {
	ID       string `json:"id"`
	Fit      string `json:"fit"`
	Previous string `json:"previous,omitempty" jsonschema:"where fit.md as it was is kept, relative to the Workspace"`
	warned
}

// setFit is docs/reference/mcp.md's set_fit.
func (w *writer) setFit(in setFitInput) (setFitOutput, error) {
	var out setFitOutput
	fit := choiceRule(store.Fits)
	if _, ok := fit.read(in.Fit); !ok {
		return out, &Error{Code: Invalid, Reason: "fit must be " + fit.want}
	}
	a, err := w.applicationAt(in.ID, in.ExpectedRevision)
	if err != nil {
		return out, err
	}
	if !a.JDHasText {
		return out, &Error{Code: Refused, Path: filepath.Join(a.Folder, applicationFiles["jd"]), Reason: "is empty, so there is no ad to judge"}
	}
	if _, err := w.documentPath(a, keyFit, "reasoning_markdown", in.Reasoning); err != nil {
		return out, err
	}
	if err := out.made(w.replacing(&out.Previous).ReplaceFit(a.Folder, markdownBytes(in.Reasoning), in.Fit)); err != nil {
		return setFitOutput{}, about(a.Folder, err)
	}
	out.ID, out.Fit = in.ID, in.Fit
	return out, nil
}

type writeDocumentInput struct {
	ExpectedRevision string `json:"expected_revision,omitempty" jsonschema:"revision from get_application, refused if the record has changed"`
	ID               string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Kind             string `json:"kind" jsonschema:"one of: resume, cover-letter, gaps, follow-up, prep, answers"`
	Markdown         string `json:"markdown" jsonschema:"the whole file"`
}

type writeDocumentOutput struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	warned
	Previous string `json:"previous,omitempty" jsonschema:"where the file as it was is kept, relative to the Workspace"`
}

// writeDocument is docs/reference/mcp.md's write_document.
func (w *writer) writeDocument(in writeDocumentInput) (writeDocumentOutput, error) {
	var out writeDocumentOutput
	if !slices.Contains(agentDocuments, in.Kind) {
		code := Invalid
		if _, known := applicationFiles[in.Kind]; known {
			code = Refused // the ad, the notes or fit.md: files, but not this tool's
		}
		return out, &Error{Code: code, Reason: fmt.Sprintf("kind %q is not one of: %s", in.Kind, strings.Join(agentDocuments, ", "))}
	}
	a, err := w.applicationAt(in.ID, in.ExpectedRevision)
	if err != nil {
		return out, err
	}
	path, err := w.documentPath(a, in.Kind, "markdown", in.Markdown)
	if err != nil {
		return out, err
	}
	// The same text again is only confirmed: a new file time would make its PDF look out of date.
	data := markdownBytes(in.Markdown)
	was, readErr := w.store.ReadBuildFile(path)
	same := readErr == nil && bytes.Equal(was, data)
	if err := out.made(w.replacing(&out.Previous).WriteDocument(a.Folder, applicationFiles[in.Kind], data)); err != nil {
		return writeDocumentOutput{}, about(path, err)
	}
	out.ID, out.Kind = in.ID, in.Kind
	out.warn(pdfWarning(a, in.Kind, !same))
	return out, nil
}

// pdfWarning says that the PDF built from a Document is out of date, or "": a, as it was
// before the write, has one and the text changed, or it was out of date already.
func pdfWarning(a store.Application, kind string, changed bool) string {
	var built, old bool
	switch kind {
	case store.AttachedResume: // the kinds are the names the slots have
		built, old = a.ResumeBuilt, a.ResumeOutOfDate
	case store.AttachedCoverLetter:
		built, old = a.CoverLetterBuilt, a.CoverLetterOutOfDate
	}
	if !old && (!built || !changed) {
		return ""
	}
	return "the PDF of " + applicationFiles[kind] + " in out/ is now out of date: build it again with build_documents before it is sent"
}

// documentPath is where one of applicationFiles is, when it may be replaced with text, the
// client's argument called argument.
func (w *writer) documentPath(a store.Application, file, argument, text string) (string, error) {
	if e := allowedMarkdown(argument, text); e != nil {
		return "", e
	}
	path := filepath.Join(a.Folder, applicationFiles[file])
	if e := ownPath(w.store.Root(), path, 0); e != nil {
		return "", e
	}
	return path, nil
}

// markdownBytes is a client's Markdown as a file holds it: with one newline at the end.
func markdownBytes(text string) []byte { return []byte(strings.TrimRight(text, "\n") + "\n") }

type moveApplicationInput struct {
	ExpectedRevision string `json:"expected_revision,omitempty" jsonschema:"revision from get_application, refused if the record has changed"`
	ID               string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Status           string `json:"status" jsonschema:"Lead, Shortlisted, Draft, Applied, Interviewing, Offer, Accepted, Rejected, Withdrawn or Dismissed"`
	ApplicationID    string `json:"application_id,omitempty" jsonschema:"the employer's reference for this application, recorded with the copy of what was sent (Applied only)"`
	Force            bool   `json:"force,omitempty" jsonschema:"move to Applied although the Documents are not Ready; only when the Owner says so"`
}

// reasonEverSent refuses to dismiss a Lead or Draft whose status_log says otherwise.
const reasonEverSent = "was sent before, by its status_log, so it is not dismissed here. The Owner can dismiss it in Rolecall"

type moveApplicationOutput struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// Moved is false when the Application was already there, and nothing was written.
	Moved     bool `json:"moved"`
	SentSaved bool `json:"sent_saved" jsonschema:"a copy of what was sent was saved in sent/"`
	warned
}

// moveApplication starts a separate session for each call. MCP has no undo tool,
// so dismissal is limited to Leads and Drafts that have never been sent.
func (w *writer) moveApplication(in moveApplicationInput) (moveApplicationOutput, error) {
	var out moveApplicationOutput
	if !slices.Contains(store.Statuses, in.Status) {
		return out, &Error{Code: Invalid, Reason: fmt.Sprintf("status %q is not a Status: %s", in.Status, strings.Join(store.Statuses, ", "))}
	}
	reference, _ := readText(in.ApplicationID)
	if e := allowedLength("application_id", reference, sweep.MaxField); e != nil {
		return out, e
	}
	if reference != "" && in.Status != store.StatusApplied {
		return out, &Error{Code: Invalid, Reason: "application_id is recorded only on a move to Applied"}
	}
	a, err := w.applicationAt(in.ID, in.ExpectedRevision)
	if err != nil {
		return out, err
	}
	if e := ownPath(w.store.Root(), filepath.Join(a.Folder, "out"), fs.ModeDir); e != nil && in.Status == store.StatusApplied {
		return out, e // its PDFs are copied into sent/
	}
	session := tracker.NewSession(w.store, nil)
	var moved store.MoveResult
	if in.Status == store.StatusDismissed {
		// Moving a sent Application back to Lead first does not make it unsent.
		if a.Unsent() && a.EverSent() {
			return out, &Error{Code: Refused, Path: a.Folder, Reason: reasonEverSent}
		}
		moved, err = session.Dismiss(a)
	} else {
		moved, err = session.Move(a, in.Status, tracker.MoveOptions{Force: in.Force, ApplicationID: reference})
	}
	if err != nil {
		return out, about(a.Folder, err)
	}
	out = moveApplicationOutput{ID: in.ID, Status: in.Status, Moved: moved.Wrote, SentSaved: moved.MadeSent}
	if moved.KeptSent {
		out.Warning = "sent/ was already there with the same documents, so it was kept and no new copy was made"
	}
	if moved.SetAside != "" {
		out.Warning = "an earlier sent/ is now in " + moved.SetAside + "/, because its documents are not the ones recorded now. Tell the Owner"
	}
	return out, nil
}

func (w *writer) captureFields(in captureLeadInput) (map[string]string, error) {
	fields, err := in.fields()
	if err != nil {
		return nil, err
	}
	keys, err := w.values(captureRules, fields)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{keyTitle, keyCompany} {
		if keys[key] == "" {
			reason := key + " must be " + wantText
			if in.from != nil {
				reason += "; the page does not state it, so give it"
			}
			return nil, &Error{Code: Invalid, Reason: reason}
		}
	}
	// Text fetch_ad read may be of a completeness it cannot tell, which is left out.
	if in.from == nil || keys[keyJDCompleteness] != "" {
		if e := allowedCompleteness(keys[keyJDCompleteness]); e != nil {
			return nil, e
		}
	}
	if e := allowedMarkdown(argumentJD, in.JDMarkdown); e != nil {
		return nil, e
	}
	if e := writableTrack(w.store.Root(), keys[keyTrack]); e != nil {
		return nil, e
	}
	return keys, nil
}
