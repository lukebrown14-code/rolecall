package screens

import (
	"strconv"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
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

// emptyList says why a list shows nothing and what to do about it. The first case is the
// welcome state: a Workspace with no Applications at all.
func (a *app) emptyList(spec *listSpec, state listState, v viewChoice, x *tracker.Index, apps []store.Application, q tracker.Query, found listing) *emptyState {
	filtered := state.fields != (tracker.PipelineFields{}) || state.text != "" || state.track != "" || (spec == submittedList && v.value != "")
	switch {
	case len(apps) == 0:
		return &emptyState{
			Heading: "No applications yet",
			Text:    "Add your first role to get started.",
			Primary: &emptyAction{Label: "Add a lead", Get: a.path("/leads/add")},
			Actions: []link{{Label: "Open Profile", Href: a.path(profileScreen.Path)}},
			Setup:   a.firstRunSummary(),
		}
	case spec == todayList && !filtered && v.value == "" && len(found.expired) > 0:
		return &emptyState{Heading: "No upcoming tasks", Text: "Open Expired deadlines to review past closing dates."}
	case spec == todayList && !filtered && v.view == tracker.ViewReady:
		return &emptyState{Heading: "No ready packets", Text: "Packets appear here when their required PDFs are up to date.", Clear: a.address(spec.screen, state.cleared())}
	case spec == todayList && !filtered:
		return &emptyState{
			Heading: "You’re up to date",
			Text:    "No follow-ups, deadlines or appointments in the next seven days.",
			Actions: []link{{Label: "Browse leads →", Href: a.href(leadsScreen)}},
		}
	case spec == submittedList && !filtered:
		return &emptyState{Heading: "No submitted applications", Text: "Applications appear here after you record a submission."}
	}

	e := &emptyState{Heading: "No matching applications", Text: "Try another company, title or Track."}
	switch {
	case filtered:
		// The design's no-match state, with Clear filters.
		if spec == todayList && len(found.expired) > 0 {
			return &emptyState{Heading: "No upcoming tasks", Text: "Open Expired deadlines to review past closing dates."}
		}
		if spec == todayList {
			e.Text = "No results in Today. Try another company, title or Track."
		}
		if spec == submittedList {
			e.Text = "Try another status, company, title, person or Track."
		}
		e.Clear = a.address(spec.screen, state.cleared())
		if state.text != "" {
			e.Heading = "No matching applications for “" + state.text + "”"
		}
	case spec == todayList:
		e = &emptyState{Heading: "Nothing in " + v.label, Text: "Choose another view."}
	default:
		// An empty view with no filter: plain "No …" heading.
		e = &emptyState{
			Heading: emptyViewHeading(spec, v),
			Text:    "Choose another view.",
			Primary: &emptyAction{Label: "Add a lead", Get: a.path("/leads/add")},
		}
	}
	if spec == searchList {
		return e
	}
	// Where else the filters find something: another view here, then anywhere at all.
	if spec.list != "" {
		q.Screen, q.View = spec.list, v.view
		for _, m := range x.Elsewhere(q) {
			if m.Screen != spec.list {
				continue
			}
			for _, c := range spec.views {
				if c.view == m.View {
					there := state
					there.view, there.sort, there.app, there.auto = c.value, "", "", false
					e.Actions = append(e.Actions, link{Label: strconv.Itoa(m.Count) + " in " + c.label, Href: a.address(spec.screen, there)})
				}
			}
		}
	}
	if filtered {
		search := listState{text: state.text}
		if spec != todayList {
			search.from = spec.key
		}
		e.Actions = append(e.Actions, link{Label: "Search all applications", Href: a.address(searchScreen, search)})
	}
	return e
}

// emptyViewHeading is "No …" for a list view with nothing in it.
func emptyViewHeading(spec *listSpec, v viewChoice) string {
	switch spec {
	case leadsList:
		switch v.view {
		case tracker.ViewDismissed:
			return "No dismissed Leads"
		case tracker.ViewFiltered:
			return "No Leads a Search rule dismissed"
		}
		return "No Leads"
	case draftsList:
		if v.view == tracker.ViewDeadlines {
			return "No Leads or Drafts with a close date yet"
		}
		return "No Drafts yet"
	case pipelineList:
		switch v.view {
		case tracker.ViewApplied:
			return "No Applied Applications yet"
		case tracker.ViewInterviewing:
			return "No Interviewing Applications yet"
		case tracker.ViewOffer:
			return "No Offers yet"
		case tracker.ViewClosed:
			return "No closed Applications yet"
		case tracker.ViewFollowUps:
			return "No Applications due a Follow-up yet"
		}
		return "No Applications yet"
	}
	return "No Applications"
}

// unreadable is the state for an Application whose record cannot be read. It names the
// file and the line only: the store's reason can quote the file (ADR-0005). In a SQLite
// Workspace the record is a row, so it names the folder and offers no file to edit.
func (a *app) unreadable(r store.Application) *errorState {
	file, line := a.unreadableAt(r)
	if a.workspace.HasDocumentHistory() {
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

// mcpConnect is how an MCP client starts the server (docs/reference/mcp.md). The desktop builds no
// document and runs no Sweep itself: the Owner asks their AI client.
const mcpConnect = "claude mcp add rolecall -- rolecall mcp"

// setupSummary is the short, read-only internal/doctor summary shown on first run: what
// the local setup still needs, and how to connect the AI client that prepares documents
// and runs a Sweep. It never reads the Workspace and starts no program.
type setupSummary struct {
	// Missing is one line per dependency doctor did not find, in doctor's own words.
	Missing []string
	// Connect is how the client is added; Docs is where the guide is.
	Connect, Docs string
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
			a.firstRun = &setupSummary{Connect: mcpConnect, Docs: doctor.MCPDocsURL, Timeout: true}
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
	summary := &setupSummary{Connect: mcpConnect, Docs: doctor.MCPDocsURL}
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
