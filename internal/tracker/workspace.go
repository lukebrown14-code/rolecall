package tracker

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// ErrAlreadyWorkspace reports that the target folder already holds a Workspace.
var ErrAlreadyWorkspace = errors.New("target folder is already a Workspace")

// CreateWorkspaceOptions tunes how CreateWorkspace handles an existing Workspace or config.
type CreateWorkspaceOptions struct {
	// Switch makes target the default Workspace in config.toml even when config.toml
	// already names another existing Workspace, and allows pointing config.toml at a
	// target folder that is already a Workspace without changing its files.
	Switch bool
}

// CreateWorkspaceResult reports what CreateWorkspace did.
type CreateWorkspaceResult struct {
	// Root is the cleaned absolute path of the Workspace folder.
	Root string
	// ConfigPath is the config.toml path resolved under home.
	ConfigPath string
	// Created is true when a new starter Workspace and local git repository were written
	// at Root; false when Root was already a Workspace and Switch was true.
	Created bool
	// WroteConfig is true when config.toml was updated to point to Root; false when
	// config.toml already named another existing Workspace and Switch was false.
	WroteConfig bool
	// Previous is the Workspace path config.toml held before this call, or "" when unset.
	Previous string
	// PreviousExists is true when Previous named another existing Workspace on disk.
	PreviousExists bool
}

// IsWorkspace reports whether root has a SQLite or legacy Workspace marker without opening it.
func IsWorkspace(root string) bool {
	if root == "" {
		return false
	}
	for _, marker := range []string{"rolecall.sqlite", "workspace.json"} {
		if info, err := os.Lstat(filepath.Join(root, marker)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// CreateWorkspace creates a private starter Workspace (folders, starter files and a local
// git repository) at target and records its path in config.toml under home.
//
// It refuses a config.toml that exists and fails to parse (returning *config.FileError and
// changing nothing), refuses a target that exists, is not empty and is not a Workspace
// (changing nothing), and refuses an existing Workspace unless opts.Switch is true.
func CreateWorkspace(home, target string, opts CreateWorkspaceOptions) (CreateWorkspaceResult, error) {
	home = strings.TrimSpace(home)
	if home == "" {
		return CreateWorkspaceResult{}, errors.New("home directory is required")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return CreateWorkspaceResult{}, errors.New("Workspace path is required")
	}
	root, err := filepath.Abs(expandHomeDir(home, target))
	if err != nil {
		return CreateWorkspaceResult{}, err
	}
	cfgPath := config.Path(home)
	res := CreateWorkspaceResult{Root: root, ConfigPath: cfgPath}

	before, loadErr := config.Load(home, "")
	if loadErr != nil && !errors.Is(loadErr, config.ErrNoWorkspace) {
		// Never overwrite a config.toml that fails to parse or cannot be read.
		return res, loadErr
	}

	exists := IsWorkspace(root)
	if exists && !opts.Switch {
		return res, ErrAlreadyWorkspace
	}
	if !exists {
		if err := store.InitializeStarterWorkspace(root); err != nil {
			return res, err
		}
		if err := process.InitGit(root); err != nil {
			return res, err
		}
		res.Created = true
	}

	// config.toml already opens another Workspace that is still there: switching it
	// silently would make the Owner's Applications seem gone, so keep it unless Switch.
	previous := before.Workspace
	previousExists := previous != "" && filepath.Clean(previous) != root && IsWorkspace(previous)
	res.Previous = previous
	res.PreviousExists = previousExists

	keep := !opts.Switch && previousExists
	if !keep {
		// One Settings writer: the same config.Patch the Settings screen uses, so the
		// workspace key lands in the right place and no other setting is disturbed.
		if err := config.Patch(cfgPath, "workspace", root); err != nil {
			return res, err
		}
		res.WroteConfig = true
	}
	return res, nil
}

// expandHomeDir turns a leading ~ or ~/ into home.
func expandHomeDir(home, path string) string {
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return path
}
