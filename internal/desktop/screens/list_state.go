package screens

import (
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// listState is what a list screen's address holds.
type listState struct {
	layout                  string // Pipeline presentation
	columns                 []pipelineField
	compare                 bool // Pipeline comparison is open with a selected record
	fields                  tracker.PipelineFields
	view, track, sort, text string
	app                     string // an Application id
	packet                  bool   // selected from Ready packets, even if also listed by deadline
	tab                     string // the record's reading tab, "" for the first
	auto                    bool   // app was not picked by the Owner
	from                    string // Search all: the screen to go back to
}

// readState reads an address, keeping only what the screen offers.
func (s *listSpec) readState(q url.Values) listState {
	v := s.view(q.Get(paramView))
	st := listState{view: v.value, text: q.Get(paramText), app: q.Get(paramApp), auto: q.Get(paramList) == "1"}
	for len(st.text) > maxSearch || !utf8.ValidString(st.text) {
		_, size := utf8.DecodeLastRuneInString(st.text)
		st.text = strings.ToValidUTF8(st.text[:len(st.text)-size], "")
	}
	if t := q.Get(paramTrack); strings.HasPrefix(t, trackPrefix) {
		st.track = t
	}
	if s == pipelineList {
		st.layout = pipelineLayout(q.Get(paramLayout))
		st.columns = pipelineFields(q[paramColumn])
		st.compare = q.Get(paramCompare) == "1"
		st.fields = tracker.PipelineFields{Fit: q.Get("fit"), Interest: q.Get("interest"), Salary: q.Get("salary"), Arrangement: q.Get("arrangement"), Deadline: q.Get("deadline"), Source: q.Get(paramSource)}
	}
	st.packet = s == todayList && v.value == "" && q.Get(paramPacket) == "1"
	st.tab = readTab(q.Get(paramTab))
	if i := slices.IndexFunc(s.sorts(v), func(c sortChoice) bool { return c.value == q.Get(paramSort) }); i >= 0 {
		st.sort = s.sorts(v)[i].value
	}
	if s == searchList {
		if from := q.Get(paramFrom); from != "" && from != todayList.key && screenKeyed(from) != nil {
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
	set("fit", st.fields.Fit)
	set("interest", st.fields.Interest)
	set("salary", st.fields.Salary)
	set("arrangement", st.fields.Arrangement)
	set("deadline", st.fields.Deadline)
	set(paramSource, st.fields.Source)
	set(paramLayout, st.layout)
	for _, field := range st.columns {
		q.Add(paramColumn, field.Key)
	}
	if st.compare {
		set(paramCompare, "1")
	}
	set(paramView, st.view)
	set(paramTrack, st.track)
	set(paramSort, st.sort)
	set(paramText, st.text)
	set(paramApp, st.app)
	if st.packet {
		set(paramPacket, "1")
	}
	set(paramTab, st.tab)
	set(paramFrom, st.from)
	if st.auto && st.app != "" {
		q.Set(paramList, "1")
	}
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
	where, view := tracker.Location(r)
	for _, spec := range listSpecs {
		if spec.list != where || spec.list == "" {
			continue
		}
		for _, v := range spec.views {
			if v.view != view {
				continue
			}
			label := spec.screen.Name
			if v.label != label {
				label += " › " + v.label
			}
			return link{Label: label, Href: a.address(spec.screen, listState{view: v.value, app: a.id(r.Folder)})}
		}
	}
	return link{Label: searchScreen.Name, Href: a.address(searchScreen, listState{app: a.id(r.Folder)})}
}

// screenKeyed is the screen Search all can go back to by that name, or nil.
func screenKeyed(key string) *screen {
	for _, s := range []screen{todayScreen, leadsScreen, draftsScreen, submittedScreen, pipelineScreen, statsScreen, profileScreen, settingsScreen} {
		if strings.TrimPrefix(s.Path, "/") == key {
			return &s
		}
	}
	return nil
}

// listMemory keeps each list's last filters and chosen Application for this run, so that
// moving between screens does not lose them. Today and Search all start fresh.
type listMemory struct {
	mu      sync.Mutex
	queries map[string]string // by screen path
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

// href is where the masthead, or a way back, sends the Owner for a screen: a list comes
// back as it was left.
func (a *app) href(s screen) string {
	if q := a.lists.get(s.Path); q != "" {
		return a.path(s.Path) + "?" + q
	}
	return a.path(s.Path)
}
