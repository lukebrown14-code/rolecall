package main

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/process"
)

const (
	reminderPollInterval   = 30 * time.Second
	reminderCommandTimeout = 5 * time.Second
)

func runReminders(ctx context.Context, server *screens.Server) {
	runRemindersEvery(ctx, server, reminderPollInterval, func(body string) error {
		return nativeReminder(ctx, runtime.GOOS, body)
	})
}

func runRemindersEvery(ctx context.Context, server *screens.Server, interval time.Duration, notify func(string) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		server.CheckReminders(ctx, notify)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func nativeReminder(ctx context.Context, platform, body string) error {
	var job process.Job
	switch platform {
	case "linux":
		job = process.Job{Name: "notify-send", Args: []string{"--app-name=Rolecall", "Rolecall", body}}
	case "darwin":
		job = process.Job{Name: "osascript", Args: []string{"-e", `on run argv
display notification (item 1 of argv) with title "Rolecall"
end run`, body}}
	default:
		return errors.New("native reminders unavailable")
	}
	return process.Capture(ctx, reminderCommandTimeout, job).Err
}
