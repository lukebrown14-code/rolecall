package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const usageErrorExitCode = 2

// version is the build version, overridden at release time with
// -ldflags "-X main.version=...". Development builds report the placeholder.
var version = "dev"

func main() {
	restrictUmask()
	if len(os.Args) > 1 {
		if err, removed := removedCommandError(os.Args[1]); removed {
			exitOn(err)
			return
		}
		switch os.Args[1] {
		case "restore":
			exitOn(restoreCommand(os.Args[2:]))
			return
		case "export":
			exitOn(exportCommand(os.Args[2:], os.Stdout, os.Stderr, time.Now))
			return
		case "mcp":
			exitOn(mcpCommand(os.Args[2:], os.Stderr))
			return
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
		dir := flags.String("dir", "", "Workspace path (default: workspace in config.toml)")
		fix := flags.Bool("fix", false, "Make every Workspace file and folder private (chmod go-rwx) before checking")
		flags.Usage = func() {
			_, _ = fmt.Fprintln(flags.Output(), "usage: rolecall doctor [--fix] [--dir PATH]\n\nChecks the Workspace, its privacy, and the tools rolecall uses.")
			flags.PrintDefaults()
		}
		if err := flags.Parse(os.Args[2:]); errors.Is(err, flag.ErrHelp) {
			return
		} else if err != nil {
			os.Exit(usageErrorExitCode)
		}
		if err := runDoctor(*dir, *fix); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	flag.Usage = usage
	showVersion := flag.Bool("version", false, "Print the version and exit")
	dir := flag.String("dir", "", "Workspace path (default: workspace in config.toml)")
	browser := flag.Bool("browser", false, "")
	noOpen := flag.Bool("no-open", false, "")
	flag.Parse()
	if *showVersion {
		fmt.Printf("rolecall %s\n", version)
		return
	}
	if flag.NArg() != 0 {
		usage()
		os.Exit(usageErrorExitCode)
	}
	if *browser {
		exitOn(browserCommand(*dir, *noOpen, os.Stdin, os.Stdout, os.Stderr))
		return
	}
	if *noOpen {
		_, _ = fmt.Fprintln(os.Stderr, "--no-open is only used with --browser")
		os.Exit(usageErrorExitCode)
	}
	exitOn(desktopCommand(*dir))
}

// removedCommandError explains what replaced a removed CLI subcommand.
func removedCommandError(name string) (error, bool) {
	switch name {
	case "serve":
		return errors.New("`rolecall serve` was removed. Run `rolecall` for the Desktop app, or `rolecall --browser` for browser mode."), true
	case "init":
		return errors.New("`rolecall init` was removed. Launch `rolecall` to create ~/rolecall automatically on first run, or use Settings › Switch Workspace…"), true
	case "move":
		return errors.New("`rolecall move` was removed. Move Applications in the Desktop app, or via `rolecall mcp`."), true
	case "now":
		return errors.New("`rolecall now` was removed. Use the Today screen in the Desktop app."), true
	}
	return nil, false
}

// exitOn ends a subcommand: quietly for --help, with the message and status 1 for an error.
func exitOn(err error) {
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// usage is `rolecall --help`: the public subcommands and flags only. Hidden fallback
// flags (--browser, --no-open) are intentionally omitted.
func usage() {
	out := flag.CommandLine.Output()
	_, _ = fmt.Fprint(out, `usage: rolecall [--dir PATH]    open the Workspace in the Desktop app
       rolecall mcp [--dir PATH]
                                 run the MCP server over stdio for an AI client
       rolecall restore BACKUP NEW-DIR
                                 restore a full backup without switching Workspaces
       rolecall export [--dir PATH] [--format csv|json | --ics] [--out FILE]
                                 every Application as CSV or JSON, or next steps and
                                 close dates as an .ics; stdout unless --out names a file
       rolecall doctor [--fix] [--dir PATH]
                                 check the Workspace and the tools rolecall uses

Flags:
  --dir PATH
        Workspace path (default: workspace in config.toml)
  --version
        Print the version and exit
`)
}

// Desktop and MCP migrate legacy Workspaces before writing, reporting the one-time import
// on stderr. Export only inspects them.
func openWorkspaceConfig(home, dir string) (*store.Store, config.Config, error) {
	return loadWorkspace(home, dir, openWorkspaceReporting(os.Stderr))
}

func loadWorkspace(home, dir string, open func(string) (*store.Store, error)) (*store.Store, config.Config, error) {
	c, err := config.Load(home, dir)
	var configErr *config.FileError
	switch {
	case errors.As(err, &configErr) && c.Workspace == "":
		return nil, c, brokenConfigError(configErr)
	case errors.As(err, &configErr):
		// --dir names the Workspace, so a broken config.toml does not stop the command.
	case errors.Is(err, config.ErrNoWorkspace):
		return nil, c, noWorkspaceError(home)
	case err != nil:
		return nil, c, err
	}
	s, err := open(c.Workspace)
	var path *os.PathError
	if errors.As(err, &path) && path.Path == filepath.Clean(c.Workspace) && errors.Is(err, os.ErrNotExist) {
		source := "workspace in " + config.Path(home)
		if dir != "" {
			source = "--dir PATH"
		}
		return nil, c, fmt.Errorf("Workspace %s does not exist; check %s, or launch `rolecall` to create one", c.Workspace, source)
	}
	return s, c, err
}

// noWorkspaceError tells someone who has not opened the Desktop app yet what to do next,
// instead of only naming the empty config file.
func noWorkspaceError(home string) error {
	return fmt.Errorf("No Workspace yet. Launch `rolecall` to create one, or set workspace in %s", config.Path(home))
}

// brokenConfigError is a config.toml that does not parse, as `rolecall` and `rolecall
// doctor` report it: the file, where, why, and what to do.
func brokenConfigError(e *config.FileError) error {
	where := ""
	if w := e.Where(); w != "" {
		where = " (" + w + ")"
	}
	return fmt.Errorf("%s has an error%s: %s\n"+
		"  Fix that line in your editor, then run `rolecall doctor` to check it.\n"+
		"  To open a Workspace meanwhile: rolecall --dir PATH", e.Path, where, e.Reason)
}

// printConfigWarnings names each config.toml value Load could not use as written.
func printConfigWarnings(path string, warnings []config.Warning) {
	for _, w := range warnings {
		fmt.Printf("WARNING: %s: %s\n", path, w.Text)
	}
}

func runDoctor(dir string, fix bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// A Workspace problem does not end the diagnosis: the tool, Plugin and Editor
	// checks below still help someone setting up. doctor fails with it at the end.
	var workspaceErr, configProblem error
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
	if configErr != nil && err != nil {
		c.Workspace = "" // the Workspace path is in the broken file
	} else if errors.Is(err, config.ErrNoWorkspace) {
		workspaceErr = noWorkspaceError(home)
		c.Workspace = ""
	} else if err != nil {
		return err
	} else if s, err := store.Open(c.Workspace); err != nil {
		workspaceErr = fmt.Errorf("open Workspace: %w", err)
		c.Workspace = ""
	} else {
		defer func() { _ = s.Close() }()
		if fix {
			fixed, err := doctor.Fix(c.Workspace)
			if err != nil {
				return fmt.Errorf("make Workspace private: %w", err)
			}
			if fixed > 0 {
				fmt.Printf("FIXED: Made %d files and folders private (chmod go-rwx).\n", fixed)
			}
			added, err := s.IgnoreLockAndKept()
			if err != nil {
				return fmt.Errorf("update the Workspace .gitignore: %w", err)
			}
			if len(added) > 0 {
				fmt.Printf("FIXED: Added %s to the Workspace .gitignore.\n", strings.Join(added, " and "))
			}
		}
		warnings, err := doctor.Check(c.Workspace, doctor.GitHubVisibilityLookup)
		if err != nil {
			return fmt.Errorf("check Workspace permissions: %w", err)
		}
		fmt.Printf("OK: Workspace found (%s)\n", c.Workspace)
		if len(warnings) == 0 {
			fmt.Println("Workspace permissions are private.")
		} else {
			for _, warning := range doctor.CollapsePermissions(warnings, c.Workspace) {
				fmt.Printf("WARNING: %s\n", warning)
			}
		}
		printLegacyWarnings(s.LegacyFiles(), c.Workspace, c.Plugin)
		var scanErr error
		if apps, err := s.Scan(); err != nil {
			// The store's reason can quote record contents (ADR-0005); name the failure only.
			fmt.Println("PROBLEM: Rolecall could not read the Applications in this Workspace. Restore a complete backup if it persists.")
			scanErr = errors.New("cannot read Applications")
		} else {
			for _, warning := range repeatedStatusWarnings(apps, c.Workspace, s.HasDocumentHistory()) {
				fmt.Println(warning)
			}
		}
		workspaceErr = errors.Join(scanErr, checkWorkspaceFile(s))
	}

	report := doctor.CheckSetup(doctor.Setup{Workspace: c.Workspace, Plugin: c.Plugin, Editor: c.Editor, EditorIsFallback: c.EditorSource == config.SourceDefault, ConfigPath: config.Path(home)}, nil)
	report.Checks = append(report.Checks, doctor.CheckMCP(c.Workspace))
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
	scripts := doctor.CheckPlugin(c.Plugin, c.Workspace)
	for _, problem := range scripts.Problems {
		fmt.Printf("PROBLEM: %s\n", problem)
	}
	for _, warning := range scripts.Warnings {
		fmt.Printf("WARNING: %s\n", warning)
	}
	var scriptsErr error
	if len(scripts.Problems) > 0 {
		scriptsErr = errors.New("the Plugin cannot use workspace.json")
	}
	return errors.Join(configProblem, workspaceErr, scriptsErr)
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

// printLegacyWarnings names each dashboard-era file in the Workspace. Nothing reads them:
// roles written there never become Leads. The fix is the one-time migration, then
// pointing the Harness at the current Plugin.
func printLegacyWarnings(files []string, workspace, plugin string) {
	if len(files) == 0 {
		return
	}
	for _, f := range files {
		fmt.Printf("WARNING: %s is from an older rolecall and is not read; its roles are not Leads\n", filepath.ToSlash(f))
	}
	script := "<plugin>/scripts/migrate.py"
	if plugin != "" {
		script = process.QuoteShellArgument(filepath.Join(plugin, "scripts", "migrate.py"))
	}
	fmt.Printf("  Convert them to Lead folders (close rolecall first; --dry-run writes nothing):\n")
	fmt.Printf("    python3 %s --data %s --dry-run\n", script, process.QuoteShellArgument(workspace))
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

// Restore works even when the configured Workspace cannot be opened.
func restoreCommand(args []string) error {
	const requiredArgs = 2
	if len(args) != requiredArgs {
		return errors.New("usage: rolecall restore BACKUP NEW-DIR")
	}
	source, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	dest, err := filepath.Abs(args[1])
	if err != nil {
		return err
	}
	if err = store.RestoreBackup(source, dest); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(os.Stdout, "Restored Workspace to %s. Open it with rolecall --dir %q.\n", dest, dest)
	return nil
}
