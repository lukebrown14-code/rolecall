package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// moveArgs is the folder and the Status move takes.
const moveArgs = 2

// moveCommand is `rolecall move [--dir PATH] [--force] <folder> <status>`: the TUI's move
// without the TUI, so an agent or script can mark an Application Applied (or any other
// Status) and get the same sent/ copy. Where the TUI asks before a not-Ready Application
// goes to Applied (ADR-0004), this refuses unless --force says yes. It prints one line
// saying what moved.
func moveCommand(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("move", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "", "Workspace path (default: workspace in config.toml)")
	force := flags.Bool("force", false, "move to Applied even when the documents are not Ready (PDFs not built or out of date)")
	applicationID := flags.String("application-id", "", "the employer's reference for this application, recorded in sent/manifest.yml (Applied only)")
	flags.Usage = func() {
		_, _ = fmt.Fprintln(flags.Output(), "usage: rolecall move [--dir PATH] [--force] [--application-id ID] <folder> <status>\n\nMoves an Application to a Status as the app does; moving to Applied also saves sent/,\nand is refused while its PDFs are not built or are older than its documents unless --force is given.\nfolder is an absolute path or relative to the Workspace; status is one of: "+strings.Join(store.Statuses, ", ")+".")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != moveArgs {
		flags.Usage()
		return errors.New("move wants a folder and a Status")
	}
	status, ok := canonicalStatus(flags.Arg(1))
	if !ok {
		return fmt.Errorf("unknown Status %q; use one of: %s", flags.Arg(1), strings.Join(store.Statuses, ", "))
	}
	id := strings.TrimSpace(*applicationID)
	if id != "" && status != store.StatusApplied {
		return errors.New("--application-id is recorded only on a move to Applied")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	s, _, err := openWorkspaceConfig(home, *dir)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	folder, err := resolveFolder(s.Root(), flags.Arg(0))
	if err != nil {
		return err
	}
	return moveApplication(s, folder, status, time.Now(), *force, id, stdout)
}

// canonicalStatus maps a Status typed in any case to the name the file stores.
func canonicalStatus(name string) (string, bool) {
	i := slices.IndexFunc(store.Statuses, func(s string) bool { return strings.EqualFold(s, name) })
	if i < 0 {
		return "", false
	}
	return store.Statuses[i], true
}

// openWorkspaceConfig is shared by Desktop, MCP and move. Read-only
// commands use store.Open to avoid migrating a legacy Workspace on inspection.
func openWorkspaceConfig(home, dir string) (*store.Store, config.Config, error) {
	return loadWorkspace(home, dir, store.OpenWorkspace)
}

func loadWorkspace(home, dir string, open func(string) (*store.Store, error)) (*store.Store, config.Config, error) {
	c, err := config.Load(home, dir)
	var configErr *config.FileError
	switch {
	case errors.As(err, &configErr) && c.Workspace == "":
		return nil, c, brokenConfigError(configErr)
	case errors.As(err, &configErr):
		// --dir names the Workspace, so a broken config.toml does not stop a move.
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
		return nil, c, fmt.Errorf("Workspace %s does not exist; check %s, or run `rolecall init` to create one", c.Workspace, source)
	}
	return s, c, err
}

// resolveFolder follows meta.py's resolve_folder: an absolute path as given; a relative one
// against the Workspace, then jobs/; a bare name also against each track under jobs/. An
// ambiguous name is refused rather than guessed.
func resolveFolder(workspace, value string) (string, error) {
	if filepath.IsAbs(value) {
		return filepath.Clean(value), nil
	}
	isDir := func(p string) bool { i, err := os.Stat(p); return err == nil && i.IsDir() }
	jobs := filepath.Join(workspace, "jobs")
	var found []string
	add := func(p string) {
		if isDir(p) && !slices.Contains(found, p) {
			found = append(found, p)
		}
	}
	add(filepath.Join(workspace, value))
	add(filepath.Join(jobs, value))
	if filepath.Base(value) == value {
		tracks, _ := os.ReadDir(jobs)
		for _, t := range tracks {
			if t.IsDir() {
				add(filepath.Join(jobs, t.Name(), value))
			}
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no Application folder %q under %s", value, jobs)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%q matches more than one folder (%s); give a path", value, strings.Join(found, ", "))
}

// moveApplication is the TUI's move, through app.Session: append the Status, and on Applied
// freeze sent/. A not-Ready Application is refused Applied unless force, as the TUI asks.
func moveApplication(s *store.Store, folder, status string, at time.Time, force bool, applicationID string, out io.Writer) error {
	a, err := s.Rescan(folder)
	if err != nil {
		return err
	}
	if a == nil {
		return fmt.Errorf("%s is not an Application folder (no meta.yml)", folder)
	}
	if a.Malformed != nil {
		return fmt.Errorf("%s: %w", folder, a.Malformed)
	}
	name := folder
	if rel, err := filepath.Rel(s.Root(), folder); err == nil && !strings.HasPrefix(rel, "..") {
		name = filepath.ToSlash(rel)
	}
	session := app.NewSession(s, func() time.Time { return at })
	r, err := session.Move(*a, status, app.MoveOptions{Force: force, ApplicationID: applicationID})
	var notReady *app.NotReadyError
	if errors.As(err, &notReady) {
		return fmt.Errorf("%s is not Ready (%s); build its PDFs first, or pass --force to mark it Applied anyway", name, notReady.Missing)
	}
	if err != nil {
		// store.Move undoes its own half: nothing was appended, no sent/ was left.
		return fmt.Errorf("%s not moved: %w", name, err)
	}
	line := status + ": " + name
	if !r.Wrote {
		line = "Already " + line
	}
	if r.MadeSent {
		line += " (sent/ saved)"
	}
	if r.KeptSent {
		line += " (warning: sent/ was already there and is unchanged, so it may not match what you sent now)"
	}
	_, err = fmt.Fprintln(out, line)
	return err
}
