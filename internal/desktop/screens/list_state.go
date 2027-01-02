package screens

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// listState is what a list screen's address holds.
type listState struct {
	view, track, sort, text string
	app                     string // an Application id: its page, not the list
	brief                   string // the briefing for one of its dates
	from                    string // Today or Search, when a record was opened from there
	open                    string // the Lead whose summary is open
	latest                  string // what focus goes to, which no address says

	// What only the lists have: the page, from 1, and "" for no answer to a question.
	page    int
	grouped bool
	columns []string          // the extra ones
	asks    map[string]string // by tracker's Ask constants
}

// The address parameters of the lists.
const (
	paramPage   = "page" // and a page of Settings
	paramGroup  = "group"
	paramColumn = "column"
	paramOpen   = "open"
)

// readText is the search an address holds, cut to what is read.
func readText(q url.Values) string {
	text := q.Get(paramText)
	for len(text) > maxSearch || !utf8.ValidString(text) {
		_, size := utf8.DecodeLastRuneInString(text)
		text = strings.ToValidUTF8(text[:len(text)-size], "")
	}
	return text
}

// readPage is the page of a list an address holds, 0 for the first.
func readPage(q url.Values) int {
	if n, err := strconv.Atoi(q.Get(paramPage)); err == nil && n > 1 {
		return n
	}
	return 0
}

// readState reads an address, keeping only what the screen offers.
func (s *listSpec) readState(q url.Values) listState {
	v := s.view(q.Get(paramView))
	st := listState{view: v.value, text: readText(q), app: q.Get(paramApp), brief: q.Get(paramBrief)}
	if t := q.Get(paramTrack); strings.HasPrefix(t, trackPrefix) {
		st.track = t
	}
	v.register.readState(&st, q)
	if from := q.Get(paramFrom); st.app != "" && (from == fromToday || from == fromSearch) {
		st.from = from
	}
	return st
}

// query is the state as an address's query, leaving out what is as it starts.
func (st listState) query() string {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	for ask, want := range st.asks {
		set(ask, want)
	}
	for _, column := range st.columns {
		q.Add(paramColumn, column)
	}
	if st.grouped {
		q.Set(paramGroup, "1")
	}
	if st.page > 1 {
		q.Set(paramPage, strconv.Itoa(st.page))
	}
	set(paramView, st.view)
	set(paramTrack, st.track)
	set(paramSort, st.sort)
	set(paramText, st.text)
	set(paramApp, st.app)
	set(paramBrief, st.brief)
	set(paramFrom, st.from)
	set(paramOpen, st.open)
	return q.Encode()
}

// address is the screen's full address for a state.
func (a *app) address(s screen, st listState) string {
	if q := st.query(); q != "" {
		return a.path(s.Path) + "?" + q
	}
	return a.path(s.Path)
}

// home is where an Application is listed now: its screen and view in words, and the address
// that opens it there, chosen and with no filter that could hide it.
func (a *app) home(r store.Application) link {
	place := tracker.PlaceOf(r)
	for _, spec := range listSpecs {
		for i, v := range spec.views {
			if v.place != place {
				continue
			}
			label := v.label
			if i == 0 {
				label = spec.screen.Name
			}
			return link{Label: label, Href: a.address(spec.screen, listState{view: v.value, app: a.id(r.Folder)})}
		}
	}
	return link{Label: allScreen.Name, Href: a.address(allScreen, listState{app: a.id(r.Folder)})}
}

// homeFrom is home for a link on Today or Search, where the record's Back then goes.
func (a *app) homeFrom(from string, r store.Application) string {
	return a.home(r).Href + "&" + paramFrom + "=" + from
}

// listMemory keeps each list's last filters for this run, so that moving between screens does
// not lose them, and the order of the lists the Owner opened a record from. Today starts fresh, and Search
// comes back as it was left only from a record it found.
type listMemory struct {
	mu      sync.Mutex
	queries map[string]string // by screen path
	orders  map[string][]string
}

// maxOrders is how many lists' orders are kept. Every filter typed makes another.
const maxOrders = 50

// order is the ids of a list as they stand, or as they stood when app was last among them.
func (m *listMemory) order(list string, ids []string, app string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(ids, app) {
		return m.orders[list]
	}
	if m.orders == nil || len(m.orders) >= maxOrders {
		m.orders = map[string][]string{}
	}
	m.orders[list] = ids
	return ids
}

func (m *listMemory) set(path, query string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.queries == nil {
		m.queries = map[string]string{}
	}
	m.queries[path] = query
}

func (m *listMemory) get(path string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.queries[path]
}

// href is where the spine, or a way back, sends the Owner for a screen: a list comes
// back as it was left.
func (a *app) href(s screen) string {
	if q := a.lists.get(s.Path); q != "" {
		return a.path(s.Path) + "?" + q
	}
	return a.path(s.Path)
}
