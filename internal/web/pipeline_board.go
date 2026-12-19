package web

import (
	"net/http"
	"net/url"
	"slices"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	paramLayout = "layout"
	layoutBoard = "board"
	layoutTable = "table"

	pipelineLayoutCookie   = "rolecall_pipeline_layout"
	pipelineLayoutLifetime = 365 * 24 * time.Hour
)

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

// The rows are already filtered and sorted. Appending to each column preserves
// their relative order, including the saved order when no override is selected.
func (a *app) pipelineBoard(rows []queueRow) []pipelineColumn {
	const unreadable = "Can’t read"
	order := []string{store.StatusLead, store.StatusShortlisted, string(core.ViewPreparing), labelReady,
		store.StatusApplied, labelInterview, store.StatusOffer, store.StatusAccepted,
		string(core.ViewClosed), store.StatusDismissed, string(core.ViewFiltered), unreadable}
	byStage := make(map[string][]queueRow)
	for _, row := range rows {
		if _, seen := byStage[row.Tag]; !seen && !slices.Contains(order, row.Tag) {
			order = append(order, row.Tag)
		}
		if row.Tag != unreadable {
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
