// Package process is Rolecall's boundary for starting external programs.
package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrHeld reports that a program was not started, because the Owner has a question to answer first.
var ErrHeld = errors.New("answer the Editor question first")

// starts is shared by programs that are starting, and taken whole by Hold.
var starts sync.RWMutex

// Hold stops this copy of Rolecall starting any program until release, so that none can cover a
// question. It first waits for the starts and the short commands in progress, until ctx ends.
func Hold(ctx context.Context) (release func(), err error) {
	const retry = 10 * time.Millisecond
	// Lock would refuse a start made inside another one, which UnlessHeld allows.
	for !starts.TryLock() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(retry):
		}
	}
	return sync.OnceFunc(starts.Unlock), nil
}

// UnlessHeld runs start, which opens another program, or returns ErrHeld. Every function here that
// starts a program goes through it. Call it directly only for a start the system makes for us.
func UnlessHeld(start func() error) error {
	if !starts.TryRLock() {
		return ErrHeld
	}
	defer starts.RUnlock()
	return start()
}

type CapturedResult struct {
	Stdout string
	Stderr string
	Err    error
}

func Command(name string, args ...string) *exec.Cmd {
	path, err := commandPath(name)
	cmd := exec.Command(path, args...)
	prepareCommand(cmd, name, err)
	return cmd
}

func prepareCommand(cmd *exec.Cmd, name string, err error) {
	if err != nil {
		cmd.Err = err
	}
	cmd.Args[0] = name
	background(cmd)
}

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

// command is job ready to run, killed when ctx ends.
func (job Job) command(ctx context.Context) *exec.Cmd {
	path, err := commandPath(job.Name)
	c := exec.CommandContext(ctx, path, job.Args...)
	prepareCommand(c, job.Name, err)
	c.Dir = job.Dir
	c.Stdin = strings.NewReader(job.Stdin)
	if len(job.Env) > 0 {
		c.Env = append(os.Environ(), job.Env...)
	}
	c.WaitDelay = killWait
	return c
}

// Capture runs job to completion and captures what it printed. The program is killed
// when ctx ends or after timeout, and Err then wraps the context's error. Hold waits for the
// whole run, as a notification can show just before its command ends.
func Capture(ctx context.Context, timeout time.Duration, job Job) CapturedResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := job.command(ctx)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := UnlessHeld(c.Run)
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%s was stopped: %w", job.Name, ctx.Err())
	}
	return CapturedResult{Stdout: stdout.String(), Stderr: stderr.String(), Err: err}
}

// RunStreaming runs a background job and streams stdout to a caller that can bound
// and interpret it. Stderr goes to the null device.
func RunStreaming(ctx context.Context, job Job, stdout io.Writer) error {
	cmd := job.command(ctx)
	cmd.Stdout = stdout
	return run(cmd)
}

// run runs c to completion. Only its start can be held.
func run(c *exec.Cmd) error {
	if err := UnlessHeld(c.Start); err != nil {
		return err
	}
	return c.Wait()
}

// Start begins c and returns at once, without waiting for it: the Owner's Editor runs on
// after the request that opened it, and the request never blocks on it. The child is reaped
// when it exits. c's standard streams are the null device unless the caller set them.
func Start(c *exec.Cmd) error {
	if err := UnlessHeld(c.Start); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}

// Run runs a program to completion and returns its exit status, discarding what it prints:
// for a program that can run for long and print without end. A program that could not be
// run at all is an error.
func Run(name string, args ...string) (status int, err error) {
	err = run(Command(name, args...))
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

// RunInForeground runs job in place of this program: with its standard streams and until it
// ends. A request to stop this program is passed on to it. An interrupt from the terminal
// already reaches both, and only has to be waited out. A program that could not be run at all
// is an error.
func RunInForeground(job Job) (status int, err error) {
	c := Command(job.Name, job.Args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), job.Env...)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := UnlessHeld(c.Start); err != nil {
		return 0, err
	}
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	for {
		select {
		case s := <-signals:
			if s == syscall.SIGTERM {
				_ = c.Process.Signal(s)
			}
		case err := <-ended:
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				// A program ended by a signal has no status of its own.
				return max(exit.ExitCode(), 1), nil
			}
			return 0, err
		}
	}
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

// OnPath reports whether a program is on PATH for callers that launch it themselves.
func OnPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// QuoteShellArgument wraps s in single quotes for /bin/sh so it stays one argument however
// it is spelled: spaces stay inside, and an embedded quote is spliced to '\”.
func QuoteShellArgument(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
