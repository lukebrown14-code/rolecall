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
		case "approve-editor":
			exitOn(approveEditorCommand(os.Args[2:]))
			return
		case "restore":
			exitOn(restoreCommand(os.Args[2:]))
			return
		case "export":
			exitOn(exportCommand(os.Args[2:], os.Stdout, os.Stderr, time.Now))
			return
		case "mcp":
			exitOn(mcpCommand(os.Args[2:], os.Stderr))
			return
		case "desktop-pipe":
			exitOn(desktopPipeCommand(os.Args[2:], os.Stdin, os.Stdout))
			return
		case "doctor":
			exitOn(doctorCommand(os.Args[2:]))
			return
		case "old-install":
			os.Exit(oldInstallCommand(os.Args[2:]))
		}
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

// doctorCommand is `rolecall doctor`. A bad flag exits 2; --help and a clean check return nil.
func doctorCommand(args []string) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	dir := flags.String("dir", "", "Workspace path (default: workspace in config.toml)")
	fix := flags.Bool("fix", false, "Make every Workspace file and folder private before checking")
	flags.Usage = func() {
		_, _ = fmt.Fprintln(flags.Output(), "usage: rolecall doctor [--fix] [--dir PATH]\n\nChecks the Workspace, its privacy, and the tools rolecall uses.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		os.Exit(usageErrorExitCode)
	}
	if flags.NArg() > 0 {
		flags.Usage()
		fmt.Fprintln(os.Stderr, "doctor takes no arguments; name a Workspace with --dir PATH")
		os.Exit(usageErrorExitCode)
	}
	return runDoctor(*dir, *fix)
}

// removedCommandError explains what replaced a removed CLI subcommand.
func removedCommandError(name string) (error, bool) {
	switch name {
	case "serve":
		return errors.New("`rolecall serve` was removed. Run `rolecall` for the Desktop app, or `rolecall --browser` for browser mode."), true
	case "init":
		return errors.New("`rolecall init` was removed. Launch `rolecall` to create ~/.rolecall/workspace automatically on first run, or use Settings › Folders and editor › Switch Workspace…"), true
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

// usage is `rolecall --help`: the public subcommands and flags only. The hidden
// fallback flags (--browser, --no-open) and desktop-pipe and old-install, which only another
// program runs, are intentionally omitted.
func usage() {
	out := flag.CommandLine.Output()
	_, _ = fmt.Fprint(out, `usage: rolecall [--dir PATH]    open the Workspace in the Desktop app
       rolecall mcp [--dir PATH]
                                 run the MCP server over stdio for an AI client
       rolecall approve-editor   review and approve the current Editor command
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
	s, cfg, err := loadWorkspace(home, dir, openWorkspaceReporting(os.Stderr))
	if err != nil {
		return s, cfg, err
	}
	keepSettingsPrivate(home, s)
	return s, cfg, nil
}

// keepSettingsPrivate makes the settings folder private on Windows. What it could not do it notes
// with s, which shows it to the Owner.
func keepSettingsPrivate(home string, s *store.Store) {
	s.NoteSettingsPrivacy(config.KeepPrivate(config.Path(home)))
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
	report, err := store.RestoreBackupReport(source, dest)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(os.Stdout, "Restored Workspace to %s. Open it with rolecall --dir %q.\n", dest, dest)
	if note := strings.TrimSpace(report.Note()); note != "" {
		_, _ = fmt.Fprintln(os.Stdout, note)
	}
	return nil
}
