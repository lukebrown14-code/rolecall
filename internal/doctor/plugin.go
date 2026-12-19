package doctor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// ScriptsReport is what the Workspace settings check and the folder check say about a
// Workspace: Problems stop the Sweep using it, Warnings want a look.
type ScriptsReport struct {
	Problems []string
	Warnings []string
}

// listedFolders is the most folders a folder warning names before counting the rest.
const listedFolders = 5

// CheckPlugin checks the Workspace's settings by the rules the Sweep uses, then names the
// Application folders that need attention (store.BrokenFolders). Both only read. It reports
// nothing without a Plugin or a Workspace.
func CheckPlugin(plugin, workspace string) ScriptsReport {
	var report ScriptsReport
	if plugin == "" || workspace == "" {
		return report
	}
	sweepSettings(&report, workspace)
	brokenFolders(&report, workspace)
	return report
}

// sweepSettings adds what the Sweep's own reader (internal/sweep) says about workspace.json:
// a value it cannot use is a Problem, and a field nothing reads is a Warning. A Workspace
// that is not there says nothing: the Workspace check names it.
func sweepSettings(report *ScriptsReport, workspace string) {
	s, err := store.Open(workspace)
	if err != nil {
		return
	}
	defer func() { _ = s.Close() }()
	listing, err := sweep.ListSources(s)
	if err != nil {
		report.Problems = append(report.Problems, err.Error())
		return
	}
	report.Warnings = append(report.Warnings, listing.Warnings...)
}

// brokenFolders adds one warning naming the first Application folders that need attention.
// A Workspace that is not there says nothing: the Workspace check names it.
func brokenFolders(report *ScriptsReport, workspace string) {
	s, err := store.Open(workspace)
	if err != nil {
		return
	}
	defer func() { _ = s.Close() }()
	found, err := s.BrokenFolders()
	if err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("the Application folders could not be checked: %v", err))
		return
	}
	if len(found) == 0 {
		return
	}
	var folders, named []string
	for _, f := range found {
		if !slices.Contains(folders, f.Folder) {
			folders = append(folders, f.Folder)
		}
		if len(named) < listedFolders {
			named = append(named, "\n  "+f.Folder+": "+f.Problem)
		}
	}
	summary := fmt.Sprintf("Application folders needing attention: %d%s", len(folders), strings.Join(named, ""))
	if rest := len(found) - len(named); rest > 0 {
		summary += fmt.Sprintf("\n  and %d more", rest)
	}
	summary += "\n  list them all: ask your Harness to call the check_workspace tool"
	report.Warnings = append(report.Warnings, summary)
}
