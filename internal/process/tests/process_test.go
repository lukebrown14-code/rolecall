package tests

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestDetectWSL(t *testing.T) {
	for _, tc := range []struct {
		name, distro, version string
		want                  bool
	}{
		{"distro name set", "Ubuntu", "", true},
		{"microsoft kernel", "", "Linux version 5.15.1-microsoft-standard-WSL2", true},
		{"mixed case", "", "Linux version 4.4.0-Microsoft", true},
		{"plain linux", "", "Linux version 6.1.0-generic", false},
		{"nothing", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := process.DetectWSL(tc.distro, tc.version); got != tc.want {
				t.Fatalf("DetectWSL(%q, %q) = %v, want %v", tc.distro, tc.version, got, tc.want)
			}
		})
	}
}

// fakeBin puts executable shell scripts on an otherwise empty PATH.
func fakeBin(t *testing.T, scripts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, testenv.Exe(name)), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("WAYLAND_DISPLAY", "")
	return dir
}

func TestOnPath(t *testing.T) {
	fakeBin(t, map[string]string{"present-tool": "exit 0"})
	if !process.OnPath("present-tool") || process.OnPath("absent-tool") {
		t.Fatal("OnPath did not tell an installed program from a missing one")
	}
}

// Capture runs in the folder asked for, hands over stdin and the added environment, and
// passes each argument as it is: no shell reads them.
func TestCaptureRunsWithoutAShell(t *testing.T) {
	testenv.SkipOnWindows(t, "the stand-in program is a /bin/sh script")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got := process.Capture(t.Context(), time.Minute, process.Job{
		Name:  "/bin/sh",
		Args:  []string{"-c", `pwd; /bin/cat; echo "$ADDED $1" >&2; exit 3`, "sh", "a b $(echo no)"},
		Dir:   dir,
		Stdin: "from stdin\n",
		Env:   []string{"ADDED=extra"},
	})
	var exit *exec.ExitError
	if !errors.As(got.Err, &exit) || exit.ExitCode() != 3 {
		t.Errorf("err = %v, want exit 3", got.Err)
	}
	if got.Stdout != dir+"\nfrom stdin\n" || got.Stderr != "extra a b $(echo no)\n" {
		t.Errorf("stdout %q, stderr %q", got.Stdout, got.Stderr)
	}
}

func TestCaptureStopsOnTimeoutAndCancel(t *testing.T) {
	testenv.SkipOnWindows(t, "the stand-in program is a /bin/sh script")
	// The sleep is the shell's child, which keeps the output open after the shell dies.
	slow := process.Job{Name: "/bin/sh", Args: []string{"-c", "/bin/sleep 30; echo late"}}
	start := time.Now()
	if got := process.Capture(t.Context(), 100*time.Millisecond, slow); !errors.Is(got.Err, context.DeadlineExceeded) {
		t.Errorf("timeout: err = %v", got.Err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if got := process.Capture(ctx, time.Minute, slow); !errors.Is(got.Err, context.Canceled) {
		t.Errorf("cancel: err = %v", got.Err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s: the program was waited for", took)
	}
}

// Run keeps none of what a program prints: one that never stops printing, such as a
// browser logging to its terminal, must not fill rolecall's memory.
func TestRunDiscardsOutput(t *testing.T) {
	const limit = 1 << 20
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	status, err := process.Run("sh", "-c", "head -c 33554432 /dev/zero; head -c 33554432 /dev/zero >&2; exit 3")
	runtime.ReadMemStats(&after)
	if err != nil || status != 3 {
		t.Fatalf("Run = %d, %v; want 3 and no error", status, err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > limit {
		t.Errorf("64 MB of output cost %d bytes of memory, want under %d", used, limit)
	}
	if _, err := process.Run(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a program that does not exist gave no error")
	}
}

// No way to start a program goes round Hold: each is refused until release.
func TestHoldStopsEveryStart(t *testing.T) {
	testenv.SkipOnWindows(t, "the stand-in program is a /bin/sh script")
	ran := filepath.Join(t.TempDir(), "ran")
	args := []string{"-c", `: > "$1"`, "sh", ran}
	job := process.Job{Name: "/bin/sh", Args: args}
	for name, start := range map[string]func() error{
		"Start":           func() error { return process.Start(process.Command("/bin/sh", args...)) },
		"Capture":         func() error { return process.Capture(t.Context(), time.Minute, job).Err },
		"RunStreaming":    func() error { return process.RunStreaming(t.Context(), job, io.Discard) },
		"Run":             func() error { _, err := process.Run("/bin/sh", args...); return err },
		"RunInForeground": func() error { _, err := process.RunInForeground(job); return err },
	} {
		release, err := process.Hold(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := start(); !errors.Is(err, process.ErrHeld) {
			t.Errorf("%s while held: %v, want ErrHeld", name, err)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Errorf("%s started the program while held", name)
		}
		release()
		release() // does nothing more
		if err := start(); err != nil {
			t.Errorf("%s after release: %v", name, err)
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if os.Remove(ran) == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s after release started nothing", name)
			}
		}
	}
}

// A short command can open its window just before it ends, so Hold waits for it, but not past ctx.
// A program that runs on, such as an Editor, is not waited for.
func TestHoldWaitsForShortCommandsOnly(t *testing.T) {
	testenv.SkipOnWindows(t, "the stand-in program is a /bin/sh script")
	began := make(chan struct{})
	stop := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		ended <- process.UnlessHeld(func() error { close(began); <-stop; return nil })
	}()
	<-began
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := process.Hold(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Hold during a command: %v, want it to give up with its context", err)
	}
	close(stop)
	if err := <-ended; err != nil {
		t.Fatal(err)
	}

	ctx, kill := context.WithCancel(t.Context())
	reader, writer := io.Pipe()
	go func() {
		ended <- process.RunStreaming(ctx, process.Job{Name: "/bin/sh", Args: []string{"-c", "echo up; exec /bin/sleep 60"}}, writer)
	}()
	if _, err := reader.Read(make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	waiting, cancelWait := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelWait()
	release, err := process.Hold(waiting)
	if err != nil {
		t.Errorf("Hold beside a program that runs on: %v", err)
	} else {
		release()
	}
	kill()
	<-ended
}
