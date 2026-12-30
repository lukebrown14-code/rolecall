package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestNativeReminder(t *testing.T) {
	testenv.SkipOnWindows(t, "there are no Windows reminders yet (#509)")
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
		})
	}
}

func TestNativeReminderStopsWhenTheRunCloses(t *testing.T) {
	testenv.SkipOnWindows(t, "there are no Windows reminders yet (#509)")
	command, name := "notify-send", runtime.GOOS
	if name == "darwin" {
		command = "osascript"
	}
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "started")
	t.Setenv("PATH", dir)
	t.Setenv("ROLECALL_NOTIFY_STARTED", marker)
	if err := os.WriteFile(filepath.Join(dir, command), []byte("#!/bin/sh\n/usr/bin/touch \"$ROLECALL_NOTIFY_STARTED\"\n/bin/sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- nativeReminder(ctx, name, "Synthetic reminder") }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in command did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled notification command returned nil")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("closing Rolecall waited for a hung notification command")
	}
}

func TestRunRemindersChecksOnAShortIntervalAndClaimsOnce(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	if _, err := workspace.SaveApplicationEvent("SWE/fern", 0, 0, store.EventDetails{
		Kind: "interview", Title: "Synthetic interview", At: now.Format(store.NextStepDateTimeLayout),
	}); err != nil {
		_ = workspace.Close()
		t.Fatal(err)
	}
	machinePath := filepath.Join(t.TempDir(), "config.toml")
	options := []screens.Option{
		screens.WithClock(func() time.Time { return now }),
		screens.WithMachine(screens.Machine{
			Path: machinePath,
			Read: func() (config.Config, error) { return config.Config{InterviewAlert: "0"}, nil },
		}),
	}
	first, err := screens.Listen(workspace, options...)
	if err != nil {
		_ = workspace.Close()
		t.Fatal(err)
	}
	second, err := screens.Listen(workspace, options...)
	if err != nil {
		first.Close()
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	delivered := make(chan string, 4)
	done := make(chan struct{}, 2)
	for _, server := range []*screens.Server{first, second} {
		go func(server *screens.Server) {
			runRemindersEvery(ctx, server, 5*time.Millisecond, func(body string) error {
				delivered <- body
				return nil
			})
			done <- struct{}{}
		}(server)
	}
	select {
	case got := <-delivered:
		if got != "Interview reminder. Open Rolecall for details." {
			t.Fatalf("reminder wording = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("the due reminder was not checked without a 30-second wait")
	}
	time.Sleep(60 * time.Millisecond)
	if len(delivered) != 0 {
		t.Fatalf("repeated reminder checks delivered %d more notifications", len(delivered))
	}
	cancel()
	for range 2 {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("reminder loop did not stop when the run closed")
		}
	}
	first.Close()
	second.Close()

	workspace, err = store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := screens.Listen(workspace, options...)
	if err != nil {
		_ = workspace.Close()
		t.Fatal(err)
	}
	defer reopened.Close()

	reopenCtx, reopenCancel := context.WithCancel(context.Background())
	reopenDone := make(chan struct{})
	go func() {
		runRemindersEvery(reopenCtx, reopened, 5*time.Millisecond, func(body string) error {
			delivered <- body
			return nil
		})
		close(reopenDone)
	}()
	time.Sleep(60 * time.Millisecond)
	reopenCancel()
	<-reopenDone
	if len(delivered) != 0 {
		t.Fatalf("reopening delivered another notification; queued bodies: %d", len(delivered))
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
