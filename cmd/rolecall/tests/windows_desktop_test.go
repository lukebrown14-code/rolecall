//go:build windows

package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The renamed test executable stands in for programs that open visible windows.
func init() {
	dir := os.Getenv("ROLECALL_WINDOWS_DESKTOP_TEST")
	if dir == "" {
		return
	}
	binary, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Dir(binary), dir) {
		return
	}
	name := filepath.Base(binary)
	switch name {
	case "rundll32.exe":
		data, err := json.Marshal(os.Args[1:])
		if err != nil || writeWindowsDesktopMarker(dir, "opened.json", data) != nil {
			os.Exit(1)
		}
	case "powershell.exe":
		if !strings.Contains(strings.Join(os.Args[1:], " "), "CreateToastNotifier") ||
			os.Getenv("ROLECALL_REMINDER_BODY") != "Interview reminder. Open Rolecall for details." {
			os.Exit(2)
		}
		if writeWindowsDesktopMarker(dir, "started", []byte(strconv.Itoa(os.Getpid()))) != nil {
			os.Exit(3)
		}
		time.Sleep(time.Minute)
	default:
		return
	}
	os.Exit(0)
}

func writeWindowsDesktopMarker(dir, name string, data []byte) error {
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func windowsDesktopCommand(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(binary, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROLECALL_WINDOWS_DESKTOP_TEST", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func waitForWindowsDesktopMarker(t *testing.T, path string) []byte {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		data, err := os.ReadFile(path)
		if err == nil && len(data) != 0 {
			return data
		}
	}
	t.Fatalf("Windows desktop command did not write %s", filepath.Base(path))
	return nil
}

func TestWindowsBrowserModeOpensThePrivateSignInPage(t *testing.T) {
	buildNoGUIRolecall(t)
	temp := filepath.Join(t.TempDir(), "Browser handoff")
	if err := os.Mkdir(temp, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMP", temp)
	t.Setenv("TEMP", temp)
	dir := windowsDesktopCommand(t, "rundll32.exe")
	startChild(t, t.TempDir(), "--browser", "--dir", legacyWorkspace(t))
	data := waitForWindowsDesktopMarker(t, filepath.Join(dir, "opened.json"))
	var args []string
	if err := json.Unmarshal(data, &args); err != nil {
		t.Fatal(err)
	}
	if len(args) != 2 || args[0] != "url.dll,FileProtocolHandler" || !filepath.IsAbs(args[1]) || filepath.Base(args[1]) != "open-rolecall.html" {
		t.Fatalf("Windows browser opener arguments = %q", args)
	}
	if _, err := os.Stat(args[1]); err != nil {
		t.Fatalf("browser handoff page: %v", err)
	}
}

func TestWindowsDesktopPipeStopsItsReminderProcess(t *testing.T) {
	dir := windowsDesktopCommand(t, "powershell.exe")
	workspace, home := workspaceWithDueInterview(t)
	p := startParent(t, home, "--dir", workspace)
	p.open()
	pid, err := strconv.ParseUint(string(waitForWindowsDesktopMarker(t, filepath.Join(dir, "started"))), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	defer func() {
		// Reap the test helper even if the shutdown assertion fails.
		if state, _ := windows.WaitForSingleObject(handle, 0); state == uint32(windows.WAIT_TIMEOUT) {
			_ = windows.TerminateProcess(handle, 1)
			_, _ = windows.WaitForSingleObject(handle, 5000)
		}
	}()
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.waitForExit(); err != nil {
		t.Fatal(err)
	}
	if state, err := windows.WaitForSingleObject(handle, 0); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("notification process still running after Go exited: state %d, error %v", state, err)
	}
}
