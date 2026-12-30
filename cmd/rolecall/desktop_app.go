package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
)

// The two programs are installed in one folder, and each finds the other there: the Desktop app
// (Electron's executable) starts `rolecall desktop-pipe` beside it, and `rolecall` starts
// desktopAppName beside itself. Packaging relies on this (docs/reference/desktop-packaging.md).
const desktopAppName = "rolecall-desktop"

// openingApp is set while the Desktop app is being opened. A `rolecall` that finds it set was
// started by the app in place of `rolecall desktop-pipe`, and would otherwise open it for ever.
const openingApp = "ROLECALL_OPENING_APP"

// findDesktopApp returns the Desktop app installed beside this program, or "" with the path it
// was looked for at. A link to this program, such as one on PATH, is followed first.
func findDesktopApp() (app, expected string, err error) {
	self, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return "", "", err
	}
	expected = filepath.Join(filepath.Dir(self), desktopAppName)
	if runtime.GOOS == "windows" {
		expected += ".exe"
	}
	info, err := os.Stat(expected)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", expected, nil
	case err != nil:
		return "", expected, err
	case !info.Mode().IsRegular():
		return "", expected, nil
	}
	return expected, expected, nil
}

// openDesktopApp runs the Desktop app until it closes, and ends with its status. The app says
// itself what went wrong.
func openDesktopApp(app, dir string) error {
	if os.Getenv(openingApp) != "" {
		return errors.New("The Desktop app could not start Rolecall. Install Rolecall again. This does not change your Workspace.")
	}
	job := process.Job{Name: app, Env: []string{openingApp + "=1"}}
	if dir != "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		abs, err := filepath.Abs(config.ExpandHome(home, dir))
		if err != nil {
			return err
		}
		job.Args = []string{"--rolecall-dir=" + abs}
	}
	status, err := process.RunInForeground(job)
	if err != nil {
		return fmt.Errorf("Could not open the Desktop app: %w", err)
	}
	if status != 0 {
		os.Exit(status)
	}
	return nil
}
