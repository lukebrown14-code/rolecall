package tracker

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The lists of work: Preparing, Waiting to hear, Interviews & offers, and All applications with
// Closed. An Entry is worked out once for each Application, and every list, filter, sort and
// sentence reads it.

// Coming is what an Application wants next, and when. Late work comes first, then what is
// dated, then a follow-up that is due.
type Coming struct {
	Day       time.Time
	Time      string
	What      string
	Late, Due bool // Due is a follow-up
}

// Entry is one Application on the lists.
type Entry struct {
	App    store.Application
	Events []store.ApplicationEvent
	Next   *Coming
	Follow *FollowUp // when to follow up, or nil
	Since  time.Time // the last day either side did something
	Over   bool      // left open by a search that ended (Ending)
	Spoke  bool      // it reached an interview
}

// The next step of an Application not yet sent, and the two that are not the Owner's words.
const (
	WhatDecide  = "Decide"
	WhatSend    = "Send it"
	WhatWrite   = "Write the documents"
	WhatClosed  = "The ad closed"
	WhatFollow  = "Follow-up due"
	whatUntitle = "Next step"
)

// Entries works out every Application that can be read. events holds each one's events by folder.
func Entries(apps []store.Application, events map[string][]store.ApplicationEvent, env Env) []Entry {
	ending := EndingFor(apps, env.Now)
	out := make([]Entry, 0, len(apps))
	for _, a := range apps {
		if a.Malformed != nil {
			continue
		}
		e := Entry{App: a, Events: events[a.Folder], Over: ending.Over(a), Spoke: Reached(a, store.StatusInterviewing)}
		e.Since, _ = LastContact(a, e.Events, env.Now)
		if f, ok := FollowUpFor(a, e.Events, env); ok && !e.Over {
			e.Follow = &f
		}
		e.Next = e.coming(env)
		out = append(out, e)
	}
	return out
}

// Reached reports that an Application has been at a Status, mistakes left out.
func Reached(a store.Application, status string) bool {
	return a.Status == status || slices.ContainsFunc(schedule.EffectiveLog(a), func(l store.StatusEntry) bool { return l.Status == status })
}

func (e Entry) coming(env Env) *Coming {
	dated := DatedFor(e.App, e.Events, env)
	closes := func(d Dated) bool { return d.Kind == DatedCloses || d.Kind == DatedExpiry }
	oldest := store.Today(env.Now).AddDate(0, 0, -lateFor)
	var late *Coming
	for _, d := range dated {
		if !d.Passed(env.Now) {
			what := d.Title
			if closes(d) {
				what = e.unsentWork()
			}
			return &Coming{Day: d.Day, Time: d.Time, What: cmp.Or(what, whatUntitle)}
		}
		switch {
		case closes(d):
			late = &Coming{Day: d.Day, What: WhatClosed, Late: true}
		case !d.Day.Before(oldest):
			late = &Coming{Day: d.Day, Time: d.Time, What: cmp.Or(d.Title, whatUntitle), Late: true}
		}
	}
	if late == nil && e.FollowDue(env.Now) {
		return &Coming{Day: e.Follow.Due, What: WhatFollow, Due: true}
	}
	return late
}

func (e Entry) unsentWork() string {
	switch {
	case e.App.Status == store.StatusLead:
		return WhatDecide
	case e.App.Documents == store.DocsReady:
		return WhatSend
	}
	return WhatWrite
}

// FollowDue reports that the day to follow up has come.
func (e Entry) FollowDue(now time.Time) bool { return e.Follow != nil && e.Follow.IsDue(now) }

// Silent is how many days it is since either side did something.
func (e Entry) Silent(now time.Time) int {
	if e.Since.IsZero() {
		return 0
	}
	return schedule.DaysBetween(e.Since, store.Today(now))
}

// ClosedAd reports an Application not yet sent whose ad has closed.
func (e Entry) ClosedAd(now time.Time) bool {
	return e.App.Unsent() && schedule.ClosesPassed(e.App, now)
}

// On reports that a list holds the Application. An interview gone quiet, with a follow-up due,
// is waiting too.
func (e Entry) On(p Place, now time.Time) bool {
	return p == PlaceAll || PlaceOf(e.App) == p ||
		p == PlaceWaiting && e.App.Status == store.StatusInterviewing && e.FollowDue(now)
}

// Furthest is the furthest Status an Application that ended had reached.
func (e Entry) Furthest() string {
	for _, s := range []string{store.StatusAccepted, store.StatusOffer, store.StatusInterviewing, store.StatusApplied, store.StatusDraft, store.StatusShortlisted} {
		if Reached(e.App, s) {
			return s
		}
	}
	return store.StatusLead
}

// SentDay is the day it was first sent.
func (e Entry) SentDay(loc *time.Location) (day time.Time, approx, ok bool) {
	for _, l := range schedule.EffectiveLog(e.App) {
		if store.SentStatus(l.Status) {
			day, ok = store.LocalDay(l.At, loc)
			return day, l.Approx, ok
		}
	}
	return time.Time{}, false, false
}

// StatusDay is the day it reached its Status, and SavedDay the day it was added.
func (e Entry) StatusDay(loc *time.Location) (time.Time, bool) {
	return store.LocalDay(EntryAt(schedule.LastChange(e.App)), loc)
}

func (e Entry) SavedDay(loc *time.Location) (time.Time, bool) {
	return store.LocalDay(added(e.App), loc)
}

// SameRole pairs Applications for the same title at the same employer: each one's folder, and
// another that it repeats.
func SameRole(entries []Entry) map[string]store.Application {
	seen := map[string][]store.Application{}
	for _, e := range entries {
		if e.App.Company != "" && e.App.Title != "" {
			key := strings.Join(Words(e.App.Company), " ") + "|" + strings.Join(Words(e.App.Title), " ")
			seen[key] = append(seen[key], e.App)
		}
	}
	out := map[string]store.Application{}
	for _, same := range seen {
		for i, a := range same {
			if len(same) > 1 {
				out[a.Folder] = same[(i+1)%len(same)]
			}
		}
	}
	return out
}

// ---- finding

// Words are the words of a search: lower case, accents taken off.
func Words(q string) []string {
	return strings.FieldsFunc(string(folded(q)), func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
}

// accents maps the accented Latin letters to the plain one. Each letter stays one rune, so a
// place in the folded text is the same place in the text as written.
var accents = func() map[rune]rune {
	out := map[rune]rune{}
	for plain, all := range map[rune]string{
		'a': "àáâãäåāăą", 'c': "çćĉċč", 'd': "ďđ", 'e': "èéêëēĕėęě", 'g': "ĝğġģ", 'h': "ĥħ", 'i': "ìíîïĩīĭįı", 'j': "ĵ", 'k': "ķ",
		'l': "ĺļľŀł", 'n': "ñńņňŉ", 'o': "òóôõöøōŏő", 'r': "ŕŗř", 's': "śŝşšș", 't': "ţťŧț", 'u': "ùúûüũūŭůűų", 'w': "ŵ", 'y': "ýÿŷ", 'z': "źżž",
	} {
		for _, r := range all {
			out[r] = plain
		}
	}
	return out
}()

func folded(s string) []rune {
	out := []rune(s)
	for i, r := range out {
		r = unicode.ToLower(r)
		if plain, ok := accents[r]; ok {
			r = plain
		}
		out[i] = r
	}
	return out
}

// wordAt is where a word starts in folded text, from the start of a word there, or -1.
func wordAt(text, word []rune) int {
	for i := 0; i+len(word) <= len(text); i++ {
		if (i == 0 || !unicode.IsLetter(text[i-1]) && !unicode.IsDigit(text[i-1])) && slices.Equal(text[i:i+len(word)], word) {
			return i
		}
	}
	return -1
}

// Found reports that text holds every word, in any order, each from the start of a word.
func Found(text string, words []string) bool {
	in := folded(text)
	return !slices.ContainsFunc(words, func(w string) bool { return wordAt(in, []rune(w)) < 0 })
}

// Piece is a part of a Snippet. Hit marks a word that was searched for.
type Piece struct {
	Text string
	Hit  bool
}

const (
	snippetBefore = 40
	snippetLength = 118
)

// Snippet is the part of text around the words it holds, or nil for none of them.
func Snippet(text string, words []string) []Piece {
	line := []rune(strings.Join(strings.Fields(text), " "))
	in := folded(string(line))
	first := -1
	type hit struct{ at, end int }
	var hits []hit
	for _, w := range words {
		for from := 0; ; {
			at := wordAt(in[from:], []rune(w))
			if from > 0 && at == 0 && (unicode.IsLetter(in[from-1]) || unicode.IsDigit(in[from-1])) {
				from++
				continue
			}
			if at < 0 {
				break
			}
			at += from
			from = at + len([]rune(w))
			hits = append(hits, hit{at, from})
			if first < 0 || at < first {
				first = at
			}
		}
	}
	if first < 0 {
		return nil
	}
	// It starts and ends at whole words.
	start := max(0, first-snippetBefore)
	for start > 0 && start < first && line[start-1] != ' ' {
		start++
	}
	end := min(len(line), start+snippetLength)
	for cut := end; cut > first && end < len(line); cut-- {
		if line[cut] == ' ' {
			end = cut
			break
		}
	}
	slices.SortFunc(hits, func(a, b hit) int { return cmp.Compare(a.at, b.at) })
	var out []Piece
	add := func(text string, marked bool) {
		if text != "" {
			out = append(out, Piece{text, marked})
		}
	}
	if start > 0 {
		add("…", false)
	}
	at := start
	for _, h := range hits {
		if h.at < at || h.end > end {
			continue
		}
		add(string(line[at:h.at]), false)
		add(string(line[h.at:h.end]), true)
		at = h.end
	}
	add(string(line[at:end]), false)
	if end < len(line) {
		add("…", false)
	}
	return out
}

// Passage is a part of an Application that a search reads, under the name the Owner knows it by.
type Passage struct{ Label, Text string }

// byName is how many of the Passages name the Application. What is found there ranks before the rest.
const byName = 4

// Passages is what a search reads, the likeliest to be meant first. notes is the text of notes.md.
func (e Entry) Passages(notes string) []Passage {
	a := e.App
	var people, events []string
	for _, c := range a.Contacts {
		people = append(people, said(", ", c.Name, c.Role, c.Email))
	}
	for _, v := range e.Events {
		if !v.TakenBack() {
			events = append(events, said(". ", v.Title, v.Outcome, v.Place, v.Notes))
		}
	}
	status := a.Status
	if a.Filtered() {
		status = string(PlaceFiltered)
	}
	return []Passage{
		{"Company", a.CompanyLabel()}, {"Title", a.Title}, {"Person", strings.Join(people, "; ")}, {"Status", status},
		{"Your note", notes}, {"Interview", strings.Join(events, "; ")}, {"Close reason", CloseReasonLabel(a.CloseReason)},
		{"Gap", a.Assessment.Gaps}, {"Fit", a.Assessment.FitEvidence}, {"Place", a.Location}, {"Track", a.Track},
		{string(PlaceFiltered), said(". ", FilterReasonLabel(a.FilterReason), a.FilterNote)},
	}
}

// said joins the parts that say something.
func said(between string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), between)
}

// Hit is where words were found: the passage that holds the most of them, and the part of its text
// around them. It is empty when the company, title or Status already show them.
func Hit(in []Passage, words []string) (label string, text []Piece) {
	best, most := 0, 0
	for i, f := range in {
		if i < byName && f.Label != "Person" {
			continue
		}
		n := 0
		for _, w := range words {
			if Found(f.Text, []string{w}) {
				n++
			}
		}
		if n > most {
			best, most = i, n
		}
	}
	if most == 0 {
		return "", nil
	}
	return in[best].Label, Snippet(in[best].Text, words)
}

// Match is one Application a search found.
type Match struct {
	Entry  Entry
	Label  string // the part it was found in, "" for its company or title
	Text   []Piece
	ByName bool // every word is in its name, people or Status
	rank   int
}

// Search finds the Applications that hold every word, the closest first: one in the name beats one
// in the notes, which beats one in the ad. Each is ranked by the furthest place it had to look.
// notes and ad read notes.md and jd.md. The ad is read only when a word is nowhere else.
func Search(entries []Entry, words []string, notes, ad func(Entry) string) []Match {
	var out []Match
	if len(words) == 0 {
		return nil
	}
	for _, e := range entries {
		in := e.Passages(notes(e))
		rank, missing := furthest(in, words)
		if missing {
			in = append(in, Passage{"The ad", ad(e)})
			if rank, missing = furthest(in, words); missing {
				continue
			}
		}
		m := Match{Entry: e, rank: rank, ByName: rank < byName}
		if rank > 1 {
			m.Label, m.Text = Hit(in, words)
		}
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b Match) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), byCompany(a.Entry.App, b.Entry.App))
	})
	return out
}

// furthest is the last passage that has to be read to find every word, and whether one is in none.
func furthest(in []Passage, words []string) (rank int, missing bool) {
	for _, w := range words {
		at := slices.IndexFunc(in, func(f Passage) bool { return Found(f.Text, []string{w}) })
		if at < 0 {
			return 0, true
		}
		rank = max(rank, at)
	}
	return rank, false
}

// ---- what a list can be asked

// The questions a list can be asked. Each is an address parameter.
const (
	AskStatus      = "status"
	AskSilent      = "silent"
	AskFit         = "fit"
	AskInterest    = "interest"
	AskPay         = "pay"
	AskArrangement = "arrangement"
	AskCloses      = "closes"
	AskSource      = "source"
)

// The answers that are not a value of the record.
const (
	AnswerNone   = "none"   // not recorded
	AnswerActive = "active" // any Status still open
	AnswerDue    = "due"
	AnswerStated = "stated"
	AnswerWeek   = "week"
	AnswerAhead  = "ahead"
	AnswerGone   = "gone"
	AnswerWeak   = "weak" // low Fit or Interest
)

const (
	thousand   = 1000
	daySeconds = 24 * 60 * 60
)

// Answers reports that the Application fits one answer. fx is the Workspace's exchange rates.
func (e Entry) Answers(ask, want string, env Env, fx map[string]float64) bool {
	a := e.App
	is := func(have string) bool {
		if want == AnswerNone {
			return have == ""
		}
		return have == want
	}
	switch ask {
	case AskStatus:
		switch want {
		case AnswerActive:
			return schedule.OpenStatus(a.Status)
		case string(PlaceFiltered):
			return a.Filtered()
		}
		return a.Status == want && !a.Filtered()
	case AskSilent:
		if want == AnswerDue {
			return e.FollowDue(env.Now)
		}
		return e.Silent(env.Now) >= number(want)
	case AskFit:
		if want == AnswerWeak {
			return e.Weak()
		}
		return is(string(a.FitLevel()))
	case AskInterest:
		return is(string(a.EffectiveInterest()))
	case AskArrangement:
		return is(a.WorkArrangement)
	case AskSource:
		return is(a.Source)
	case AskPay:
		top, stated := e.YearlyPay(fx)
		switch want {
		case AnswerNone:
			return !stated
		case AnswerStated:
			return stated
		}
		return top >= float64(number(want)*thousand)
	case AskCloses:
		_, days, ok := schedule.DaysFrom(a.Closes, env.Now)
		switch want {
		case AnswerNone:
			return !ok
		case AnswerGone:
			return ok && days < 0
		case AnswerWeek:
			return ok && days >= 0 && days <= schedule.SoonDays
		}
		return ok && days >= 0
	}
	return true
}

// Weak reports a low Fit or a low Interest, which a Lead is most often dismissed for.
func (e Entry) Weak() bool {
	return e.App.FitLevel() == store.RatingLow || e.App.EffectiveInterest() == store.RatingLow
}

func number(s string) int {
	n, _ := strconv.Atoi(s) // one of the choices a list offers
	return n
}

// YearlyPay is the most the job pays in a year, the offer before the ad, and whether any pay is
// stated. The figure is 0 when it cannot be worked out for a year.
func (e Entry) YearlyPay(fx map[string]float64) (top float64, stated bool) {
	f := e.App.AdFacts
	if e.App.OfferPay != nil {
		f = store.AdFacts{PayMin: e.App.OfferPay, PayUnit: cmp.Or(f.PayUnit, store.PayYear), Currency: f.Currency}
	}
	if f.PayMin == nil {
		return 0, false
	}
	pay := store.EstimatePay(f, fx)
	if !pay.OK {
		return 0, true
	}
	return max(pay.MinAUD, pay.MaxAUD), true
}

// ---- order

// The columns a list can be sorted by.
const (
	ColNext        = "next"
	ColRole        = "role"
	ColStatus      = "status"
	ColFit         = "fit"
	ColInterest    = "interest"
	ColPay         = "pay"
	ColSilence     = "silence"
	ColFollow      = "follow"
	ColPerson      = "person"
	ColCloses      = "closes"
	ColEnded       = "ended"
	ColGot         = "got"
	ColReason      = "reason"
	ColTrack       = "track"
	ColLocation    = "location"
	ColArrangement = "arrangement"
	ColSource      = "source"
	ColAdded       = "added"
	ColApplied     = "applied"
	ColMoved       = "moved"
)

// SortEntries orders a list by a column. What has nothing to sort by goes last either way, and
// equals go by company.
func SortEntries(entries []Entry, col string, down bool, env Env, fx map[string]float64) {
	type keyed struct {
		e   Entry
		key string
	}
	all := make([]keyed, len(entries))
	for i, e := range entries {
		all[i] = keyed{e, e.sortKey(col, env, fx)}
	}
	slices.SortStableFunc(all, func(a, b keyed) int {
		if (a.key == "") != (b.key == "") {
			if a.key == "" {
				return 1
			}
			return -1
		}
		order := strings.Compare(a.key, b.key)
		if down {
			order = -order
		}
		return cmp.Or(order, byCompany(a.e.App, b.e.App))
	})
	for i, k := range all {
		entries[i] = k.e
	}
}

// sortKey is what a column sorts a row by, as text, or "" for nothing.
func (e Entry) sortKey(col string, env Env, fx map[string]float64) string {
	a, loc := e.App, env.Now.Location()
	day := func(at time.Time, ok bool) string {
		if !ok || at.IsZero() {
			return ""
		}
		return at.Format(time.DateOnly)
	}
	// The best comes first, so a rating or a sum counts down.
	rating := func(r store.Rating) string {
		if at := slices.Index([]store.Rating{store.RatingHigh, store.RatingMedium, store.RatingLow}, r); at >= 0 {
			return string(rune('1' + at))
		}
		return ""
	}
	status := func(s string) string { return fmt.Sprintf("%02d", slices.Index(store.Statuses, s)) }
	switch col {
	case ColNext:
		if e.Next == nil {
			// Nothing dated: the latest to change first.
			on, _ := e.StatusDay(loc)
			return fmt.Sprintf("9%012d", math.MaxInt32-max(0, on.Unix()/daySeconds))
		}
		rank := "1"
		if e.Next.Late || e.Next.Due && a.Status == store.StatusInterviewing {
			rank = "0"
		} else if e.Next.Due {
			rank = "2"
		}
		return rank + day(e.Next.Day, true) + clockOrder(e.Next.Time)
	case ColStatus:
		return status(a.Status)
	case ColFit:
		return rating(a.FitLevel())
	case ColInterest:
		return rating(a.EffectiveInterest())
	case ColPay:
		if top, _ := e.YearlyPay(fx); top > 0 {
			return fmt.Sprintf("%015.0f", math.MaxInt32-top)
		}
		return ""
	case ColSilence:
		return day(e.Since, true)
	case ColFollow:
		if e.Follow != nil {
			return day(e.Follow.Due, true)
		}
		if a.NextStep != nil {
			return "9" + a.NextStep.At
		}
		return ""
	case ColPerson:
		if len(a.Contacts) > 0 {
			return strings.ToLower(a.Contacts[0].Name)
		}
		return ""
	case ColCloses:
		return a.Closes
	case ColEnded, ColMoved:
		return day(e.StatusDay(loc))
	case ColGot:
		return status(e.Furthest())
	case ColReason:
		return strings.ToLower(a.CloseReason)
	case ColTrack:
		return strings.ToLower(a.Track)
	case ColLocation:
		return strings.ToLower(a.Location)
	case ColArrangement:
		return a.WorkArrangement
	case ColSource:
		return strings.ToLower(a.Source)
	case ColAdded:
		return day(e.SavedDay(loc))
	case ColApplied:
		on, _, ok := e.SentDay(loc)
		return day(on, ok)
	}
	return strings.ToLower(a.CompanyLabel())
}
