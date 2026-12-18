package mcp

import (
	"fmt"
	"slices"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type importRow struct {
	Title          string `json:"title"`
	Company        string `json:"company"`
	Track          string `json:"track"`
	Status         string `json:"status,omitempty" jsonschema:"a Rolecall Status; defaults to Applied with date_applied, otherwise Lead"`
	DateApplied    string `json:"date_applied,omitempty" jsonschema:"YYYY-MM-DD from the export"`
	URL            string `json:"url,omitempty"`
	Notes          string `json:"notes,omitempty"`
	AllowDuplicate bool   `json:"allow_duplicate,omitempty" jsonschema:"only when the Owner confirms this row is a different role"`
}

type importInput struct {
	Rows    []importRow `json:"rows"`
	Confirm bool        `json:"confirm,omitempty" jsonschema:"write only after the Owner approves the preview; omitted previews without changes"`
}

type importResult struct {
	Row    int    `json:"row" jsonschema:"one-based position in rows"`
	Action string `json:"action" jsonschema:"create, created, skip or failed"`
	Status string `json:"status,omitempty"`
	Reason string `json:"reason,omitempty"`
	ID     string `json:"id,omitempty"`
}

type importOutput struct {
	Results []importResult `json:"results"`
}

func importTool(w *writer) Tool {
	return writeTool(w, "import_applications", "Preview or import up to 100 mapped rows from the Owner's application export. "+
		"After the Owner approves the preview, send the same rows with confirm: true. Creates only new Applications and preserves approximate historical Status without creating a sent packet.",
		Additive, (*writer).importApplications)
}

func (w *writer) importApplications(in importInput) (importOutput, error) {
	if len(in.Rows) == 0 || len(in.Rows) > 100 {
		return importOutput{}, &Error{Code: Invalid, Reason: "rows must contain 1 to 100 entries"}
	}
	// Reject unresolved Statuses before any row is written.
	for i, row := range in.Rows {
		if row.Status != "" && !slices.Contains(store.Statuses, row.Status) {
			return importOutput{}, &Error{Code: Invalid, Reason: fmt.Sprintf("row %d: status must be a Rolecall Status", i+1)}
		}
	}
	results := make([]importResult, 0, len(in.Rows))
	var accepted []map[string]string
	now := time.Now()
	for i, row := range in.Rows {
		result, keys := w.importRow(row, accepted, in.Confirm, now)
		result.Row = i + 1
		results = append(results, result)
		if keys != nil {
			accepted = append(accepted, keys)
		}
	}
	return importOutput{Results: results}, nil
}

func (w *writer) importRow(row importRow, accepted []map[string]string, confirm bool, now time.Time) (importResult, map[string]string) {
	skip := func(reason string) (importResult, map[string]string) {
		return importResult{Action: "skip", Reason: reason}, nil
	}
	fail := func() (importResult, map[string]string) {
		return importResult{Action: "failed", Reason: "could not read or save the Application"}, nil
	}
	keys, err := w.values(captureRules, map[string]any{
		keyTitle: row.Title, keyCompany: row.Company, keyTrack: row.Track, keyURL: row.URL,
	})
	if err != nil {
		return skip("invalid title, company, Track or URL")
	}
	if err := writableTrack(w.store.Root(), keys[keyTrack]); err != nil {
		return skip("Track cannot be written")
	}
	if len(row.Notes) > maxMarkdown {
		return skip("notes exceed " + markdownLimit)
	}
	var applied time.Time
	if row.DateApplied != "" {
		applied, err = time.Parse("2006-01-02", row.DateApplied)
		if err != nil {
			return skip("date_applied must be YYYY-MM-DD")
		}
	}
	status := row.Status
	if status == "" {
		status = "Lead"
		if !applied.IsZero() {
			status = "Applied"
		}
	}
	if !row.AllowDuplicate {
		if same, _, err := w.savedAlready(keys, ""); err != nil {
			return fail()
		} else if same != "" {
			return skip("likely duplicate of " + applicationID(w.store.Root(), same))
		}
		for _, earlier := range accepted {
			if matchingImportRow(keys, earlier) {
				return skip("likely duplicate of an earlier row")
			}
		}
	}
	result := importResult{Action: "create", Status: status}
	if confirm {
		fields := store.CreateFields{Title: keys[keyTitle], Company: keys[keyCompany], Track: keys[keyTrack], URL: keys[keyURL]}
		folder, err := w.store.ImportApplication(fields, status, applied, row.Notes, now)
		if err != nil {
			return fail()
		}
		result.Action, result.ID = "created", applicationID(w.store.Root(), folder)
	}
	return result, keys
}

func matchingImportRow(a, b map[string]string) bool {
	url := store.URLKey(a[keyURL])
	if url != "" && !store.IsSearchURL(a[keyURL]) && url == store.URLKey(b[keyURL]) {
		return true
	}
	company, title := store.CompanyKey(a[keyCompany]), store.TitleKey(a[keyTitle])
	return company != "" && title != "" && company == store.CompanyKey(b[keyCompany]) && title == store.TitleKey(b[keyTitle])
}
