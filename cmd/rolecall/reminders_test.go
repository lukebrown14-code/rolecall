package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestNativeReminder(t *testing.T) {
	testenv.SkipOnWindows(t, "there are no Windows reminders yet (#509)")
	for _, tc := range []struct{ platform, command string }{{"linux", "notify-send"}, {"darwin", "osascript"}} {
		t.Run(tc.platform, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			send := func() error { return nativeReminder(context.Background(), tc.platform, "Synthetic reminder") }
			if send() == nil {
				t.Fatal("missing program accepted")
			}
			for _, status := range []string{"0", "1"} {
				script := "#!/bin/sh\ncase \"$*\" in *'Synthetic reminder'*) exit " + status + ";; *) exit 2;; esac\n"
				if err := os.WriteFile(filepath.Join(dir, tc.command), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				if err := send(); (err == nil) != (status == "0") {
					t.Fatalf("exit %s: %v", status, err)
				}
			}
		})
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
