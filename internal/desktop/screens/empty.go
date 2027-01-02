package screens

import (
	"cmp"
	"crypto/rand"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The empty and first-run states. Setup that is not done is always a warning: the desktop
// still opens and reads.

// emptyAction is a state's one primary action. Get opens a dialog (the Add form); Href is
// a plain link.
type emptyAction struct {
	Label, Href, Get string
}

// firstTrack is the Track the first role goes on when there is none yet. Settings renames it.
const firstTrack = "General"

// welcomeSteps is Today on a Workspace with no Applications: three things to do, in the order
// that helps. Named and Client are set once those two are done.
type welcomeSteps struct {
	Add, Nonce, From, Track string // the form, which posts to the Add dialog's address
	Named                   bool
	Contact, Import         string
	Client, Connect         string
	Setup                   *setupSummary
}

func (a *app) welcome() *welcomeSteps {
	w := &welcomeSteps{
		Add: a.path(addPath), Nonce: rand.Text(), From: todayScreen.Path,
		Contact: a.profileHref(profilePageNamed(profileHeadingContact).Parts[0]),
		Import:  a.profileHref(profilePageNamed(pageImport).Parts[0]),
		Connect: a.settingsHref(settingsView{Page: pageConnectAI}),
		Setup:   a.firstRunSummary(),
	}
	tracks, _ := a.workspace.Tracks()
	w.Track = cmp.Or(append(tracks, firstTrack)...)
	if profile, err := a.workspace.ReadMasterProfile(); err == nil {
		_, missing := store.ContactFields(string(profile.Bytes()))
		w.Named = len(missing) == 0
	}
	if last, ok := a.workspace.LastClientConnection(); ok {
		w.Client = store.DisplayText(last.Name)
	}
	return w
}

// noneYet is a list in a Workspace with no Applications.
func (a *app) noneYet() *emptyState {
	return &emptyState{
		Heading: "No applications yet",
		Text:    "Add your first role to get started.",
		Primary: &emptyAction{Label: wordAddLead, Get: a.path(addPath)},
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
// this computer still needs. It never reads the Workspace and starts no program.
type setupSummary struct {
	// Missing is one line per dependency doctor did not find, in doctor's own words.
	Missing []string
	// Timeout is set when the checks did not finish in time: Missing is then empty.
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
			a.firstRun = &setupSummary{Timeout: true}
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
	summary := &setupSummary{}
	for _, check := range checks {
		if check.Found {
			continue
		}
		line := check.Name
		if check.Detail != "" {
			line += " (" + check.Detail + ")"
		}
		if check.Hint != "" {
			line += ": " + check.Hint
		}
		summary.Missing = append(summary.Missing, line)
	}
	return summary
}
