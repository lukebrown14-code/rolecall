package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/process"
)

// initCommand is `rolecall init [DIR]`: it creates a Workspace and records it in
// config.toml, asking nothing. The questions (Contact first) are asked by the app
// itself the first time it opens, so there is one place to answer them.
func initCommand(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(errOut, "usage: rolecall init [--switch] [DIR]   (default: ./rolecall)\n\nCreates a private Workspace with its own local git repository and remembers it in\n"+
			config.Path("~")+". It asks nothing; rolecall asks for your Contact the first time it opens.\n\n"+
			"When config.toml already opens another Workspace, init leaves it as the default and\n"+
			"says how to open the new one. --switch makes DIR the default instead (DIR may be\n"+
			"an existing Workspace).")
	}
	// --switch may come after DIR too, as people type it; the flag package stops at DIR.
	switchDefault := false
	rest := args[:0:0]
	for _, a := range args {
		if a == "--switch" || a == "-switch" {
			switchDefault = true
			continue
		}
		rest = append(rest, a)
	}
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("usage: rolecall init [--switch] [DIR]")
	}
	path := defaultWorkspacePath()
	if fs.NArg() == 1 {
		path = strings.TrimSpace(fs.Arg(0))
	}
	if path == "" {
		return errors.New("Workspace path is required")
	}
	root, err := filepath.Abs(expandHome(path))
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	res, err := app.CreateWorkspace(home, root, app.CreateWorkspaceOptions{Switch: switchDefault})
	if err != nil {
		var broken *config.FileError
		if errors.As(err, &broken) {
			// Patching a file that does not parse could make it worse; say so instead.
			return fmt.Errorf("%v\n  init created nothing", brokenConfigError(broken))
		}
		if errors.Is(err, app.ErrAlreadyWorkspace) {
			return fmt.Errorf("%s is already a Workspace; open it with: rolecall --dir %s\n  To open it by default: rolecall init --switch %s",
				res.Root, process.QuoteShellArgument(res.Root), process.QuoteShellArgument(res.Root))
		}
		return err
	}
	if !res.Created {
		_, _ = fmt.Fprintf(out, "rolecall now opens %s by default.\n", res.Root)
	} else {
		dir := ""
		if !res.WroteConfig {
			dir = " --dir " + process.QuoteShellArgument(res.Root)
		}
		writeInitDone(out, res.Root, dir)
	}
	switch {
	case !res.WroteConfig:
		_, _ = fmt.Fprintf(out, "\n%s still opens your existing Workspace, %s.\n  Open the new one with: rolecall --dir %s\n  Make it the default:   rolecall init --switch %s\n",
			res.ConfigPath, res.Previous, process.QuoteShellArgument(res.Root), process.QuoteShellArgument(res.Root))
	case res.PreviousExists:
		_, _ = fmt.Fprintf(out, "Your previous Workspace is still at %s (rolecall --dir %s).\n", res.Previous, process.QuoteShellArgument(res.Previous))
	}
	return nil
}

// writeInitDone is what init prints once the Workspace exists: the next steps first, as
// a short list, then the privacy note. dir is " --dir PATH" when the new Workspace is not the default, and ""
// when it is, so the commands below open the right one.
func writeInitDone(out io.Writer, root, dir string) {
	lines := []string{
		"Created your Workspace at " + root,
		"",
		"Next:",
		"  1. Run `rolecall serve" + dir + "` to open the desktop app in your browser and add your Contact.",
		"  2. Connect your AI client to the MCP server, e.g. `claude mcp add rolecall -- rolecall mcp" + dir + "`: see " + doctor.MCPDocsURL + ".",
		"  3. In your AI client, run the create-profile skill to build your Profile.",
		"  No AI client? Fill in profile/master-profile.md by hand: " + doctor.WithoutHarnessURL,
		"",
		"Keep this Workspace private: it holds your personal data.",
	}
	for _, l := range lines {
		_, _ = fmt.Fprintln(out, l)
	}
}

// defaultWorkspacePath is a rolecall folder in the directory init runs from.
func defaultWorkspacePath() string {
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return filepath.Join(cwd, "rolecall")
}

// expandHome turns a leading ~ into the home directory, as a shell would; a quoted
// "~/rolecall" would otherwise create a folder named "~".
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}
