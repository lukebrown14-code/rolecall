package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// RunProgram runs a program to completion, as process.Output does.
type RunProgram func(name string, args ...string) (stdout, stderr string, status int, err error)

// ScriptsReport is what the Plugin's scripts and the folder check say about a Workspace:
// Problems stop the scripts using it, Warnings want a look.
type ScriptsReport struct {
	Problems []string
	Warnings []string
}

// listedFolders is the most folders a folder warning names before counting the rest.
const listedFolders = 5

// CheckPlugin asks the Plugin's sweep.py --check-config about the Workspace, so doctor
// judges workspace.json by the rules the Sweep uses, then names the Application folders
// that need attention (store.BrokenFolders). Both only read. It reports nothing without a
// Plugin or a Workspace, and nothing about workspace.json without Python, which the setup
// checks name themselves. A nil run uses process.Output.
func CheckPlugin(plugin, workspace string, run RunProgram) ScriptsReport {
	var report ScriptsReport
	if plugin == "" || workspace == "" {
		return report
	}
	if run == nil {
		run = process.Output
	}
	sweepConfig(&report, filepath.Join(plugin, "scripts", "sweep.py"), workspace, run)
	brokenFolders(&report, workspace)
	return report
}

// sweepConfig adds what sweep.py --check-config says. It says nothing when the script is
// absent or Python cannot be run.
func sweepConfig(report *ScriptsReport, path, workspace string, run RunProgram) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	// -B leaves no __pycache__ behind in the Plugin.
	stdout, stderr, status, err := run(toolPython, "-B", path, "--data", workspace, "--check-config")
	if err != nil {
		return
	}
	switch problems := nonBlankLines(stdout); {
	case status == 0:
		for _, line := range nonBlankLines(stderr) {
			if warning, found := strings.CutPrefix(line, "! "); found {
				report.Warnings = append(report.Warnings, warning)
			}
		}
	case status == 1 && len(problems) > 0:
		report.Problems = problems
	default:
		why := "no message"
		if lines := nonBlankLines(stderr); len(lines) > 0 {
			why = lines[len(lines)-1]
		}
		report.Warnings = append(report.Warnings, "the Plugin's sweep.py --check-config could not run: "+why)
	}
}

// brokenFolders adds one warning naming the first Application folders that need attention.
// A Workspace that is not there says nothing: the Workspace check names it.
func brokenFolders(report *ScriptsReport, workspace string) {
	s, err := store.Open(workspace)
	if err != nil {
		return
	}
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

// nonBlankLines are text's lines, trimmed, without the blank ones.
func nonBlankLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
