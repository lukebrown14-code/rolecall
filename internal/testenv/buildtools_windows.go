package testenv

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fakeToolsEnv = "ROLECALL_TEST_WINDOWS_TOOL_DIR"

// FakeWindowsBuildTools installs the native equivalents of FakeBuildTools. The
// calling test package must run testenv.Main so a copy of its binary can act as a tool.
func FakeWindowsBuildTools(t testing.TB) *BuildTools {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Tool executables")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b := &BuildTools{t: t, dir: dir}
	for _, tool := range []string{"pandoc", "typst"} {
		b.linkTool(tool)
	}
	t.Setenv("PATH", dir)
	t.Setenv(fakeToolsEnv, dir)
	return b
}

// ToolPath gives a fake tool's executable path for tests that need an absolute command.
func (b *BuildTools) ToolPath(name string) string { return filepath.Join(b.dir, Exe(name)) }

func (b *BuildTools) linkTool(name string) {
	b.t.Helper()
	source, err := os.Executable()
	if err == nil {
		err = os.Link(source, b.ToolPath(name))
	}
	if err != nil {
		b.t.Fatal(err)
	}
}

// fakeWindowsTool runs only in the child launched under a fake tool's name.
func fakeWindowsTool() {
	dir := os.Getenv(fakeToolsEnv)
	if dir == "" {
		return
	}
	path, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Dir(path), dir) {
		return
	}
	args := os.Args[1:]
	name := strings.TrimSuffix(filepath.Base(path), ".exe")
	if err := runWindowsTool(dir, name, args); err != nil {
		fmt.Fprint(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func runWindowsTool(dir, tool string, args []string) error {
	log, err := os.OpenFile(filepath.Join(dir, tool+".args"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, dataMode)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintln(log, strings.Join(args, "\n"))
	if err := log.Close(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	message, err := os.ReadFile(filepath.Join(dir, tool+".fail"))
	if err == nil {
		match, err := os.ReadFile(filepath.Join(dir, tool+".on"))
		if err != nil {
			return err
		}
		if strings.Contains(strings.Join(args, " "), string(match)) {
			return fmt.Errorf("%s", message)
		}
	}

	switch tool {
	case "pandoc":
		_, err := io.Copy(os.Stdout, os.Stdin)
		return err
	case "typst":
		in, err := os.ReadFile(args[len(args)-2])
		if err != nil {
			return err
		}
		return os.WriteFile(args[len(args)-1], append([]byte("%PDF-1.4\n"), in...), dataMode)
	default:
		return fmt.Errorf("unknown fake tool %q", tool)
	}
}
