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
	duplicates := w.store.DuplicateCheck()
	now := time.Now()
	for i, row := range in.Rows {
		result := w.importRow(row, duplicates, in.Confirm, now)
		result.Row = i + 1
		results = append(results, result)
	}
	return importOutput{Results: results}, nil
}

func (w *writer) importRow(row importRow, duplicates *store.DuplicateCheck, confirm bool, now time.Time) importResult {
	skip := func(reason string) importResult {
		return importResult{Action: "skip", Reason: reason}
	}
	fail := func() importResult {
		return importResult{Action: "failed", Reason: "could not read or save the Application"}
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
	fields := store.CreateFields{Title: keys[keyTitle], Company: keys[keyCompany], Track: keys[keyTrack], URL: keys[keyURL]}
	if !row.AllowDuplicate {
		match, err := duplicates.Find(keys, "")
		if err != nil {
			return fail()
		}
		if match != nil {
			if match.Folder == "" {
				return skip("likely duplicate of an earlier row")
			}
			return skip("likely duplicate of " + applicationID(w.store.Root(), match.Folder))
		}
	}
	var folder string
	result := importResult{Action: "create", Status: status}
	if confirm {
		folder, err = w.store.ImportApplication(fields, status, applied, row.Notes, now)
		if err != nil {
			return fail()
		}
		result.Action, result.ID = "created", applicationID(w.store.Root(), folder)
	}
	duplicates.RecordImport(fields, folder)
	return result
}
