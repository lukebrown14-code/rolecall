package doctor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

// RunProgram runs a program to completion, as process.Output does.
type RunProgram func(name string, args ...string) (stdout, stderr string, status int, err error)

// ScriptsReport is what the Plugin's own checks say about a Workspace: Problems stop the
// scripts using it, Warnings want a look.
type ScriptsReport struct {
	Problems []string
	Warnings []string
}

// listedFolders is the most folders a folder warning names before counting the rest.
const listedFolders = 5

// CheckPlugin asks the Plugin's scripts about the Workspace, so doctor judges
// workspace.json by the rules the Sweep uses: sweep.py --check-config, then
// check-jobs.py. Both only read. It reports nothing without a Plugin, a Workspace or
// Python, which the setup checks name themselves. A nil run uses process.Output.
func CheckPlugin(plugin, workspace string, run RunProgram) ScriptsReport {
	var report ScriptsReport
	if plugin == "" || workspace == "" {
		return report
	}
	if run == nil {
		run = process.Output
	}
	// call runs one script; ok is false when it is absent or Python cannot be run.
	call := func(script string, args ...string) (path, stdout, stderr string, status int, ok bool) {
		path = filepath.Join(plugin, "scripts", script)
		if _, err := os.Stat(path); err != nil {
			return path, "", "", 0, false
		}
		// -B leaves no __pycache__ behind in the Plugin.
		argv := append([]string{"-B", path, "--data", workspace}, args...)
		stdout, stderr, status, err := run(toolPython, argv...)
		return path, stdout, stderr, status, err == nil
	}
	failed := func(script, stderr string) {
		lines := nonBlankLines(stderr)
		why := "no message"
		if len(lines) > 0 {
			why = lines[len(lines)-1]
		}
		report.Warnings = append(report.Warnings, fmt.Sprintf("the Plugin's %s could not run: %s", script, why))
	}

	if _, stdout, stderr, status, ok := call("sweep.py", "--check-config"); ok {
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
			failed("sweep.py --check-config", stderr)
		}
	}

	if path, stdout, stderr, _, ok := call("check-jobs.py", "--json"); ok {
		var found []struct{ Folder, Problem string }
		if err := json.Unmarshal([]byte(stdout), &found); err != nil {
			failed("check-jobs.py", stderr)
			return report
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
		if len(found) > 0 {
			summary := fmt.Sprintf("Application folders needing attention: %d%s", len(folders), strings.Join(named, ""))
			if rest := len(found) - len(named); rest > 0 {
				summary += fmt.Sprintf("\n  and %d more", rest)
			}
			summary += fmt.Sprintf("\n  list them all: python3 %s --data %s", shellQuote(path), shellQuote(workspace))
			report.Warnings = append(report.Warnings, summary)
		}
	}
	return report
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
