package sweep

// How far each Source's search results can be trusted: when it was last searched, what came
// of it, and whether the Owner has compared a hand search with the site.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The labels a Source can carry. Every Source has exactly one.
const (
	// LabelChecked is an api Source each of whose boards Rolecall last read successfully.
	LabelChecked = "Checked by Rolecall"
	// LabelUnconfirmed is any other Source the Owner has not confirmed.
	LabelUnconfirmed = "Unconfirmed"
	// LabelConfirmed is a hand-search Source the Owner compared with the site.
	LabelConfirmed = "Confirmed by you"
	// LabelCheckAgain is a confirmation that is too old, or whose Source has changed.
	LabelCheckAgain = "Check again"
)

// confirmationDays is how many days a confirmation lasts.
const confirmationDays = 30

// Trust is a Source's label and the searches behind it. Days are local, YYYY-MM-DD, and ""
// for never.
type Trust struct {
	Label string
	// ConfirmedOn is the day the Owner confirmed it, kept when the label is LabelCheckAgain.
	ConfirmedOn string
	// Boards are an api Source's boards, in the registry's order. Only they say when an api
	// Source was read.
	Boards []BoardTrust
	// SearchedOn is the last search by hand, blocked ones included, and SucceededOn the last
	// that worked. Found is how many roles passed the Owner's rules then, nil when that was
	// not recorded.
	SearchedOn, SucceededOn string
	Found                   *int
	// Problem is what stopped a search in the newest run that names the Source, or "".
	Problem string
	// Search is the last search by hand that worked, or nil.
	Search *HandSearch
}

// labelText is the label as the report and a line of text give it.
func (t Trust) labelText() string {
	if t.Label == LabelConfirmed {
		return t.Label + ", " + t.ConfirmedOn
	}
	return t.Label
}

// BoardTrust is when one board of an api Source was last read.
type BoardTrust struct {
	Target                  string
	SearchedOn, SucceededOn string
	// Found is nil when it was never read.
	Found   *int
	Problem string
}

// HandSearch is one recorded search by hand, as text to show: each value is one bounded line.
type HandSearch struct {
	// ID names this search among all the recorded ones.
	ID                    string
	Date, Query, Location string
	// Count is what the client reported, and SiteTotal the total the site showed, if any.
	Count     int
	SiteTotal *int
	// ResultsURL is an http or https address, or "".
	ResultsURL string
	// Jobs are the roles that passed the Owner's rules. JobsRecorded is false for a search
	// recorded without them, whose Count may be of every role the site showed.
	Jobs         []ManualJob
	JobsRecorded bool
	// Address is the AddressKey the Source had when it was searched.
	Address string
}

// NotConfirmable says what a hand-search Source needs before the Owner can confirm it, or "".
func (src ListedSource) NotConfirmable() string {
	switch last := src.Trust.Search; {
	case src.Type == store.SourceAPI:
		return "Rolecall reads this job board itself, so there is nothing to confirm."
	case last == nil:
		return "No search of this job board is recorded yet. Ask your AI client to search it and record the results, then check it here."
	case last.ResultsURL == "":
		return "The last recorded search has no link to its results, so there is nothing to compare. Ask your AI client to search again and record the results link."
	case last.Address != src.AddressKey():
		return "This job board’s address, search link or type has changed since the last recorded search. Ask your AI client to search it again."
	}
	return ""
}

// trustRecords is every record that Trust is worked out from, read once.
type trustRecords struct {
	hand      map[string]handRecord
	boards    map[string]map[string]store.BoardRead
	confirmed map[string]store.SourceConfirmation
	today     time.Time
}

func readTrust(s *store.Store, now time.Time) (trustRecords, error) {
	out := trustRecords{hand: handRecords(s.ManualSweeps()), today: store.Today(now)}
	var err error
	if out.boards, err = s.BoardReads(); err != nil {
		return out, err
	}
	out.confirmed, err = s.SourceConfirmations()
	return out, err
}

func (r trustRecords) of(src ManualSource) Trust {
	if src.Type == store.SourceAPI {
		return r.api(src)
	}
	hand := r.hand[store.SourceNameKey(src.Name)]
	out := Trust{Label: LabelUnconfirmed, SearchedOn: hand.searchedOn, Problem: hand.problem, Search: hand.last}
	if hand.last != nil {
		out.SucceededOn = hand.last.Date
		if hand.last.JobsRecorded || hand.last.Count == 0 {
			out.Found = &hand.last.Count
		}
	}
	if src.LastSwept > out.SucceededOn { // the baseline, which has no count
		out.SucceededOn, out.Found = src.LastSwept, nil
	}
	out.SearchedOn = max(out.SearchedOn, out.SucceededOn)
	c, ok := r.confirmed[store.SourceNameKey(src.Name)]
	if !ok {
		return out
	}
	out.Label, out.ConfirmedOn = LabelConfirmed, c.On
	day, err := time.Parse(time.DateOnly, c.On)
	if err != nil || c.Changed || c.Address != src.AddressKey() || r.today.After(day.AddDate(0, 0, confirmationDays)) {
		out.Label = LabelCheckAgain
	}
	return out
}

func (r trustRecords) api(src ManualSource) Trust {
	out := Trust{Label: LabelChecked}
	day := func(at time.Time) string {
		if at.IsZero() {
			return ""
		}
		return at.Local().Format(time.DateOnly)
	}
	for _, target := range src.Targets {
		read, ok := r.boards[src.Platform][target]
		board := BoardTrust{Target: target, SearchedOn: day(read.At), SucceededOn: day(read.SucceededAt), Problem: line(read.Problem, MaxField)}
		if board.SucceededOn != "" {
			board.Found = &read.Found
		}
		if !ok || board.SucceededOn == "" || board.Problem != "" {
			out.Label = LabelUnconfirmed
		}
		out.Boards = append(out.Boards, board)
	}
	if len(src.Targets) == 0 {
		out.Label = LabelUnconfirmed
	}
	return out
}

// boardRead is h as RecordBoardReads keeps it.
func (h SourceHealth) boardRead(now time.Time) store.BoardRead {
	out := store.BoardRead{At: now, Problem: line(h.Note, MaxField), Found: h.Found}
	if h.OK {
		out.SucceededAt = now
		if h.Incomplete == nil {
			out.Problem = "" // the note is not about a job left out
		}
	}
	return out
}

func boardReads(health []SourceHealth, now time.Time) map[string]map[string]store.BoardRead {
	out := map[string]map[string]store.BoardRead{}
	for _, h := range health {
		if out[h.Platform] == nil {
			out[h.Platform] = map[string]store.BoardRead{}
		}
		out[h.Platform][h.Target] = h.boardRead(now)
	}
	return out
}

// IncompleteError says a board was read, but some of its jobs were not. The Candidates
// returned with it are good.
type IncompleteError struct {
	// Missing is how many jobs were not read, or 0 when the board did not say.
	Missing int
	Reason  string
}

func (e *IncompleteError) Error() string {
	switch e.Missing {
	case 0:
		return "some jobs missing: " + e.Reason
	case 1:
		return "1 job missing: " + e.Reason
	}
	return fmt.Sprintf("%d jobs missing: %s", e.Missing, e.Reason)
}

// incomplete takes an IncompleteError out of a collector's error.
func incomplete(err error) (*IncompleteError, error) {
	var short *IncompleteError
	if errors.As(err, &short) {
		return short, nil
	}
	return nil, err
}

// handRecord is what the recorded runs say of one Source.
type handRecord struct {
	at         time.Time // the newest run that names it
	searchedOn string
	problem    string
	last       *HandSearch
	lastAt     time.Time
}

// savedResult is one result of a recorded run as it is read back. A value of the wrong type
// reads as not given, except for the two that say what the result is.
type savedResult struct {
	Source     *string         `json:"source"`
	Status     *string         `json:"status"`
	Query      json.RawMessage `json:"query"`
	Location   json.RawMessage `json:"location"`
	Count      json.RawMessage `json:"count"`
	Note       json.RawMessage `json:"note"`
	ResultsURL json.RawMessage `json:"results_url"`
	SiteTotal  json.RawMessage `json:"site_total"`
	Jobs       json.RawMessage `json:"jobs"`
	Address    json.RawMessage `json:"source_address"`
}

// lenient is raw as a T, or T's zero value when it is not one.
func lenient[T any](raw json.RawMessage) T {
	var out T
	if json.Unmarshal(raw, &out) != nil {
		var none T
		return none
	}
	return out
}

// handRecords reads the recorded runs, by SourceNameKey. A damaged run is skipped whole. The
// files are the Workspace's own, yet what they hold came from a client that read web pages,
// so every text is cleaned and every address checked again.
func handRecords(runs [][]byte) map[string]handRecord {
	out := map[string]handRecord{}
	for _, data := range runs {
		var run struct {
			RecordedAt json.RawMessage `json:"recorded_at"`
			Date       string          `json:"date"`
			Results    []savedResult   `json:"results"`
		}
		if json.Unmarshal(data, &run) != nil || slices.ContainsFunc(run.Results, func(r savedResult) bool {
			return r.Status == nil || *r.Status == ManualSearched && r.Source == nil
		}) {
			continue
		}
		day, err := time.Parse("2006-1-2", run.Date)
		if err != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, lenient[string](run.RecordedAt))
		if err != nil {
			at = day
		}
		sum := sha256.Sum256(data)
		for i, r := range run.Results {
			if r.Source == nil {
				continue
			}
			key := store.SourceNameKey(*r.Source)
			rec := out[key]
			if at.After(rec.at) {
				rec.at, rec.problem = at, ""
			}
			date := day.Format(time.DateOnly)
			if *r.Status != ManualSkipped {
				rec.searchedOn = max(rec.searchedOn, date)
			}
			if *r.Status != ManualSearched {
				if at.Equal(rec.at) {
					rec.problem = line(*r.Status+" on "+date+": "+lenient[string](r.Note), MaxField)
				}
			} else if !at.Before(rec.lastAt) {
				rec.lastAt, rec.last = at, r.search(fmt.Sprintf("%s-%d", hex.EncodeToString(sum[:8]), i), date)
			}
			out[key] = rec
		}
	}
	return out
}

// search is a result that was searched, as text to show.
func (r savedResult) search(id, date string) *HandSearch {
	out := &HandSearch{ID: id, Date: date,
		Query: line(lenient[string](r.Query), MaxField), Location: line(lenient[string](r.Location), MaxField),
		Count: max(0, lenient[int](r.Count)), Address: lenient[string](r.Address)}
	if address := lenient[string](r.ResultsURL); linkProblem(address) == "" {
		out.ResultsURL = address
	}
	if total := lenient[*int](r.SiteTotal); total != nil && *total >= 0 {
		out.SiteTotal = total
	}
	jobs := lenient[[]ManualJob](r.Jobs)
	out.JobsRecorded = jobs != nil
	for _, job := range jobs[:min(len(jobs), MaxManualJobs)] {
		job.Title, job.Company = line(job.Title, MaxField), line(job.Company, MaxField)
		if linkProblem(job.URL) != "" {
			job.URL = ""
		}
		out.Jobs = append(out.Jobs, job)
	}
	return out
}
