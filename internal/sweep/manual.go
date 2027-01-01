package sweep

// Recording a run of manual searches.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The status of one manual search.
const (
	ManualSearched = "searched"
	ManualBlocked  = "blocked"
	ManualSkipped  = "skipped"
)

// The most one recorded run takes: its results, and the characters of each text.
const (
	MaxManualResults = 500
	maxManualNote    = 2000
	// MaxManualJobs is the most jobs one search lists.
	MaxManualJobs = 100
)

// ManualResult is the outcome of one search by hand. It is what a caller gives, and what
// jobs/manual-sweeps/ keeps, under SCHEMA.md's names. Count is nil unless it was searched.
// The rest is what the Owner compares with the site; older callers give none of it.
type ManualResult struct {
	Source     string      `json:"source" jsonschema:"the name of an enabled Source that is searched by hand, as list_sources gives it"`
	Query      string      `json:"query" jsonschema:"what was searched for"`
	Location   string      `json:"location,omitempty" jsonschema:"the place searched, if one was"`
	Status     string      `json:"status" jsonschema:"searched, blocked or skipped"`
	Count      *int        `json:"count,omitempty" jsonschema:"how many roles passed the Owner's rules, 0 included; only for searched, which needs it. Give site_total or list matching jobs so a positive count is shown as jobs found. A positive count alone is shown as reported"`
	Note       string      `json:"note,omitempty" jsonschema:"what happened; blocked and skipped need one"`
	ResultsURL string      `json:"results_url,omitempty" jsonschema:"the http or https address of this search's results page, which the Owner opens to compare. The Owner can confirm the Source only from a link on the Source's own site"`
	SiteTotal  *int        `json:"site_total,omitempty" jsonschema:"the total number of results the site showed, if it showed one"`
	Jobs       []ManualJob `json:"jobs,omitempty" jsonschema:"the roles count counts, at most 100; an empty list when there were none"`
}

// ManualJob is one role a search by hand found.
type ManualJob struct {
	Title   string `json:"title" jsonschema:"the title as the site shows it"`
	Company string `json:"company,omitempty" jsonschema:"the employer, if the site names one"`
	URL     string `json:"url,omitempty" jsonschema:"the ad's own http or https address"`
}

// manualRecord is a result as the file holds it: every key, null where nothing was given.
type manualRecord struct {
	Source     string      `json:"source"`
	Query      string      `json:"query"`
	Location   string      `json:"location"`
	Status     string      `json:"status"`
	Count      *int        `json:"count"`
	Note       string      `json:"note"`
	ResultsURL string      `json:"results_url"`
	SiteTotal  *int        `json:"site_total"`
	Jobs       []ManualJob `json:"jobs"`
	// Address is the Source's AddressKey, so a later change of address shows.
	Address string `json:"source_address"`
}

// ManualRun is what RecordManual saved.
type ManualRun struct {
	Path string // the file written
	Date string // the local day it counts as searched on, YYYY-MM-DD
}

// RecordManual checks one run's outcomes against the Sources the Workspace searches by
// hand and saves them as one new file under jobs/manual-sweeps/. One bad result refuses
// the whole run, with an *InputError that names its place in results.
func RecordManual(s *store.Store, results []ManualResult, now time.Time) (ManualRun, error) {
	var out ManualRun
	view, err := viewOf(s)
	if err != nil {
		return out, err
	}
	// The enabled Sources a Sweep lists for the Owner to search, by their lower-case name.
	names := map[string]ManualSource{}
	for _, src := range manualSources(view.settings, view.roles) {
		if src.On() {
			names[strings.ToLower(src.Name)] = src
		}
	}
	if len(results) == 0 || len(results) > MaxManualResults {
		return out, &InputError{fmt.Sprintf("results must hold 1 to %d manual search outcomes", MaxManualResults)}
	}
	records := make([]manualRecord, len(results))
	for i, r := range results {
		record, reason := checkManual(r, names)
		if reason != "" {
			return out, &InputError{fmt.Sprintf("results[%d]: %s", i, reason)}
		}
		records[i] = record
	}

	out.Date = now.Format(time.DateOnly)
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(struct {
		RecordedAt string         `json:"recorded_at"`
		Date       string         `json:"date"`
		Results    []manualRecord `json:"results"`
	}{now.Format("2006-01-02T15:04:05.000000-07:00"), out.Date, records}); err != nil {
		return out, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return out, err
	}
	out.Path, err = s.WriteManualSweep(out.Date+"-"+hex.EncodeToString(id[:])+".json", data.Bytes())
	if errors.Is(err, store.ErrManualSweepTooBig) {
		return out, &InputError{err.Error() + ": record fewer results at once, or shorter notes"}
	}
	return out, err
}

// checkManual is r as it is saved, or why it is refused. names are the Sources it may name.
func checkManual(r ManualResult, names map[string]ManualSource) (manualRecord, string) {
	out := manualRecord{Status: r.Status, Count: r.Count, SiteTotal: r.SiteTotal}
	src, known := names[strings.ToLower(r.Source)]
	if !known {
		return out, "source is not an enabled Source that is searched by hand; list_sources names them"
	}
	out.Source, out.Address = src.Name, src.AddressKey()
	for _, field := range []struct {
		name, value string
		limit       int
		into        *string
	}{
		{"query", r.Query, MaxField, &out.Query},
		{"location", r.Location, MaxField, &out.Location},
		{"note", r.Note, maxManualNote, &out.Note},
	} {
		// The text often comes from a page: drop what the front ends drop.
		*field.into = strings.TrimSpace(store.DisplayText(field.value))
		if utf8.RuneCountInString(*field.into) > field.limit {
			return out, fmt.Sprintf("%s must be at most %d characters", field.name, field.limit)
		}
	}
	if out.Query == "" {
		return out, "query must not be empty"
	}
	if r.ResultsURL != "" {
		if reason := linkProblem(r.ResultsURL); reason != "" {
			return out, "results_url " + reason
		}
		out.ResultsURL = r.ResultsURL
	}
	var reason string
	if out.Jobs, reason = checkManualJobs(r.Jobs); reason != "" {
		return out, reason
	}
	switch r.Status {
	case ManualSearched:
		if r.Count == nil || *r.Count < 0 {
			return out, "a searched result needs a count of 0 or more"
		}
		if *r.Count < len(r.Jobs) {
			return out, "count must be at least the number of jobs listed"
		}
		if r.SiteTotal != nil && *r.SiteTotal < 0 {
			return out, "site_total must be 0 or more"
		}
	case ManualBlocked, ManualSkipped:
		if r.Count != nil || out.Note == "" {
			return out, "a blocked or skipped result needs a note and no count"
		}
		if r.SiteTotal != nil || len(r.Jobs) > 0 {
			return out, "a blocked or skipped result takes no site_total or jobs"
		}
	default:
		return out, "status must be searched, blocked or skipped"
	}
	return out, ""
}

// checkManualJobs is the jobs of one search as they are saved, or why they are refused. A
// list not given stays nil, which is not the same as an empty one.
func checkManualJobs(jobs []ManualJob) ([]ManualJob, string) {
	if len(jobs) > MaxManualJobs {
		return nil, fmt.Sprintf("jobs takes at most %d; count can be higher", MaxManualJobs)
	}
	out := slices.Clone(jobs)
	for i, job := range out {
		out[i].Title = strings.TrimSpace(store.DisplayText(job.Title))
		out[i].Company = strings.TrimSpace(store.DisplayText(job.Company))
		if out[i].Title == "" {
			return nil, fmt.Sprintf("jobs[%d]: title must not be empty", i)
		}
		if utf8.RuneCountInString(out[i].Title) > MaxField || utf8.RuneCountInString(out[i].Company) > MaxField {
			return nil, fmt.Sprintf("jobs[%d]: title and company must be at most %d characters each", i, MaxField)
		}
		if job.URL != "" {
			if reason := linkProblem(job.URL); reason != "" {
				return nil, fmt.Sprintf("jobs[%d]: url %s", i, reason)
			}
		}
	}
	return out, ""
}

// linkProblem is why address is not one the Owner may be given to open, or "". It may be
// hostile: only a plain http or https address with a host, and nothing in it that hides
// where it goes.
func linkProblem(address string) string {
	switch u := store.WebURL(address); {
	case utf8.RuneCountInString(address) > MaxURL:
		return fmt.Sprintf("must be at most %d characters", MaxURL)
	case u == nil || u.Hostname() == "" || u.User != nil,
		strings.ContainsFunc(address, unicode.IsSpace), store.DisplayText(address) != address:
		return "must be a full http:// or https:// address without a user name or spaces"
	}
	return ""
}
