package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestWindowsReminderShowsWhenSettingIsUnreadable(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		show          bool
	}{
		{"enabled", "return 'Enabled'", true},
		{"disabled", "return 'DisabledForUser'", false},
		{"unreadable", "return $null", true},
		{"getter fails", "throw 'setting unavailable'", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := `
$ErrorActionPreference = 'Stop'
$notifier = [pscustomobject]@{}
$notifier | Add-Member ScriptProperty Setting { ` + tc.setting + ` }
$notifier | Add-Member ScriptMethod Show { param($toast); [Console]::WriteLine($toast) }
$toast = 'toast shown'
` + showWindowsReminder
			got := runWindowsReminderScript(t.Context(), script, "")
			if shown := strings.TrimSpace(got.Stdout) == "toast shown"; shown != tc.show || (got.Err == nil) != tc.show {
				t.Fatalf("show wanted %t, stdout %q, stderr %q, error %v", tc.show, got.Stdout, got.Stderr, got.Err)
			}
		})
	}
}

// Closing Rolecall must not wait out the time limit of a slow reminder.
func TestWindowsReminderStopsWhenRolecallCloses(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(time.Second, cancel)
	start := time.Now()
	got := runWindowsReminderScript(ctx, "Start-Sleep 60", "")
	if took := time.Since(start); got.Err == nil || took > 10*time.Second {
		t.Fatalf("stopped after %v with error %v, want an error well before the time limit", took, got.Err)
	}
}
