package mcp

import (
	"path/filepath"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

type recordManualSearchInput struct {
	Results []sweep.ManualResult `json:"results" jsonschema:"one entry per search made by hand in this run"`
}

type recordManualSearchOutput struct {
	Path     string `json:"path" jsonschema:"the file written, relative to the Workspace"`
	Date     string `json:"date" jsonschema:"the day the searched Sources now count as last swept"`
	Recorded int    `json:"recorded" jsonschema:"how many results were saved"`
	warned
}

// recordManualSearch is docs/reference/mcp.md's record_manual_search. It takes its turn with the
// other writes.
func recordManualSearch(w *writer) Tool {
	return writeTool(w, "record_manual_search", "Record how this run's searches by hand went, for the Sources run_sweep cannot fetch: the next report shows when each was last searched. "+
		"Give every Source tried, with status searched and its count, or blocked or skipped and a note. One bad result refuses them all. "+
		"For each search give results_url, jobs and site_total too, so that the Owner can compare the search with the site: until they do, the Source stays Unconfirmed, and no tool can confirm it. "+
		"query and location take at most 300 characters, note 2000, a results_url or job url 2000, a search 100 jobs, and a call 500 results.", Additive,
		func(w *writer, in recordManualSearchInput) (recordManualSearchOutput, error) {
			var out recordManualSearchOutput
			run, err := sweep.RecordManual(w.store, in.Results, time.Now())
			if err = out.made(err); err != nil {
				return out, sweepError(err)
			}
			out.Path, out.Date, out.Recorded = "jobs/manual-sweeps/"+filepath.Base(run.Path), run.Date, len(in.Results)
			return out, nil
		})
}
