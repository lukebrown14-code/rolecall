package sweep

// How far each Source's search results can be trusted: when it was last searched, what came
// of it, and whether the Owner has compared a hand search with the site.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	// that worked. Found is how many roles passed the Owner's rules then. Reported is a count
	// that may include roles that did not pass. Both are nil when no count was recorded.
	SearchedOn, SucceededOn string
	Found, Reported         *int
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
	Count     *int
	SiteTotal *int
	// ResultsURL is an http or https address, or "".
	ResultsURL string
	// Jobs are the roles that passed the Owner's rules, and JobsRecorded whether any list was
	// given.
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
	case len(src.sites()) == 0 && src.unlisted:
		return "This job board comes from the role catalogue, which gives no address for it. Rolecall cannot tell whether the results link is on its site, so it stays Unconfirmed."
	case len(src.sites()) == 0:
		return "This job board has no address saved, so Rolecall cannot tell whether the results link is on its site. Add its Listing URL under Edit details, then ask your AI client to search it again."
	case !src.onSite(last.ResultsURL):
		return "The results link goes to " + LinkHost(last.ResultsURL) + ", which is not this job board’s site (" + strings.Join(src.sites(), ", ") + "). Ask your AI client to search again and record a link on the board’s own site."
	}
	return ""
}

// LinkHost is the host an address goes to, as two are compared: lower case, without "www."
// or a trailing dot.
func LinkHost(address string) string {
	u := store.WebURL(address)
	if u == nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), "www.")
}

// sites are the hosts of the Source's own address and search link.
func (src ManualSource) sites() []string {
	var out []string
	for _, address := range []string{src.URL, src.SearchURL} {
		if host := LinkHost(address); host != "" && !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out
}

// onSite reports a link to the Source's own site: the host of its address or search link,
// ignoring "www.", or a subdomain of it. So au.linkedin.example is on www.linkedin.example,
// and neither linkedin.example.other nor notlinkedin.example is.
func (src ManualSource) onSite(link string) bool {
	host := LinkHost(link)
	return slices.ContainsFunc(src.sites(), func(site string) bool {
		return host == site || strings.HasSuffix(host, "."+site)
	})
}

// ErrNotTheSearch refuses to confirm a Source from a search that is no longer its last.
var ErrNotTheSearch = errors.New("a newer search was recorded while this was open, so nothing was confirmed. Compare the one shown now")

// NeedsError refuses to confirm a Source that lacks something: NotConfirmable's words.
type NeedsError struct{ Needs string }

func (e *NeedsError) Error() string { return "nothing was confirmed. " + e.Needs }

// Confirm records that the Owner compared the search with this HandSearch.ID with the site,
// and it matched. Everything is read again under the Workspace lock that the write holds, so
// a search or a change made meanwhile is never confirmed unseen.
func Confirm(ctx context.Context, s *store.Store, name, search string, now time.Time) error {
	return s.Exclusively(ctx, func(s *store.Store) error {
		listing, err := JobBoards(s)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(listing.Sources, func(src ListedSource) bool {
			return store.SourceNameKey(src.Name) == store.SourceNameKey(name)
		})
		if i < 0 {
			return &NeedsError{"There is no such job board now."}
		}
		src := listing.Sources[i]
		if needs := src.NotConfirmable(); needs != "" {
			return &NeedsError{needs}
		}
		if src.Trust.Search.ID != search {
			return ErrNotTheSearch
		}
		return s.ConfirmSource(src.RegistrySource, now)
	})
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
	if last := hand.last; last != nil {
		out.SucceededOn = last.Date
		// Older clients count everything the site showed. The server adds the address
		// even for those calls. Only a separate site total or listed matches disambiguate
		// a positive count. Zero means no matches under either contract.
		if last.Count != nil && *last.Count > 0 && last.SiteTotal == nil && len(last.Jobs) == 0 {
			out.Reported = last.Count
		} else {
			out.Found = last.Count
		}
	}
	if src.LastSwept > out.SucceededOn { // the baseline, which has no count
		out.SucceededOn, out.Found, out.Reported = src.LastSwept, nil, nil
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
	// Confirmed as a hand search, before Rolecall read it: that says nothing of these reads,
	// so it wants checking until Rolecall has read every board since.
	c, confirmed := r.confirmed[store.SourceNameKey(src.Name)]
	again := false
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
		again = again || confirmed && !read.SucceededAt.Truncate(time.Second).After(c.ChangedAt)
		out.Boards = append(out.Boards, board)
	}
	if len(src.Targets) == 0 {
		out.Label = LabelUnconfirmed
	}
	if confirmed && (again || out.Label != LabelChecked) {
		out.Label, out.ConfirmedOn = LabelCheckAgain, c.On
	}
	return out
}

// Partial reports a board that was read, but not all of it.
func (h SourceHealth) Partial() bool { return h.Incomplete != nil || h.TextCut }

// boardRead is h as RecordBoardReads keeps it.
func (h SourceHealth) boardRead(now time.Time) store.BoardRead {
	out := store.BoardRead{At: now, Problem: line(h.Note, MaxField), Found: h.Found}
	if h.OK && !h.Partial() {
		out.SucceededAt = now
		out.Problem = "" // the note is not about a job left out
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
		Address: lenient[string](r.Address)}
	if count := lenient[*int](r.Count); count != nil && *count >= 0 {
		out.Count = count
	}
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
