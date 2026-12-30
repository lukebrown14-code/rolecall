package process

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func background(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func commandPath(name string) (string, error) { return LookPath(name) }

// LookPath finds a native Windows executable. A batch shim would require cmd.exe,
// whose argument rules cannot safely carry arbitrary Workspace filenames.
func LookPath(name string) (string, error) {
	if name == "" {
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	if filepath.Ext(name) == "" {
		name += ".exe"
	}
	if !strings.EqualFold(filepath.Ext(name), ".exe") {
		return "", &exec.Error{Name: name, Err: errWindowsExecutable}
	}

	if filepath.IsAbs(name) {
		if executable(name) {
			return name, nil
		}
	} else if name == filepath.Base(name) && filepath.VolumeName(name) == "" {
		if path := searchWindowsPath(os.Getenv("PATH"), name); path != "" {
			return path, nil
		}
		const appPaths = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`
		for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
			if path := registryString(hive, appPaths+name, ""); executable(path) {
				return path, nil
			}
		}
		// Tool installers can update the registry while a desktop session still has
		// the old PATH. Some portable installs only drop an executable or shim.
		machinePath := registryString(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, "Path")
		userPath := registryString(registry.CURRENT_USER, "Environment", "Path")
		if path := searchWindowsPath(machinePath+";"+userPath, name); path != "" {
			return path, nil
		}
		for _, dir := range installDirectories() {
			if path := searchWindowsDir(dir, name); path != "" {
				return path, nil
			}
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

var errWindowsExecutable = errors.New("choose an executable ending in .exe")

func executable(path string) bool {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".exe") {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func searchWindowsPath(path, name string) string {
	for _, dir := range filepath.SplitList(path) {
		if path := searchWindowsDir(dir, name); path != "" {
			return path
		}
	}
	return ""
}

func searchWindowsDir(dir, name string) string {
	if path := filepath.Join(dir, name); executable(path) {
		return path
	}
	// VS Code and its variants put a batch launcher on PATH next to the GUI app.
	// Resolve the known native executable without running the launcher.
	switch strings.ToLower(name) {
	case "code.exe", "codium.exe", "cursor.exe":
		if strings.EqualFold(filepath.Base(dir), "bin") {
			if path := filepath.Join(filepath.Dir(dir), name); executable(path) {
				return path
			}
		}
	}
	return ""
}

func installDirectories() []string {
	var dirs []string
	for _, entry := range []struct{ variable, subdir string }{
		{"LOCALAPPDATA", `Microsoft\WinGet\Links`},
		{"LOCALAPPDATA", `Pandoc`},
		{"ProgramFiles", `Pandoc`},
		{"SCOOP", "shims"},
		{"USERPROFILE", `scoop\shims`},
		{"SCOOP_GLOBAL", "shims"},
		{"ProgramData", `scoop\shims`},
		{"ChocolateyInstall", "bin"},
		{"ProgramData", `chocolatey\bin`},
		{"SystemRoot", "System32"},
	} {
		if base := os.Getenv(entry.variable); filepath.IsAbs(base) {
			dirs = append(dirs, filepath.Join(base, entry.subdir))
		}
	}
	return dirs
}

func registryString(hive registry.Key, path, name string) string {
	key, err := registry.OpenKey(hive, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = key.Close() }()
	value, kind, err := key.GetStringValue(name)
	if err == nil && kind == registry.EXPAND_SZ {
		value, err = registry.ExpandString(value)
	}
	if err != nil {
		return ""
	}
	return value
}
