package sweep

// Recording a run of manual searches, as manualsweep.py's record does.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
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
)

// ManualResult is the outcome of one search by hand. It is what a caller gives, and what
// jobs/manual-sweeps/ keeps, under SCHEMA.md's names. Count is nil unless it was searched.
type ManualResult struct {
	Source   string `json:"source" jsonschema:"the name of an enabled Source that is searched by hand, as list_sources gives it"`
	Query    string `json:"query" jsonschema:"what was searched for"`
	Location string `json:"location,omitempty" jsonschema:"the place searched, if one was"`
	Status   string `json:"status" jsonschema:"searched, blocked or skipped"`
	Count    *int   `json:"count,omitempty" jsonschema:"how many roles the search showed, 0 included; only for searched, which needs it"`
	Note     string `json:"note,omitempty" jsonschema:"what happened; blocked and skipped need one"`
}

// manualRecord is a result as the file holds it: every key, count null when there is none,
// as manualsweep.py writes it.
type manualRecord struct {
	Source   string `json:"source"`
	Query    string `json:"query"`
	Location string `json:"location"`
	Status   string `json:"status"`
	Count    *int   `json:"count"`
	Note     string `json:"note"`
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
	names := map[string]string{}
	for _, src := range manualSources(view.settings, view.roles, nil) {
		if src.On() {
			names[strings.ToLower(src.Name)] = src.Name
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
func checkManual(r ManualResult, names map[string]string) (manualRecord, string) {
	out := manualRecord{Status: r.Status, Count: r.Count}
	var known bool
	if out.Source, known = names[strings.ToLower(r.Source)]; !known {
		return out, "source is not an enabled Source that is searched by hand; list_sources names them"
	}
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
	switch r.Status {
	case ManualSearched:
		if r.Count == nil || *r.Count < 0 {
			return out, "a searched result needs a count of 0 or more"
		}
	case ManualBlocked, ManualSkipped:
		if r.Count != nil || out.Note == "" {
			return out, "a blocked or skipped result needs a note and no count"
		}
	default:
		return out, "status must be searched, blocked or skipped"
	}
	return out, ""
}
