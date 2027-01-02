package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestNativeReminder(t *testing.T) {
	testenv.SkipOnWindows(t, "uses Unix shell stand-ins for notification commands")
	for _, tc := range []struct{ platform, command string }{{"linux", "notify-send"}, {"darwin", "osascript"}} {
		t.Run(tc.platform, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			logPath := filepath.Join(t.TempDir(), "args")
			t.Setenv("ROLECALL_NOTIFY_ARGS", logPath)
			send := func() error { return nativeReminder(context.Background(), tc.platform, "Synthetic reminder") }
			if send() == nil {
				t.Fatal("missing program accepted")
			}
			script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$ROLECALL_NOTIFY_ARGS\"\n"
			if err := os.WriteFile(filepath.Join(dir, tc.command), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := send(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			args := string(got)
			if !strings.Contains(args, "Synthetic reminder") {
				t.Fatalf("notification args = %q, missing today's reminder wording", args)
			}
			if tc.platform == "linux" && !strings.Contains(args, "--app-name=Rolecall Rolecall ") {
				t.Fatalf("Linux notification args = %q, want Rolecall application name and title", args)
			}
			if tc.platform == "darwin" && !strings.Contains(args, `with title "Rolecall"`) {
				t.Fatalf("macOS notification script = %q, want Rolecall title", args)
			}
			if err := os.WriteFile(filepath.Join(dir, tc.command), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := send(); err == nil {
				t.Fatal("failed system command accepted")
			}
			release, err := process.Hold(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			// Only this error keeps the reminder for later.
			if err := send(); !errors.Is(err, process.ErrHeld) {
				t.Fatalf("behind a question: %v, want ErrHeld", err)
			}
		})
	}
}

// reminderServer is a run on the Workspace at root. It ends with the test.
func reminderServer(t *testing.T, root string, options ...screens.Option) *screens.Server {
	t.Helper()
	workspace, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	server, err := screens.Listen(workspace, options...)
	if err != nil {
		_ = workspace.Close()
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server
}

// workspaceWithInterview is a new Workspace with one interview, at the given time.
func workspaceWithInterview(t *testing.T, at time.Time) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = workspace.SaveApplicationEvent("SWE/fern", 0, 0, store.EventDetails{
		Kind: "interview", Title: "Synthetic interview", At: at.Format(store.NextStepDateTimeLayout),
	})
	if err := errors.Join(err, workspace.Close()); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAHungReminderDoesNotHoldUpClosing(t *testing.T) {
	testenv.SkipOnWindows(t, "uses Unix shell stand-ins for notification commands")
	command := "notify-send"
	if runtime.GOOS == "darwin" {
		command = "osascript"
	}
	dir, home := t.TempDir(), t.TempDir()
	marker := filepath.Join(home, "started")
	t.Setenv("PATH", dir)
	t.Setenv("ROLECALL_NOTIFY_STARTED", marker)
	script := "#!/bin/sh\n: > \"$ROLECALL_NOTIFY_STARTED\"\nexec /bin/sleep 60\n"
	if err := os.WriteFile(filepath.Join(dir, command), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	server := reminderServer(t, workspaceWithInterview(t, at),
		screens.WithClock(func() time.Time { return at }),
		screens.WithMachine(screens.Machine{
			Path: filepath.Join(home, "config.toml"),
			Read: func() (config.Config, error) { return config.Config{InterviewAlert: "0"}, nil },
		}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		runReminders(ctx, server)
		close(done)
	}()
	for deadline := time.Now().Add(4 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in command did not start")
		}
	}
	closing := time.Now()
	cancel()
	<-done
	// Without the cancel the command ends at its own limit.
	if took := time.Since(closing); took > reminderCommandTimeout/2 {
		t.Errorf("closing took %v with a hung notification command", took)
	}
}

// Two copies of Rolecall share a Workspace. The interview falls due only once both have looked, and
// is told once, also after Rolecall opens again.
func TestRunRemindersChecksOnAShortIntervalAndClaimsOnce(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	root, path := workspaceWithInterview(t, at), filepath.Join(t.TempDir(), "config.toml")
	var due atomic.Bool
	delivered := make(chan string, 8)
	run := func() (checks func(int64), stop func()) {
		var reads atomic.Int64
		server := reminderServer(t, root,
			screens.WithClock(func() time.Time {
				if due.Load() {
					return at
				}
				return at.Add(-time.Minute)
			}),
			screens.WithMachine(screens.Machine{Path: path, Read: func() (config.Config, error) {
				reads.Add(1)
				return config.Config{InterviewAlert: "0"}, nil
			}}))
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			runRemindersEvery(ctx, server, 5*time.Millisecond, func(body string) error {
				delivered <- body
				return nil
			})
			close(done)
		}()
		// checks waits for n more checks to have ended: each reads config.toml once.
		checks = func(n int64) {
			t.Helper()
			until := reads.Load() + n + 1
			for deadline := time.Now().Add(20 * time.Second); reads.Load() < until; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("Rolecall stopped looking for reminders")
				}
			}
		}
		return checks, func() {
			cancel()
			<-done
			server.Close()
		}
	}
	first, stopFirst := run()
	second, stopSecond := run()
	first(1)
	second(1)
	if len(delivered) != 0 {
		t.Fatalf("%q was sent before it was due", <-delivered)
	}
	due.Store(true)
	first(3)
	second(3)
	stopFirst()
	stopSecond()
	third, stopThird := run()
	third(3)
	stopThird()
	close(delivered)
	var got []string
	for body := range delivered {
		got = append(got, body)
	}
	if want := []string{"Interview reminder. Open Rolecall for details."}; !slices.Equal(got, want) {
		t.Errorf("notifications = %q, want %q", got, want)
	}
}

func TestNativeReminderSmoke(t *testing.T) {
	if os.Getenv("ROLECALL_SMOKE_REMINDER") != "1" {
		t.Skip("set ROLECALL_SMOKE_REMINDER=1 to send a synthetic desktop notification")
	}
	if err := nativeReminder(t.Context(), runtime.GOOS, "Synthetic reminder. No action needed."); err != nil {
		t.Fatal(err)
	}
}

func TestStopRemindersWaitsForTheWorker(t *testing.T) {
	cancelled, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	stop := startReminders(t.Context(), nil, func(ctx context.Context, _ *screens.Server) {
		defer close(ended)
		<-ctx.Done()
		close(cancelled)
		<-release
	})
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	<-cancelled
	select {
	case <-stopped:
		t.Error("stop returned before the reminder worker ended")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-stopped
	select {
	case <-ended:
	default:
		t.Error("stop returned with the reminder worker still running")
	}
}
