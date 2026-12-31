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

// startReminders returns a stop function that waits for the notification command to be reaped.
func startReminders(ctx context.Context, server *screens.Server) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runReminders(ctx, server)
	}()
	return func() {
		cancel()
		<-done
	}
}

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
	case "windows":
		job = process.Job{
			Name: "powershell.exe",
			Args: []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", windowsReminderScript},
			Env:  []string{"ROLECALL_REMINDER_BODY=" + body},
		}
	default:
		return errors.New("native reminders unavailable")
	}
	return process.Capture(ctx, reminderCommandTimeout, job).Err
}

// The command is fixed. The reminder is passed as data and inserted as XML text.
// The per-user identity lets Windows attribute the notification to Rolecall in both modes.
const windowsReminderScript = `
$ErrorActionPreference = 'Stop'
$appId = 'Rolecall.Desktop'
$key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Software\Classes\AppUserModelId\' + $appId)
try {
    $key.SetValue('DisplayName', 'Rolecall')
} finally {
    $key.Dispose()
}
$manager = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType=WindowsRuntime]
$null = [Windows.UI.Notifications.ToastNotification, Windows.UI.Notifications, ContentType=WindowsRuntime]
$xml = $manager::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$text = $xml.GetElementsByTagName('text')
$text.Item(0).InnerText = 'Rolecall'
$text.Item(1).InnerText = $env:ROLECALL_REMINDER_BODY
$notifier = $manager::CreateToastNotifier($appId)
if ($notifier.Setting -ne 'Enabled') { throw 'Windows notifications for Rolecall are unavailable' }
$notifier.Show([Windows.UI.Notifications.ToastNotification]::new($xml))
`
