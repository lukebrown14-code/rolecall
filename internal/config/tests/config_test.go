package config_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestLoader(t *testing.T) {
	home := t.TempDir()
	c, err := config.Load(home, "")
	if !errors.Is(err, config.ErrNoWorkspace) || err.Error() != "no Workspace configured in "+filepath.Join(home, ".config/rolecall/config.toml") {
		t.Fatalf("missing: %v", err)
	}
	p := filepath.Join(home, ".config/rolecall")
	os.MkdirAll(p, 0755)
	os.WriteFile(filepath.Join(p, "config.toml"), []byte("workspace = \"~/work\"\neditor = \"vim\"\ndownloads = \"~/Downloads\"\n"), 0644)
	c, err = config.Load(home, "")
	if err != nil || c.Workspace != filepath.Join(home, "work") || c.Downloads != filepath.Join(home, "Downloads") || c.Editor != "vim" || c.FollowUpDays != 14 {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = config.Load(home, "~/other")
	if err != nil || c.Workspace != filepath.Join(home, "other") {
		t.Fatalf("%+v %v", c, err)
	}
	os.WriteFile(filepath.Join(p, "config.toml"), []byte("follow_up_days = 21\n"), 0644)
	c, err = config.Load(home, "/override")
	if err != nil || c.FollowUpDays != 21 || c.Workspace != "/override" || c.Downloads != filepath.Join(home, "Downloads") {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestMalformedConfigErrorDoesNotQuoteValues(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config/rolecall/config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("workspace = \"private-sentinel\"\neditor = [\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := config.Load(home, "")
	var fe *config.FileError
	if !errors.As(err, &fe) || fe.Path != path || fe.Line != 2 || fe.Column != 11 || fe.Reason != "array is incomplete" || strings.Contains(err.Error(), "private-sentinel") {
		t.Fatalf("want path, position and safe parse reason without config values, got %v", err)
	}
}

// A broken config.toml still returns every setting at its default, with --dir, so the app
// can open on them and show the error; a wrong-typed key says what it should hold.
func TestBrokenConfigReturnsDefaultsAndNamesTheKey(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(config.Path(home)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.Path(home), []byte("editor = \"nvim\"\nfollow_up_days = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(home, "/ws")
	var fe *config.FileError
	if !errors.As(err, &fe) || fe.Line != 2 || fe.Reason != "follow_up_days must be a whole number of days, like 14" {
		t.Fatalf("err = %v", err)
	}
	if c.Workspace != "/ws" || c.Editor != "" || c.FollowUpDays != 14 || c.Downloads != filepath.Join(home, "Downloads") {
		t.Fatalf("want defaults with --dir, got %+v", c)
	}
}

func TestPlugin(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".config/rolecall")
	os.MkdirAll(p, 0700)
	write := func(body string) {
		if err := os.WriteFile(filepath.Join(p, "config.toml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Configured, with ~ expansion.
	write("workspace = \"~/work\"\nplugin = \"~/rolecall/plugin\"\n")
	t.Setenv("ROLECALL_PLUGIN", "/env/plugin")
	c, err := config.Load(home, "")
	if err != nil || c.Plugin != filepath.Join(home, "rolecall/plugin") {
		t.Fatalf("configured: %+v %v", c, err)
	}
	// Unset falls back to $ROLECALL_PLUGIN.
	write("workspace = \"~/work\"\n")
	c, err = config.Load(home, "")
	if err != nil || c.Plugin != "/env/plugin" {
		t.Fatalf("env fallback: %+v %v", c, err)
	}
	// Neither set: empty, and nothing is auto-detected.
	t.Setenv("ROLECALL_PLUGIN", "")
	c, err = config.Load(home, "")
	if err != nil || c.Plugin != "" {
		t.Fatalf("unset: %+v %v", c, err)
	}
}

func TestInstalledPluginPath(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(root, "libexec", "plugin")
	if err := os.MkdirAll(plugin, 0700); err != nil {
		t.Fatal(err)
	}
	got := config.InstalledPluginPath(filepath.Join(bin, "rolecall"))
	if got != plugin {
		t.Fatalf("installed plugin path = %q, want %q", got, plugin)
	}
	if err := os.RemoveAll(plugin); err != nil {
		t.Fatal(err)
	}
	plugin = filepath.Join(bin, "plugin")
	if err := os.MkdirAll(plugin, 0700); err != nil {
		t.Fatal(err)
	}
	if got := config.InstalledPluginPath(filepath.Join(bin, "rolecall")); got != plugin {
		t.Fatalf("archive plugin path = %q, want %q", got, plugin)
	}
}

func TestInstalledPluginPathFindsMacAppBundle(t *testing.T) {
	root := t.TempDir()
	macos := filepath.Join(root, "Rolecall.app", "Contents", "MacOS")
	plugin := filepath.Join(root, "Rolecall.app", "Contents", "Resources", "plugin")
	for _, d := range []string{macos, plugin} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(macos, "rolecall")
	if got := config.InstalledPluginPath(exe); got != plugin {
		t.Fatalf("bundle plugin path = %q, want %q", got, plugin)
	}
	// A PATH symlink to the bundled executable resolves back into the bundle.
	if err := os.WriteFile(exe, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "bin", "rolecall")
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(plugin)
	if err != nil {
		t.Fatal(err)
	}
	got, err := filepath.EvalSymlinks(config.InstalledPluginPath(link))
	if err != nil || got != want {
		t.Fatalf("symlinked bundle plugin path = %q (%v), want %q", got, err, want)
	}
}

func TestLoadFindsInstalledPluginWhenUnset(t *testing.T) {
	if os.Getenv("ROLECALL_PLUGIN_TEST_HELPER") == "1" {
		c, err := config.Load(os.Getenv("HOME"), "")
		if err != nil {
			t.Fatal(err)
		}
		// Delimited so the parent can pick the value out of the test binary's other
		// output (coverage and PASS lines under -cover).
		fmt.Println("PLUGIN=" + c.Plugin)
		return
	}

	// The Plugin sits in libexec for a Linux or macOS install, and beside rolecall in the archive
	// a Windows install uses. The program is named as the installer names it, so on Windows
	// it ends in .exe.
	layouts := []struct{ name, plugin string }{
		{"libexec", filepath.Join("libexec", "plugin")},
		{"beside rolecall", filepath.Join("bin", "plugin")},
	}
	for _, layout := range layouts {
		t.Run(layout.name, func(t *testing.T) {
			root := t.TempDir()
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			installedExecutable := filepath.Join(root, "bin", testenv.Exe("rolecall"))
			if err := os.MkdirAll(filepath.Dir(installedExecutable), 0700); err != nil {
				t.Fatal(err)
			}
			binary, err := os.ReadFile(executable)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(installedExecutable, binary, 0700); err != nil {
				t.Fatal(err)
			}
			plugin := filepath.Join(root, layout.plugin)
			if err := os.MkdirAll(plugin, 0700); err != nil {
				t.Fatal(err)
			}
			resolvedPlugin, err := filepath.EvalSymlinks(plugin)
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			configDir := filepath.Join(home, ".config", "rolecall")
			if err := os.MkdirAll(configDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte("workspace = \"~/work\"\n"), 0600); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command(installedExecutable, "-test.run=^TestLoadFindsInstalledPluginWhenUnset$")
			cmd.Env = withoutEnvironment(os.Environ(), "ROLECALL_PLUGIN", "ROLECALL_PLUGIN_TEST_HELPER", "HOME")
			cmd.Env = append(cmd.Env, "HOME="+home, "USERPROFILE="+home, "ROLECALL_PLUGIN_TEST_HELPER=1")
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("installed config loader failed: %s (%v)", output, err)
			}
			got := ""
			for _, line := range strings.Split(string(output), "\n") {
				if value, ok := strings.CutPrefix(line, "PLUGIN="); ok {
					got = value
				}
			}
			if got != resolvedPlugin {
				t.Fatalf("installed plugin = %q, want %q", got, resolvedPlugin)
			}
		})
	}
}

func withoutEnvironment(env []string, names ...string) []string {
	filtered := make([]string, 0, len(env))
	for _, value := range env {
		name, _, _ := strings.Cut(value, "=")
		remove := false
		for _, candidate := range names {
			if name == candidate {
				remove = true
				break
			}
		}
		if !remove {
			filtered = append(filtered, value)
		}
	}
	return filtered
}

func TestTOMLLiteralAndComments(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".config/rolecall")
	os.MkdirAll(p, 0700)
	os.WriteFile(filepath.Join(p, "config.toml"), []byte("workspace = '~/work' # workspace\neditor = 'vim # literal' # editor\nfollow_up_days = 21 # days\ndownloads = \"~/Downloads\" # downloads\n"), 0600)
	for _, dir := range []string{"", "~/override"} {
		c, err := config.Load(home, dir)
		want := filepath.Join(home, "work")
		if dir != "" {
			want = filepath.Join(home, "override")
		}
		if err != nil || c.Workspace != want || c.FollowUpDays != 21 || c.Editor != "vim # literal" || c.Downloads != filepath.Join(home, "Downloads") {
			t.Fatalf("%+v %v", c, err)
		}
	}
}

// follow_up_days outside the 1-90 Settings accepts is clamped into it, with a warning.
func TestLoadClampsFollowUpDaysOutOfRange(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(config.Path(home)), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value, want int
	}{{-3, 1}, {0, 1}, {500, 90}, {1, 1}, {90, 90}} {
		if err := os.WriteFile(config.Path(home), []byte(fmt.Sprintf("follow_up_days = %d\n", tc.value)), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(home, "/ws")
		if err != nil || c.FollowUpDays != tc.want || c.FollowUpDaysSource != config.SourceConfig {
			t.Fatalf("%d: got %d (%s) %v, want %d", tc.value, c.FollowUpDays, c.FollowUpDaysSource, err, tc.want)
		}
		warned := len(c.Warnings) == 1 && c.Warnings[0].Key == "follow_up_days" &&
			c.Warnings[0].Text == fmt.Sprintf("follow_up_days = %d is outside 1-90; using %d", tc.value, tc.want)
		if inRange := tc.value == tc.want; warned == inRange {
			t.Fatalf("%d: warnings %+v", tc.value, c.Warnings)
		}
	}
}

func TestEnsureCreatesMissingFileAndKeepsExisting(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a/b/config.toml")
	if err := config.Ensure(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.Ensure(p); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "x = 1\n" {
		t.Fatalf("existing file changed: %q", b)
	}
}

func TestARelativeDownloadsFolderIsUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	path := config.Path(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("workspace = \"/ws\"\ndownloads = \"Saved/PDFs\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(home, "")
	if err != nil || c.Downloads != filepath.Join(home, "Saved", "PDFs") {
		t.Fatalf("downloads = %q, %v", c.Downloads, err)
	}
}
