package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// `rolecall doctor`: checks the Workspace, config.toml, the tools and the Plugin.

func runDoctor(dir string, fix bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// A Workspace problem does not end the diagnosis: the tool, Plugin and Editor
	// checks below still help someone setting up. doctor fails with it at the end.
	var configProblem, workspaceErr error
	c, err := config.Load(home, dir)
	var configErr *config.FileError
	if errors.As(err, &configErr) {
		// A broken config.toml is reported, and the checks go on with the defaults (and
		// --dir, when given) so the rest of the setup is still diagnosed.
		fmt.Printf("PROBLEM: %v\n", brokenConfigError(configErr))
		configProblem = errors.New("config.toml is invalid")
		if c.Workspace != "" {
			err = nil
		}
	}
	printConfigWarnings(config.Path(home), c.Warnings)
	switch {
	case configErr != nil && err != nil:
		c.Workspace = "" // the Workspace path is in the broken file
	case errors.Is(err, config.ErrNoWorkspace):
		workspaceErr = noWorkspaceError(home)
		c.Workspace = ""
	case err != nil:
		return err
	default:
		s, err := store.Open(c.Workspace)
		if err != nil {
			workspaceErr = fmt.Errorf("open Workspace: %w", err)
			c.Workspace = ""
			break
		}
		defer func() { _ = s.Close() }()
		if fix {
			if err := fixWorkspace(s, c.Workspace); err != nil {
				return err
			}
		}
		if err := printPermissions(c.Workspace); err != nil {
			return err
		}
		printLegacyWarnings(s.LegacyFiles(), c.Workspace)
		workspaceErr = errors.Join(checkApplications(s, c.Workspace), checkWorkspaceFile(s))
	}

	report := doctor.CheckSetup(doctor.Setup{Workspace: c.Workspace, Plugin: c.Plugin, Editor: c.Editor, EditorIsFallback: c.EditorSource == config.SourceDefault, ConfigPath: config.Path(home)}, nil)
	report.Checks = append(report.Checks, doctor.CheckMCP(c.Workspace))
	printSetup(report)
	return errors.Join(configProblem, workspaceErr, checkPlugin(c.Plugin, c.Workspace))
}

// fixWorkspace is --fix: the Workspace made private, and its .gitignore brought up to date.
func fixWorkspace(s *store.Store, workspace string) error {
	fixed, err := doctor.Fix(workspace)
	if err != nil {
		return fmt.Errorf("make Workspace private: %w", err)
	}
	if fixed > 0 {
		how := " (chmod go-rwx)"
		if private.Windows != nil {
			how = ""
		}
		fmt.Printf("FIXED: Made %d files and folders private%s.\n", fixed, how)
	}
	added, err := s.IgnoreLockAndKept()
	if err != nil {
		return fmt.Errorf("update the Workspace .gitignore: %w", err)
	}
	if len(added) > 0 {
		fmt.Printf("FIXED: Added %s to the Workspace .gitignore.\n", strings.Join(added, " and "))
	}
	return nil
}

// printPermissions says whether anyone but the Owner can read the Workspace.
func printPermissions(workspace string) error {
	warnings, err := doctor.Check(workspace, doctor.GitHubVisibilityLookup)
	if err != nil {
		return fmt.Errorf("check Workspace permissions: %w", err)
	}
	fmt.Printf("OK: Workspace found (%s)\n", workspace)
	if len(warnings) == 0 {
		fmt.Println("Workspace permissions are private.")
	}
	for _, warning := range doctor.CollapsePermissions(warnings, workspace) {
		fmt.Printf("WARNING: %s\n", warning)
	}
	return nil
}

// checkApplications reports Applications that cannot be read, and repeats in their history.
func checkApplications(s *store.Store, workspace string) error {
	apps, err := s.Scan()
	if err != nil {
		// The store's reason can quote record contents (ADR-0005); name the failure only.
		fmt.Println("PROBLEM: Rolecall could not read the Applications in this Workspace. Restore a complete backup if it persists.")
		return errors.New("cannot read Applications")
	}
	for _, warning := range repeatedStatusWarnings(apps, workspace, s.Imported()) {
		fmt.Println(warning)
	}
	return nil
}

// printSetup prints each check of the tools, Plugin and Editor, and the Template in use.
func printSetup(report doctor.SetupReport) {
	for _, check := range report.Checks {
		if check.Found && check.Note != "" {
			fmt.Printf("WARNING: %s (%s); %s\n", check.Name, check.Detail, check.Note)
			continue
		}
		if check.Found {
			fmt.Printf("OK: %s found (%s)\n", check.Name, check.Detail)
			continue
		}
		message := check.Name + " missing"
		if check.Detail != "" {
			message += " (" + check.Detail + ")"
		}
		fmt.Printf("WARNING: %s; %s\n", message, check.Hint)
	}
	for _, ignored := range report.Ignored {
		fmt.Printf("WARNING: %s\n", ignored)
	}
	fmt.Printf("Template in use: %s. See %s\n", report.Template, doctor.TemplateDocsURL)
	if strings.HasPrefix(report.Template, "Workspace override") {
		fmt.Println("  Plugin updates to an overridden file do not reach your copy; compare it with the Plugin's after updating.")
	}
}

// checkPlugin reports whether the Sweep can use this Workspace's settings.
func checkPlugin(plugin, workspace string) error {
	scripts := doctor.CheckPlugin(plugin, workspace)
	for _, problem := range scripts.Problems {
		fmt.Printf("PROBLEM: %s\n", problem)
	}
	for _, warning := range scripts.Warnings {
		fmt.Printf("WARNING: %s\n", warning)
	}
	if len(scripts.Problems) > 0 {
		return errors.New("the Plugin cannot use workspace.json")
	}
	return nil
}

// checkWorkspaceFile reports a workspace.json the app cannot use. The app still opens
// with it, but every Workspace setting is ignored until it is fixed, so doctor fails.
func checkWorkspaceFile(s *store.Store) error {
	ws, err := s.Settings()
	if err != nil {
		return fmt.Errorf("read %s: %w", ws.Path, err)
	}
	if ws.Err == nil {
		// The app also refuses a tracks list that breaks the Track name rules (one listed
		// twice, or blank), so doctor applies the same check.
		var tle *store.TrackListError
		if _, err := s.Tracks(); errors.As(err, &tle) {
			ws.Err = fmt.Errorf("tracks: %w", tle.Err)
		}
	}
	if ws.Err == nil {
		return nil
	}
	fmt.Printf("PROBLEM: %s cannot be used: %v\n", ws.Path, ws.Err)
	fmt.Println("  Fix it in your editor. Until then no Workspace settings apply.")
	return errors.New("workspace.json is invalid")
}

// convertedBy is the last release whose Plugin holds the dashboard-era converter.
const convertedBy = "v0.9.0"

// printLegacyWarnings names each dashboard-era file in the Workspace. Nothing reads them:
// roles written there never become Leads. The fix is the one-time migration, which
// convertedBy was the last release to include, then the current Plugin.
func printLegacyWarnings(files []string, workspace string) {
	if len(files) == 0 {
		return
	}
	for _, f := range files {
		fmt.Printf("WARNING: %s is from an older rolecall and is not read; its roles are not Leads\n", filepath.ToSlash(f))
	}
	fmt.Printf("  %s was the last release that can convert them. Download it, close rolecall, then run this from its folder\n", convertedBy)
	fmt.Println("  to turn them into Lead folders (--dry-run writes nothing):")
	fmt.Printf("    python3 plugin/scripts/migrate.py --data %s --dry-run\n", process.QuoteShellArgument(workspace))
	fmt.Println("  Then update your Harness to the current Plugin, which saves each Lead as a folder.")
}

// repeatedStatusWarnings names each Application whose status_log holds the same entry
// (Status and time) more than once. The app reads the last one; the repeat is noise
// from a hand edit or an older migration. Before import it is safe to delete from
// meta.yml; in a SQLite Workspace (sqlite) the history cannot be edited, so it is named
// by folder only.
func repeatedStatusWarnings(apps []store.Application, workspace string, sqlite bool) []string {
	var warnings []string
	for _, a := range apps {
		for _, e := range a.RepeatedStatusEntries() {
			path := a.Folder
			if !sqlite {
				path = filepath.Join(a.Folder, "meta.yml")
			}
			if rel, err := filepath.Rel(workspace, path); err == nil {
				path = rel
			}
			if sqlite {
				warnings = append(warnings, fmt.Sprintf("WARNING: %s lists {status: %s, at: %s} more than once in its Status history (the app reads the last)", filepath.ToSlash(path), e.Status, e.At))
				continue
			}
			warnings = append(warnings, fmt.Sprintf("WARNING: %s lists {status: %s, at: %s} more than once; delete the earlier copy (the app reads the last)", filepath.ToSlash(path), e.Status, e.At))
		}
	}
	return warnings
}
