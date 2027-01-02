package screens

import (
	"time"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The empty and first-run states. The wording is the design's (design/states.html and the
// approved prototype, design/approved/index.html) wherever the design has it, with plain
// "No …" headings for empty list views the design does not name. Setup that is not done
// is always a warning: the desktop still opens and reads.

// emptyAction is a state's one primary action. Get opens a dialog (the Add form); Href is
// a plain link.
type emptyAction struct {
	Label, Href, Get string
}

// welcome is a Workspace with no Applications at all.
func (a *app) welcome() *emptyState {
	return &emptyState{
		Heading: "No applications yet",
		Text:    "Add your first role to get started.",
		Primary: &emptyAction{Label: wordAddLead, Get: a.path(addPath)},
		Actions: []link{{Label: "Open Profile", Href: a.path(profileScreen.Path)}},
		Setup:   a.firstRunSummary(),
	}
}

// unreadable is the state for an Application whose record cannot be read. It names the
// file and the line only: the store's reason can quote the file (ADR-0005). In a SQLite
// Workspace the record is a row, so it names the folder and offers no file to edit.
func (a *app) unreadable(r store.Application) *errorState {
	file, line := a.unreadableAt(r)
	if a.workspace.Imported() {
		return &errorState{
			Heading: "Can’t read " + a.id(r.Folder),
			Problem: "Rolecall can’t read this Application’s record, so it is left out of counts. Run rolecall doctor, or restore a complete backup if it persists.",
			File:    file,
			Rescan:  true,
		}
	}
	return &errorState{
		Heading: "Can’t read " + a.id(r.Folder),
		Problem: "Open this file in an editor, fix it, then reload. This record is left out of counts until then.",
		File:    file,
		Line:    line,
		Rescan:  true,
		Edit:    a.openButton(a.id(r.Folder), editKindMeta, "meta.yml", "", line),
	}
}

// setupTimeout bounds the first-run summary. The checks look on PATH and stat a few paths;
// a slow PATH or a network-mounted Plugin folder must not hold a page load.
const setupTimeout = 2 * time.Second

// setupSummary is the short, read-only internal/doctor summary shown on first run: what
// the local setup still needs, and how to connect the AI client that prepares documents
// and runs a Sweep. It never reads the Workspace and starts no program.
type setupSummary struct {
	// Missing is one line per dependency doctor did not find, in doctor's own words.
	Missing []string
	// Connect is the Settings page with instructions for each client.
	Connect string
	// Timeout is set when the checks did not finish in time: Missing is then empty and
	// only the connection hint is shown.
	Timeout bool
}

// firstRunSummary runs the setup checks once per run and keeps the result. It is called
// only while the Workspace holds no Applications (first run), so a page that is not the
// first run runs doctor not at all.
func (a *app) firstRunSummary() *setupSummary {
	a.setupOnce.Do(func() {
		result := make(chan *setupSummary, 1)
		go func() { result <- a.checkSetup() }()
		select {
		case summary := <-result:
			a.firstRun = summary
		case <-time.After(setupTimeout):
			a.firstRun = &setupSummary{Connect: a.settingsHref(settingsView{Page: pageConnectAI}), Timeout: true}
		}
	})
	return a.firstRun
}

// checkSetup is the summary's doctor report: CheckSetup's dependency checks plus the MCP
// server check. Both only look on PATH and stat paths; neither starts a program nor reads
// a file's contents.
func (a *app) checkSetup() *setupSummary {
	report := doctor.CheckSetup(a.setup, a.lookup)
	checks := append(report.Checks, doctor.CheckMCP(a.setup.Workspace))
	summary := &setupSummary{Connect: a.settingsHref(settingsView{Page: pageConnectAI})}
	for _, check := range checks {
		if check.Found {
			continue
		}
		line := check.Name
		if check.Detail != "" {
			line += " (" + check.Detail + ")"
		}
		if check.Hint != "" {
			line += " — " + check.Hint
		}
		summary.Missing = append(summary.Missing, line)
	}
	return summary
}
