package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"golang.org/x/sys/windows"
)

func windowsReminder(ctx context.Context, body string) error {
	return runWindowsReminderScript(ctx, windowsReminderScript, body).Err
}

func runWindowsReminderScript(ctx context.Context, script, body string) process.CapturedResult {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return process.CapturedResult{Err: err}
	}
	// PowerShell's first start on a busy computer can take over 20 seconds.
	return process.Capture(ctx, time.Minute, process.Job{
		Name: filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"),
		Args: []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script},
		Env:  []string{"ROLECALL_REMINDER_BODY=" + body},
	})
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
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
` + showWindowsReminder

const showWindowsReminder = `
$setting = $null
try { $setting = $notifier.Setting } catch { }
if ($null -ne $setting -and $setting -ne 'Enabled') { throw 'Windows notifications for Rolecall are unavailable' }
$notifier.Show($toast)
`
