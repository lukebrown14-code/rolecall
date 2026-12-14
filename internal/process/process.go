// Package process is, with its terminal subpackage, rolecall's single boundary for
// starting external programs. It imports nothing of the terminal UI: what runs a program
// as a Bubble Tea command is in internal/process/terminal.
package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type CapturedResult struct {
	Stdout string
	Stderr string
	Err    error
}

func Command(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }

// Job is one background run with no terminal: a program, its arguments, the folder it
// starts in, what it reads and what its environment adds to ours. The arguments reach
// the program as they are; no shell reads them.
type Job struct {
	Name  string
	Args  []string
	Dir   string // empty means the caller's own
	Stdin string
	Env   []string // "KEY=value", over the inherited environment
}

// killWait bounds the wait for the output of a killed program's own children.
const killWait = time.Second

// Capture runs job to completion and captures what it printed. The program is killed
// when ctx ends or after timeout, and Err then wraps the context's error.
func Capture(ctx context.Context, timeout time.Duration, job Job) CapturedResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := exec.CommandContext(ctx, job.Name, job.Args...)
	c.Dir = job.Dir
	c.Stdin = strings.NewReader(job.Stdin)
	if len(job.Env) > 0 {
		c.Env = append(os.Environ(), job.Env...)
	}
	c.WaitDelay = killWait
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%s was stopped: %w", job.Name, ctx.Err())
	}
	return CapturedResult{Stdout: stdout.String(), Stderr: stderr.String(), Err: err}
}

// Start begins c and returns at once, without waiting for it: the Owner's Editor runs on
// after the request that opened it, and the request never blocks on it. The child is reaped
// when it exits. c's standard streams are the null device unless the caller set them.
func Start(c *exec.Cmd) error {
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}

// Output runs a program to completion and returns what it printed and its exit status.
// A program that could not be run at all is an error.
func Output(name string, args ...string) (stdout, stderr string, status int, err error) {
	c := Command(name, args...)
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	err = c.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out.String(), errOut.String(), exit.ExitCode(), nil
	}
	return out.String(), errOut.String(), 0, err
}

// Run runs a program to completion and returns its exit status, discarding what it prints:
// for a program that can run for long and print without end. A program that could not be
// run at all is an error.
func Run(name string, args ...string) (status int, err error) {
	err = Command(name, args...).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

// ErrNoClipboard means no clipboard program was found for this system.
var ErrNoClipboard = errors.New("no clipboard program found (pbcopy, wl-copy, xclip or xsel)")

// clipboardCommands are the programs that take text on stdin and put it on the system
// clipboard, in the order they are tried. Wayland's comes first where it applies.
func clipboardCommands(goos string, wayland bool) [][]string {
	if goos == "darwin" {
		return [][]string{{"pbcopy"}}
	}
	var cmds [][]string
	if wayland {
		cmds = append(cmds, []string{"wl-copy"})
	}
	return append(cmds, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
}

// CopyToClipboard puts text on the system clipboard with the first clipboard program
// installed, or returns ErrNoClipboard.
func CopyToClipboard(text string) error {
	for _, argv := range clipboardCommands(runtime.GOOS, os.Getenv("WAYLAND_DISPLAY") != "") {
		if _, err := exec.LookPath(argv[0]); err != nil {
			continue
		}
		c := Command(argv[0], argv[1:]...)
		c.Stdin = strings.NewReader(text)
		if output, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("%s failed: %s: %w", argv[0], strings.TrimSpace(string(output)), err)
		}
		return nil
	}
	return ErrNoClipboard
}

// InitGit creates a local repository for a newly initialized Workspace.
func InitGit(root string) error {
	cmd := Command("git", "init", "--quiet", root)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git init failed: %s: %w", strings.TrimSpace(string(output)), err)
	}
	return nil
}

// DetectWSL reports whether the given WSL_DISTRO_NAME value or /proc/version text
// belongs to Windows Subsystem for Linux.
func DetectWSL(distroName, procVersion string) bool {
	return distroName != "" || strings.Contains(strings.ToLower(procVersion), "microsoft")
}

// IsWSL reports whether rolecall is running under Windows Subsystem for Linux.
func IsWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	version, _ := os.ReadFile("/proc/version")
	return DetectWSL(os.Getenv("WSL_DISTRO_NAME"), string(version))
}

// OnPath reports whether a program is installed.
func OnPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// QuoteShellArgument wraps s in single quotes for /bin/sh so it stays one argument however
// it is spelled: spaces stay inside, and an embedded quote is spliced to '\”.
func QuoteShellArgument(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
