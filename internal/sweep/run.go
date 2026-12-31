package sweep

// The Sweep itself: fetch every Source, keep what
// matches a Track and the Search area, drop roles already captured or ruled out by a
// Search rule, flag visa signals and write jobs/sweep-candidates.md. It judges nothing
// else; that is the Harness's triage.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	// DefaultTimeLimit is how long a whole Sweep may run. What has not been fetched by
	// then is reported as failed.
	DefaultTimeLimit = 5 * time.Minute
	// The deadlines of one request: a board, and one optional ad page.
	boardTimeout = 25 * time.Second
	adTimeout    = 20 * time.Second
	// MaxField and MaxURL are the most of each value from a job ad or a server that is kept,
	// in characters. The MCP server holds what a client writes to meta.yml to them too.
	MaxField = 300
	MaxURL   = 2000
)

// Request says what to Sweep.
type Request struct {
	// Track is one Workspace Track to sweep for; "" is all of them.
	Track string
	// Source is one platform to fetch; "" is every Source.
	Source string
	// AllLocations keeps every location, whatever the Search area.
	AllLocations bool
	// Plugin is the Plugin's folder, which holds the gazetteer.
	Plugin string
	// TimeLimit is how long the whole Sweep may run; <= 0 uses DefaultTimeLimit.
	TimeLimit time.Duration
}

// InputError is a Request naming something the Workspace or the Sweep does not have.
type InputError struct{ Reason string }

func (e *InputError) Error() string { return e.Reason }

// Role is a posting the Sweep kept.
type Role struct {
	Candidate
	Tracks  []string
	Matches []Match
	// Favourable and Blockers are the visa and clearance signals in the ad.
	Favourable, Blockers []string
}

// FilteredRole is a posting a Search rule removed.
type FilteredRole struct {
	Title, Company, Reason, Note string
}

// SourceHealth is how one board's fetch went. A failed one is never counted as empty.
type SourceHealth struct {
	Platform, Target string
	OK               bool
	// Count is every job the board listed, and Found those that passed the Owner's rules.
	Count, Found int
	Note         string
	// Incomplete is set when the board was read but some of its jobs were not.
	Incomplete *IncompleteError
	// TextCut is set when the time ran out before every ad's text was read. No job is missing,
	// but the rules that read the text could not judge them all.
	TextCut bool
	// Access says why a fetch failed, in the registry's words.
	Access string
	// first is where its jobs start in what fetchAll returned.
	first int
}

// Result is what a Sweep found.
type Result struct {
	// Report is the path of jobs/sweep-candidates.md.
	Report string
	Tracks []string
	// ToAssess are the roles kept, favourable signals first, then those in the preferred
	// place; Blocked those whose ad asks
	// for something that rules the Owner out.
	ToAssess, Blocked []Role
	Filtered          []FilteredRole
	// Fetched counts every posting read; the rest say why some were not kept.
	Fetched, Known, OffTrack, OutsideArea int
	// Unrecognised counts kept roles whose location names no known place.
	Unrecognised int
	Health       []SourceHealth
	Warnings     []string
}

// noSearchArea is the note a Sweep with no Search area carries.
const noSearchArea = "no Search area set: all locations kept"

// workspaceView is the Workspace as the Sweep and list_sources read it.
type workspaceView struct {
	settings store.SweepSettings
	// tracks are the Workspace's, or the built-in ones when it names none.
	tracks []string
	// roles is nil without jobs/roles.json.
	roles *catalogue
}

func viewOf(s *store.Store) (workspaceView, error) {
	var view workspaceView
	settings, err := s.SweepSettings(CompileBlockers)
	if err != nil {
		return view, err
	}
	view.settings = settings
	catalogue, err := s.ReadSweepCatalogue()
	if err != nil {
		return view, err
	}
	allTracks := settings.Tracks
	if catalogue.Tracks != nil {
		allTracks = catalogue.Tracks
	}
	if len(allTracks) == 0 {
		allTracks = builtInTracks()
	}
	view.tracks = slices.DeleteFunc(slices.Clone(allTracks), func(name string) bool { return catalogue.Paused[name] })
	if catalogue.Data != nil {
		if view.roles, err = parseCatalogue(catalogue.Data, allTracks); err != nil {
			return view, &store.RulesError{Path: catalogue.Path, Reason: err.Error()}
		}
	}
	return view, nil
}

// Run sweeps the Workspace and writes its report. One Source failing does not stop it.
// Cancelling ctx abandons the Sweep and writes nothing. A report that could not be written
// to the Workspace's own jobs/ is refused before anything is fetched.
func (f Fetcher) Run(ctx context.Context, s *store.Store, req Request) (Result, error) {
	var out Result
	if err := s.CheckSweepReport(); err != nil {
		return out, err
	}
	view, err := viewOf(s)
	if err != nil {
		return out, err
	}
	out.Tracks = append([]string{}, view.tracks...)
	if req.Track != "" {
		if !slices.Contains(view.tracks, req.Track) {
			return out, &InputError{"track is not one of: " + strings.Join(view.tracks, ", ")}
		}
		out.Tracks = []string{req.Track}
	}
	if req.Source != "" && !isPlatform(req.Source) {
		return out, &InputError{"source is not a platform: " + strings.Join(PlatformNames(), ", ")}
	}
	places, err := newArea(view.settings.Places, view.settings.Remote, req.Plugin)
	if err != nil && !req.AllLocations {
		return out, err
	}
	// The boards' jobs found count what passes the Owner's own rules, however this one Sweep
	// was narrowed or widened.
	passes := view.passing(places, time.Now())
	if req.AllLocations {
		places = nil
	}
	captured, err := capturedRoles(s)
	if err != nil {
		return out, err
	}
	out.Warnings = view.settings.Warnings
	if len(view.settings.Places) == 0 {
		out.Warnings = append(out.Warnings, noSearchArea)
	}

	var jobs []Candidate
	var health []SourceHealth
	if len(out.Tracks) != 0 {
		jobs, health = f.fetchAll(ctx, sourcePlan(view.settings, view.roles), out.Tracks, view.roles, req)
	} else {
		out.Warnings = append(out.Warnings, "All Tracks are paused")
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	for i, h := range health {
		for k := range jobs[h.first : h.first+h.Count] {
			jobs[h.first+k].registered = view.registered(h.Platform, h.Target)
		}
		health[i].Found = passes(jobs[h.first : h.first+h.Count])
	}
	out.Fetched, out.Health = len(jobs), health
	coverage := coverageRows(view.roles, out.Tracks, health, req.Source)
	now := time.Now()
	if len(health) > 0 {
		if err := s.RecordBoardReads(boardReads(health, now)); err != nil {
			return out, err
		}
	}
	trust, err := readTrust(s, now)
	if err != nil {
		return out, err
	}
	var sources []ListedSource
	if len(out.Tracks) != 0 {
		sources = view.sources(trust)
	}
	sift(&out, jobs, view, places, captured, coverage, now)

	report := renderReport(reportData{
		request: req, result: out, rules: view.settings.Rules, coverage: coverage,
		sources:      sources,
		catalogued:   view.roles != nil,
		noSearchArea: len(view.settings.Places) == 0,
		today:        now.Format(time.DateOnly),
		scannedAt:    now.UTC().Format("2006-01-02 15:04 UTC"),
	})
	out.Report, err = s.WriteSweepReport(report)
	return out, err
}

// fetchAll reads every board of the plan, one request at a time so no host is hurried.
func (f Fetcher) fetchAll(ctx context.Context, plan []planned, tracks []string, roles *catalogue, req Request) ([]Candidate, []SourceHealth) {
	limit := req.TimeLimit
	if limit <= 0 {
		limit = DefaultTimeLimit
	}
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	get := func(url string) (string, error) { return f.Get(runCtx, url, boardTimeout) }
	boardGet := func(url string) (string, error) { return f.GetBoard(runCtx, url, boardTimeout) }
	quiet := func(url string) string { return f.GetQuiet(runCtx, url, adTimeout) }
	wants := func(title string) bool { return len(roles.matchesTrack(title, tracks)) > 0 }
	platforms := Platforms(runCtx, boardGet, get, quiet, wants)

	outOfTime := fmt.Sprintf("the Sweep's %s time limit ran out", limit)
	var jobs []Candidate
	var health []SourceHealth
	for _, p := range plan {
		i := slices.IndexFunc(platforms, func(platform Platform) bool { return platform.Name == p.platform })
		if i < 0 || req.Source != "" && req.Source != p.platform {
			continue
		}
		for _, target := range p.targets {
			h := SourceHealth{Platform: p.platform, Target: target}
			var got []Candidate
			var err error
			switch {
			case ctx.Err() != nil:
				return jobs, health
			case runCtx.Err() != nil:
				err = NewSourceError("not fetched: "+outOfTime, "")
			default:
				got, err = platforms[i].Collect(target)
				h.Incomplete, err = incomplete(err)
			}
			if err != nil {
				var source *SourceError
				h.Access = accessError
				if errors.As(err, &source) {
					h.Access = source.Access
				}
				h.Note = err.Error()
				if runCtx.Err() != nil {
					h.Note = "not fetched: " + outOfTime
				}
				h.Note = line(h.Note, MaxURL)
				health = append(health, h)
				continue
			}
			h.OK, h.Count, h.first = true, len(got), len(jobs)
			switch {
			case h.Incomplete != nil && runCtx.Err() != nil:
				h.Note = line((&IncompleteError{h.Incomplete.Missing, outOfTime}).Error(), MaxURL)
			case h.Incomplete != nil:
				h.Note = line(h.Incomplete.Error(), MaxURL)
			case runCtx.Err() != nil:
				h.TextCut = true
				h.Note = "cut short, so some ads have no text: " + outOfTime
			case p.platform == platformMichaelPage && len(got) > MPMaxAds:
				h.Note = fmt.Sprintf("%d ads over the %d-fetch cap listed without ad text", len(got)-MPMaxAds, MPMaxAds)
			}
			for _, job := range got {
				jobs = append(jobs, cleanCandidate(job))
			}
			health = append(health, h)
		}
	}
	return jobs, health
}

// cleanCandidate makes what a board sent safe to show: one bounded line a value, with no
// control or reordering characters. Content is only searched for signals, never shown.
func cleanCandidate(j Candidate) Candidate {
	j.Title, j.Company, j.Location = line(j.Title, MaxField), line(j.Company, MaxField), line(j.Location, MaxField)
	j.URL, j.Closes, j.Source = line(j.URL, MaxURL), line(j.Closes, MaxField), line(j.Source, MaxField)
	j.TypeHint = line(j.TypeHint, MaxField)
	return j
}

// line is text from outside as one line of at most limit characters.
func line(text string, limit int) string {
	// Cut before the work, so a huge value costs no more than a long one.
	if len(text) > 8*limit {
		text = text[:8*limit]
	}
	text = strings.Join(strings.Fields(store.DisplayText(strings.ToValidUTF8(text, ""))), " ")
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}

// capturedSet is what the Workspace already holds, so a Sweep never offers a role twice.
type capturedSet struct{ urls, roles map[string]bool }

// capturedRoles reads every Application, whatever its Status: a Dismissed one is still a
// role the Owner has dealt with.
func capturedRoles(s *store.Store) (capturedSet, error) {
	out := capturedSet{urls: map[string]bool{}, roles: map[string]bool{}}
	apps, err := s.Scan()
	if err != nil {
		return out, err
	}
	for _, a := range apps {
		// aggregator_url is the listing the same ad was captured from, when url names the
		// employer's own posting; capture_lead would refuse it.
		for _, address := range []string{a.URL, a.AggregatorURL} {
			if key := adURLKey(address); key != "" {
				out.urls[key] = true
			}
		}
		title := store.TitleKey(a.Title)
		if a.Malformed != nil || title == "" {
			continue
		}
		// For an agency ad the employer is the company and the recruiter too.
		for _, employer := range []string{a.Company, a.Recruiter} {
			if company := store.CompanyKey(employer); company != "" {
				out.roles[company+"|"+title] = true
			}
		}
	}
	return out, nil
}

// passing counts the postings of one board that pass the Owner's rules: an active Track, the
// Search area places, the Search rules and the blockers. One the Workspace already holds
// counts, since the board did show it.
func (v workspaceView) passing(places *area, now time.Time) func([]Candidate) int {
	return func(jobs []Candidate) int {
		found, seen := 0, map[string]bool{}
		for _, j := range jobs {
			url, key := adURLKey(j.URL), runKey(j.Company, j.Title)
			if url != "" && seen[url] || seen[key] {
				continue
			}
			seen[key], seen[url] = true, true
			inside, _ := places.judge(j.Location)
			_, ruled := v.settings.Rules.Judge(j.ruleSource(), j.Posted, j.Title, now).Deciding()
			if len(v.roles.matchesTrack(j.Title, v.tracks)) > 0 && inside && !ruled && len(v.settings.Blockers(j.ruleText())) == 0 {
				found++
			}
		}
		return found
	}
}

// ruleText is what the blockers are matched against: the ad, or its title when that is all
// there is.
func (j Candidate) ruleText() string {
	if j.Content == "" {
		return j.Title
	}
	return j.Content
}

// ruleSource is the name a Source's own Search rules are looked up by.
func (j Candidate) ruleSource() string { return cmp.Or(j.registered, j.Source) }

// registered is the name of the first enabled api Source that lists this board, or "".
func (v workspaceView) registered(platform, target string) string {
	for _, src := range v.settings.Sources {
		if src.Type == store.SourceAPI && src.On() && src.Platform == platform && slices.Contains(src.Targets, target) {
			return src.Name
		}
	}
	return ""
}

// adURLKey is the store's ad URL key, or the text itself when it is not a web address.
func adURLKey(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), ".,);")
	if key := store.URLKey(trimmed); key != "" {
		return key
	}
	return trimmed
}

var runNoise = regexp.MustCompile(`(?i)\s+via\s+.*$|\(client undisclosed\)|\b(pty|ltd|limited|inc)\b`)

// runKey is company|title with case, punctuation, "via X" and Pty Ltd noise removed, to
// spot one role listed twice in a run. Unlike the store's TitleKey it keeps a trailing
// "(…)", so two teams' openings stay two roles.
func runKey(company, title string) string {
	clean := func(text string) string { return normaliseTitle(runNoise.ReplaceAllString(text, " ")) }
	return clean(company) + "|" + clean(title)
}

// sift sorts the fetched postings into out, counting why each other one was not kept.
func sift(out *Result, jobs []Candidate, view workspaceView, places *area, captured capturedSet,
	coverage []coverageRow, now time.Time) {
	seen := map[string]bool{}
	count := func(matches []Match, add func(*coverageRow)) {
		for _, m := range matches {
			if i := slices.IndexFunc(coverage, func(r coverageRow) bool { return r.id == m.ID }); i >= 0 {
				add(&coverage[i])
			}
		}
	}
	for _, j := range jobs {
		url, key := adURLKey(j.URL), runKey(j.Company, j.Title)
		if url != "" && seen[url] || seen[key] {
			continue // the same role under two category pages, or on two boards
		}
		seen[key] = true
		if url != "" {
			seen[url] = true
		}
		matches := view.roles.roleMatches(j.Title, out.Tracks)
		count(matches, func(r *coverageRow) { r.matched++ })
		known := !store.IsSearchURL(j.URL) && captured.urls[url] ||
			captured.roles[store.CompanyKey(j.Company)+"|"+store.TitleKey(j.Title)]
		if known {
			count(matches, func(r *coverageRow) { r.known++ })
			out.Known++
			continue
		}
		tracks := view.roles.matchesTrack(j.Title, out.Tracks)
		if len(tracks) == 0 {
			out.OffTrack++
			continue
		}
		inside, recognised := places.judge(j.Location)
		if !inside {
			count(matches, func(r *coverageRow) { r.outside++ })
			out.OutsideArea++
			continue
		}
		// A board gives a posting date, never an age label, so no age is borderline.
		if f, ruled := view.settings.Rules.Judge(j.ruleSource(), j.Posted, j.Title, now).Deciding(); ruled {
			out.Filtered = append(out.Filtered, FilteredRole{Title: j.Title, Company: j.Company, Reason: f.Reason, Note: f.Note})
			continue
		}
		role := Role{Candidate: j, Tracks: tracks, Matches: matches}
		if !recognised {
			out.Unrecognised++
		}
		text := j.ruleText()
		role.Blockers = view.settings.Blockers(text)
		for _, signal := range Scan(text, []Blocker{}, DefaultFavourable) {
			role.Favourable = append(role.Favourable, signal.Label)
		}
		if len(role.Blockers) > 0 {
			count(matches, func(r *coverageRow) { r.blocked++ })
			out.Blocked = append(out.Blocked, role)
			continue
		}
		count(matches, func(r *coverageRow) { r.candidates++ })
		out.ToAssess = append(out.ToAssess, role)
	}
	// Favourable signals (short contracts) float to the top: the visa is moot there. Then
	// come the roles in the preferred place.
	preferred := store.PlaceMatcher(view.settings.PreferredPlace)
	slices.SortStableFunc(out.ToAssess, func(a, b Role) int {
		if x, y := len(a.Favourable) > 0, len(b.Favourable) > 0; x != y {
			if x {
				return -1
			}
			return 1
		}
		if x, y := preferred(a.Location), preferred(b.Location); x != y {
			if x {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Title, b.Title)
	})
}

// coverageRow counts the fetched postings of one role family.
type coverageRow struct {
	id, title, track, priority                   string
	matched, known, outside, blocked, candidates int
	coverage                                     string
}

// coverageRows are the families of the catalogue with nothing counted yet. A source filter
// or failure limits every active family's coverage.
func coverageRows(c *catalogue, tracks []string, health []SourceHealth, sourceFilter string) []coverageRow {
	if c == nil {
		return nil
	}
	partial := sourceFilter != "" || slices.ContainsFunc(health, func(h SourceHealth) bool { return !h.OK || h.Incomplete != nil })
	out := make([]coverageRow, len(c.roles))
	for i, r := range c.roles {
		out[i] = coverageRow{id: r.id, title: r.title, track: r.track, priority: r.priority, coverage: "Fetched boards"}
		switch {
		case !slices.Contains(tracks, r.track) || len(health) == 0:
			out[i].coverage = "Not searched"
		case partial:
			out[i].coverage = "Partial"
		}
	}
	return out
}

// ListedSource is one Source of the registry as a client sees it.
type ListedSource struct {
	ManualSource
	// Fetched is true for a Source a Sweep reads; the others, if enabled, are searched
	// by hand.
	Fetched bool
	// MaxApplicants and MaxPostingAgeDays are the Search rules for this Source; nil and 0
	// are no rule.
	MaxApplicants     *int
	MaxPostingAgeDays int
}

// Listing is the Source registry, and what was ignored in reading it.
type Listing struct {
	Sources  []ListedSource
	Warnings []string
}

// ListSources is the Workspace's Sources: its registry, or the default boards and hand
// searches when it sets none. It fetches nothing.
func ListSources(s *store.Store) (Listing, error) {
	return listSources(s, false)
}

// JobBoards is ListSources with the Sources listed even when every Track is paused, for the
// Owner to look over.
func JobBoards(s *store.Store) (Listing, error) {
	return listSources(s, true)
}

func listSources(s *store.Store, paused bool) (Listing, error) {
	var out Listing
	view, err := viewOf(s)
	if err != nil {
		return out, err
	}
	out.Warnings = view.settings.Warnings
	if len(view.tracks) == 0 {
		out.Warnings = append(out.Warnings, "All Tracks are paused")
		if !paused {
			return out, nil
		}
	}
	trust, err := readTrust(s, time.Now())
	if err != nil {
		return out, err
	}
	out.Sources = view.sources(trust)
	return out, nil
}

// sources is every Source with its label, the api ones first. list_sources, the Desktop app
// and the Sweep's report all show this list, so their labels cannot differ.
func (v workspaceView) sources(trust trustRecords) []ListedSource {
	var entries []ListedSource
	if v.settings.SourcesSet {
		for _, src := range v.settings.Sources {
			if src.Type == store.SourceAPI {
				entries = append(entries, ListedSource{ManualSource: ManualSource{RegistrySource: src}, Fetched: src.On()})
			}
		}
	} else {
		for _, p := range sourcePlan(v.settings, v.roles) {
			if len(p.targets) == 0 {
				continue
			}
			src := store.RegistrySource{Source: store.Source{Name: p.platform, Type: store.SourceAPI,
				Platform: p.platform, Targets: p.targets, Access: store.AccessUnknown}}
			entries = append(entries, ListedSource{ManualSource: ManualSource{RegistrySource: src}, Fetched: true})
		}
	}
	for _, src := range manualSources(v.settings, v.roles) {
		entries = append(entries, ListedSource{ManualSource: src})
	}
	for i := range entries {
		entries[i].Trust = trust.of(entries[i].ManualSource)
		if limit, ok := v.settings.Rules.ApplicantCap(entries[i].Name); ok {
			entries[i].MaxApplicants = &limit
		}
		entries[i].MaxPostingAgeDays = v.settings.Rules.AgeLimit(entries[i].Name)
	}
	return entries
}
