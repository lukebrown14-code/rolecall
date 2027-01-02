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
		// The PDF tool installers register PATH entries before a running desktop
		// session sees them. Only check explicitly registered paths for these tools.
		switch strings.ToLower(name) {
		case "pandoc.exe", "typst.exe":
			machinePath := registryString(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, "Path")
			userPath := registryString(registry.CURRENT_USER, "Environment", "Path")
			if path := searchWindowsPath(machinePath+";"+userPath, name); path != "" {
				return path, nil
			}
		}
		// The OS supplies this path. Do not guess installer directories from
		// environment variables or search shared application-data folders.
		if dir, err := windows.GetSystemDirectory(); err == nil {
			if path := filepath.Join(dir, name); executable(path) {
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
	// Resolve the native editor next to its registered command directory.
	if !strings.EqualFold(filepath.Base(dir), "bin") {
		return ""
	}
	dir = filepath.Dir(dir)
	switch strings.ToLower(name) {
	case "codium.exe":
		name = "VSCodium.exe"
	case "cursor.exe":
		resources := filepath.Dir(dir)
		if strings.EqualFold(filepath.Base(dir), "app") && strings.EqualFold(filepath.Base(resources), "resources") {
			dir = filepath.Dir(resources)
		}
	case "code.exe":
	default:
		return ""
	}
	if path := filepath.Join(dir, name); executable(path) {
		return path
	}
	return ""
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

// OpenWindowsTarget opens a file or folder using its Windows shell association.
func OpenWindowsTarget(path string) error {
	target, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("open")
	return UnlessHeld(func() error {
		return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
	})
}
