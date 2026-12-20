package screens

import (
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

const (
	paramLayout  = "layout"
	paramColumn  = "column"
	paramCompare = "compare"
	layoutBoard  = "board"
	layoutTable  = "table"

	pipelineLayoutCookie   = "rolecall_pipeline_layout"
	pipelineLayoutLifetime = 365 * 24 * time.Hour
)

type pipelineField struct {
	Key, Label string
}

var pipelineOptional = []pipelineField{
	{paramTrack, wordTrack}, {"interest", "Interest"}, {"salary", "Salary"},
	{"arrangement", "Arrangement"}, {"deadline", "Deadline"}, {paramSource, "Source"},
}

type pipelineTable struct {
	Rows   []queueRow
	Fields []pipelineField
}

func pipelineFields(keys []string) []pipelineField {
	var fields []pipelineField
	for _, field := range pipelineOptional {
		if slices.Contains(keys, field.Key) {
			fields = append(fields, field)
		}
	}
	return fields
}

func (t pipelineTable) HasColumn(key string) bool {
	return slices.ContainsFunc(t.Fields, func(f pipelineField) bool { return f.Key == key })
}

func (r queueRow) Column(key string) string {
	switch key {
	case paramTrack:
		return r.Track
	case "interest":
		return r.Interest
	case "salary":
		return r.Salary
	case "arrangement":
		return r.Arrangement
	case "deadline":
		return r.Deadline
	case paramSource:
		return r.Source
	}
	return ""
}

func pipelineLayout(value string) string {
	switch value {
	case layoutBoard, layoutTable:
		return value
	default:
		return ""
	}
}

func orTable(layout string) string {
	if layout == "" {
		return layoutTable
	}
	return layout
}

// Only the presentation preference lives in the cookie. The address carries
// the filters and the layout for links, partial refreshes and move responses.
func rememberPipelineLayout(w http.ResponseWriter, r *http.Request, requested string) string {
	var saved string
	if cookie, err := r.Cookie(pipelineLayoutCookie); err == nil {
		saved = pipelineLayout(cookie.Value)
	}
	if requested == "" {
		return saved
	}
	// Row, tab and refresh requests may come from an older page.
	if requested != saved && (r.Header.Get("HX-Request") == "" || r.Header.Get("HX-Trigger") == "list-form") {
		http.SetCookie(w, &http.Cookie{
			Name: pipelineLayoutCookie, Value: requested, Path: "/", MaxAge: int(pipelineLayoutLifetime / time.Second),
			HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
	}
	return requested
}

type pipelineColumn struct {
	Stage string
	Rows  []queueRow
}

const unreadableStage = "Can’t read"

var boardStages = []string{store.StatusLead, store.StatusShortlisted, string(tracker.ViewPreparing), labelReady,
	store.StatusApplied, labelInterview, store.StatusOffer, store.StatusAccepted,
	string(tracker.ViewClosed), store.StatusDismissed, string(tracker.ViewFiltered), unreadableStage}

// The default record belongs to the first visible card, even if the table's
// saved order starts with a later stage. Explicit links keep their selection.
func firstBoardCard(rows []entry) *store.Application {
	best, rank := &rows[0].app, len(boardStages)
	for i := range rows {
		app := &rows[i].app
		if app.Malformed == nil {
			if stage := slices.Index(boardStages, tracker.Stage(*app)); stage >= 0 && stage < rank {
				best, rank = app, stage
				if rank == 0 {
					break
				}
			}
		}
	}
	return best
}

// The rows are already filtered and sorted. Appending to each column preserves
// their relative order, including the saved order when no override is selected.
func (a *app) pipelineBoard(rows []queueRow) []pipelineColumn {
	order := slices.Clone(boardStages)
	byStage := make(map[string][]queueRow)
	for _, row := range rows {
		if _, seen := byStage[row.Tag]; !seen && !slices.Contains(order, row.Tag) {
			order = append(order, row.Tag)
		}
		if row.Tag != unreadableStage {
			row.Move = a.path("/move") + "?" + url.Values{fieldApp: {row.App}}.Encode()
		}
		byStage[row.Tag] = append(byStage[row.Tag], row)
	}
	var columns []pipelineColumn
	for _, stage := range order {
		if rows := byStage[stage]; len(rows) > 0 {
			columns = append(columns, pipelineColumn{Stage: stage, Rows: rows})
		}
	}
	return columns
}
