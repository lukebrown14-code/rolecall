package main_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// --help lists only the kept subcommands and public flags, omits hidden fallback flags and
// removed commands, and asking for help is not a failure.
func TestCLIHelpListsSubcommandsAndExitsZero(t *testing.T) {
	binary := buildRolecall(t)
	for _, args := range [][]string{{"--help"}, {"mcp", "--help"}, {"export", "--help"}, {"doctor", "--help"}} {
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("%v: exit %v\n%s", args, err, out)
		}
		if strings.Contains(string(out), "help requested") {
			t.Errorf("%v prints the flag package's error:\n%s", args, out)
		}
		if args[0] == "--help" {
			text := string(out)
			for _, want := range []string{"rolecall mcp", "rolecall export", "rolecall approve-editor", "rolecall restore BACKUP NEW-DIR", "rolecall doctor", "--dir", "--version"} {
				if !strings.Contains(text, want) {
					t.Errorf("--help missing %q:\n%s", want, text)
				}
			}
			for _, forbidden := range []string{"--browser", "-browser", "--no-open", "-no-open", "rolecall serve", "rolecall init", "rolecall move", "rolecall now"} {
				if strings.Contains(text, forbidden) {
					t.Errorf("--help must not list %q:\n%s", forbidden, text)
				}
			}
		}
	}
}

// Each removed subcommand prints a short "removed" message to stderr naming its replacement
// and exits non-zero, regardless of any trailing flags or arguments.
func TestCLIRemovedCommandsPrintReplacementAndExitNonZero(t *testing.T) {
	binary := buildRolecall(t)
	cases := []struct {
		name         string
		args         []string
		replacements []string
	}{
		{
			name:         "serve",
			args:         []string{"serve"},
			replacements: []string{"removed", "`rolecall`", "`rolecall --browser`"},
		},
		{
			name:         "serve with flags",
			args:         []string{"serve", "--no-open", "--dir", "/tmp"},
			replacements: []string{"removed", "`rolecall --browser`"},
		},
		{
			name:         "init",
			args:         []string{"init"},
			replacements: []string{"removed", "`rolecall`", "Switch Workspace"},
		},
		{
			name:         "init with path",
			args:         []string{"init", "~/jobs"},
			replacements: []string{"removed", "`rolecall`"},
		},
		{
			name:         "move",
			args:         []string{"move", "jobs/SWE/fern", "applied"},
			replacements: []string{"removed", "Desktop app", "`rolecall mcp`"},
		},
		{
			name:         "now",
			args:         []string{"now", "--list"},
			replacements: []string{"removed", "Today"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(binary, tc.args...)
			cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()
			if err == nil {
				t.Fatalf("%v succeeded, want non-zero exit; stdout=%q stderr=%q", tc.args, stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("%v wrote to stdout: %q", tc.args, stdout.String())
			}
			msg := stderr.String()
			for _, want := range tc.replacements {
				if !strings.Contains(msg, want) {
					t.Errorf("%v stderr = %q, want %q", tc.args, msg, want)
				}
			}
		})
	}
}

// doctor takes no path: a Workspace named without --dir is refused, not ignored, as the
// checks would otherwise report on another Workspace.
func TestCLIDoctorRefusesAnArgument(t *testing.T) {
	binary := buildRolecall(t)
	for _, args := range [][]string{{"doctor", "/some/workspace"}, {"doctor", "--fix", "/some/workspace"}} {
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		if code := cmd.ProcessState.ExitCode(); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
		if got := stderr.String(); !strings.Contains(got, "usage: rolecall doctor") || !strings.Contains(got, "--dir PATH") || !strings.Contains(got, "doctor takes no arguments") {
			t.Errorf("%v: stderr = %q", args, got)
		}
		if stdout.Len() != 0 {
			t.Errorf("%v ran the checks:\n%s", args, &stdout)
		}
	}
}

// A flag doctor does not know is a usage error: status 2, and the usage text on stderr.
func TestDoctorUnknownFlagIsAUsageError(t *testing.T) {
	binary := buildRolecall(t)
	cmd := exec.Command(binary, "doctor", "--bogus")
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("exit = %v, want status 2; output:\n%s", err, out)
	}
	if !strings.Contains(string(out), "usage: rolecall doctor") {
		t.Errorf("no usage text:\n%s", out)
	}
}
