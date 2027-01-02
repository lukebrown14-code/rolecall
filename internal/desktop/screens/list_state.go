package screens

import (
	"cmp"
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
	from                    string // Today, or on Search all the screen to go back to

	// What only the lists of work have: the page, from 1, and "" for no answer to a question.
	page    int
	grouped bool
	columns []string          // the extra ones
	asks    map[string]string // by tracker's Ask constants
}

// The address parameters of the lists of work.
const (
	paramPage   = "page" // and a page of Settings
	paramGroup  = "group"
	paramColumn = "column"
)

// readState reads an address, keeping only what the screen offers.
func (s *listSpec) readState(q url.Values) listState {
	v := s.view(q.Get(paramView))
	st := listState{view: v.value, text: q.Get(paramText), app: q.Get(paramApp), brief: q.Get(paramBrief)}
	for len(st.text) > maxSearch || !utf8.ValidString(st.text) {
		_, size := utf8.DecodeLastRuneInString(st.text)
		st.text = strings.ToValidUTF8(st.text[:len(st.text)-size], "")
	}
	if t := q.Get(paramTrack); strings.HasPrefix(t, trackPrefix) {
		st.track = t
	}
	if v.register != nil {
		v.register.readState(&st, q)
	} else if i := slices.IndexFunc(s.sorts(v), func(c sortChoice) bool { return c.value == q.Get(paramSort) }); i >= 0 {
		st.sort = s.sorts(v)[i].value
	}
	switch from := q.Get(paramFrom); {
	case from == fromToday && st.app != "":
		st.from = from
	case s == searchList:
		if from != "" && from != strings.TrimPrefix(todayScreen.Path, "/") && screenKeyed(from) != nil {
			st.from = from
		}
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
		for _, v := range spec.views {
			if v.place != place || spec == searchList {
				continue
			}
			label := cmp.Or(v.label, spec.screen.Name)
			return link{Label: label, Href: a.address(spec.screen, listState{view: v.value, app: a.id(r.Folder)})}
		}
	}
	return link{Label: searchScreen.Name, Href: a.address(searchScreen, listState{app: a.id(r.Folder)})}
}

// fromTodayTo is home for a link on Today, where the record's Back then goes.
func (a *app) fromTodayTo(r store.Application) string {
	return a.home(r).Href + "&" + paramFrom + "=" + fromToday
}

// screenKeyed is the screen Search all can go back to by that name, or nil.
func screenKeyed(key string) *screen {
	for _, s := range []screen{todayScreen, leadsScreen, preparingScreen, waitingScreen, talkingScreen, allScreen, statsScreen, profileScreen, settingsScreen} {
		if strings.TrimPrefix(s.Path, "/") == key {
			return &s
		}
	}
	return nil
}

// listMemory keeps each list's last filters for this run, so that moving between screens does
// not lose them, and the order of the lists the Owner opened a record from. Today and Search all start fresh.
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
