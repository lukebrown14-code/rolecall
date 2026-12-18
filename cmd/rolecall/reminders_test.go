package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeReminder(t *testing.T) {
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
