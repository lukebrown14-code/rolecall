package tracker_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func TestCreateWorkspaceCreatesStarterFilesGitRepoAndConfig(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "rolecall")

	res, err := tracker.CreateWorkspace(home, "~/rolecall", tracker.CreateWorkspaceOptions{})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if res.Root != target || !res.Created || !res.WroteConfig || res.PreviousExists {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantCfg := filepath.Join(home, ".config", "rolecall", "config.toml")
	if res.ConfigPath != wantCfg {
		t.Fatalf("ConfigPath = %q, want %q", res.ConfigPath, wantCfg)
	}

	for _, rel := range []string{
		"rolecall.sqlite",
		".gitignore",
		"cv",
		"jobs",
		".git",
	} {
		if _, err := os.Stat(filepath.Join(target, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}

	for _, dir := range []string{"", "profile", "cv", "jobs"} {
		info, err := os.Stat(filepath.Join(target, dir))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("%s mode = %04o, want 0700", dir, got)
		}
	}

	if out, err := exec.Command("git", "-C", target, "remote").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("git remotes = %q, %v; want none", out, err)
	}

	s, err := store.OpenWorkspace(target)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if doc, err := s.ReadMasterProfile(); err != nil || !doc.Exists() {
		t.Errorf("starter Profile missing: %v", err)
	}
	for _, name := range store.EditableProfileFiles() {
		if doc, err := s.ReadProfileFile(name); err != nil || !doc.Exists() {
			t.Errorf("starter %s missing: %v", name, err)
		}
	}
	if apps, err := s.Scan(); err != nil || len(apps) != 0 {
		t.Errorf("Scan = %v, %v; want 0 Applications", apps, err)
	}

	cfg, err := config.Load(home, "")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.Workspace != target {
		t.Errorf("config.toml workspace = %q, want %q", cfg.Workspace, target)
	}
}

func TestCreateWorkspaceRefusesNonEmptyNonWorkspaceAndChangesNothing(t *testing.T) {
	for _, switchOpt := range []bool{false, true} {
		name := "default"
		if switchOpt {
			name = "switch"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			target := filepath.Join(home, "rolecall")
			if err := os.MkdirAll(target, 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(target, "keep.txt")
			if err := os.WriteFile(marker, []byte("precious"), 0o600); err != nil {
				t.Fatal(err)
			}

			// Pre-existing valid config.toml should also stay untouched.
			cfgPath := config.Path(home)
			if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
				t.Fatal(err)
			}
			origCfg := "theme = \"dark\"\n"
			if err := os.WriteFile(cfgPath, []byte(origCfg), 0o600); err != nil {
				t.Fatal(err)
			}

			_, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{Switch: switchOpt})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "not empty") {
				t.Fatalf("err = %v, want non-empty refusal", err)
			}

			entries, err := os.ReadDir(target)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "keep.txt" {
				t.Fatalf("target directory was modified: %v", entries)
			}
			gotMarker, err := os.ReadFile(marker)
			if err != nil || string(gotMarker) != "precious" {
				t.Fatalf("marker file changed: %q, %v", gotMarker, err)
			}
			gotCfg, err := os.ReadFile(cfgPath)
			if err != nil || string(gotCfg) != origCfg {
				t.Fatalf("config.toml changed: %q, %v", gotCfg, err)
			}
		})
	}
}

func TestCreateWorkspaceRefusesNonEmptyWithoutExistingConfig(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "rolecall")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "notes.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{}); err == nil {
		t.Fatal("expected refusal for non-empty non-Workspace folder")
	}
	if _, err := os.Stat(config.Path(home)); !os.IsNotExist(err) {
		t.Fatalf("config.toml should not have been created: %v", err)
	}
}

func TestCreateWorkspaceNeverOverwritesBrokenConfig(t *testing.T) {
	for _, switchOpt := range []bool{false, true} {
		name := "default"
		if switchOpt {
			name = "switch"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			cfgPath := config.Path(home)
			if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
				t.Fatal(err)
			}
			broken := "editor = \"nvim\n"
			if err := os.WriteFile(cfgPath, []byte(broken), 0o600); err != nil {
				t.Fatal(err)
			}

			target := filepath.Join(home, "rolecall")
			_, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{Switch: switchOpt})
			var fe *config.FileError
			if !errors.As(err, &fe) {
				t.Fatalf("err = %v, want *config.FileError", err)
			}
			if fe.Path != cfgPath {
				t.Errorf("FileError.Path = %q, want %q", fe.Path, cfgPath)
			}
			gotCfg, err := os.ReadFile(cfgPath)
			if err != nil || string(gotCfg) != broken {
				t.Fatalf("broken config.toml was modified: %q, %v", gotCfg, err)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("Workspace folder was created despite broken config: %v", err)
			}
		})
	}
}

func TestCreateWorkspaceAcceptsEmptyDirectory(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "empty-ws")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{})
	if err != nil {
		t.Fatalf("CreateWorkspace on empty dir: %v", err)
	}
	if !res.Created || !res.WroteConfig {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !tracker.IsWorkspace(target) {
		t.Fatal("target is not a Workspace after initialization")
	}
	if _, err := os.Stat(filepath.Join(target, ".git")); err != nil {
		t.Fatalf("missing .git in initialized empty dir: %v", err)
	}
}

func TestCreateWorkspaceRefusesRegularFileTarget(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "not-a-dir")
	if err := os.WriteFile(target, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{}); err == nil {
		t.Fatal("expected refusal for regular file target")
	}
	if _, err := os.Stat(config.Path(home)); !os.IsNotExist(err) {
		t.Fatalf("config.toml should not have been created: %v", err)
	}
}

func TestCreateWorkspaceExistingWorkspaceHandling(t *testing.T) {
	home := t.TempDir()
	first := filepath.Join(home, "first")
	if _, err := tracker.CreateWorkspace(home, first, tracker.CreateWorkspaceOptions{}); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(first, "profile", "master-profile.md")
	if err := os.WriteFile(sentinel, []byte("# Custom Profile\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without Switch: existing Workspace is refused and untouched.
	if _, err := tracker.CreateWorkspace(home, first, tracker.CreateWorkspaceOptions{}); !errors.Is(err, tracker.ErrAlreadyWorkspace) {
		t.Fatalf("err = %v, want ErrAlreadyWorkspace", err)
	}

	// Create a second Workspace without Switch: config.toml stays on first.
	second := filepath.Join(home, "second")
	res, err := tracker.CreateWorkspace(home, second, tracker.CreateWorkspaceOptions{})
	if err != nil {
		t.Fatalf("second CreateWorkspace: %v", err)
	}
	if !res.Created || res.WroteConfig || !res.PreviousExists || res.Previous != first {
		t.Fatalf("unexpected result for second without Switch: %+v", res)
	}
	cfg, err := config.Load(home, "")
	if err != nil || cfg.Workspace != first {
		t.Fatalf("config.toml switched away from first: %q, %v", cfg.Workspace, err)
	}

	// With Switch on an existing Workspace: adopts it without overwriting its files.
	res, err = tracker.CreateWorkspace(home, second, tracker.CreateWorkspaceOptions{Switch: true})
	if err != nil {
		t.Fatalf("Switch to existing second: %v", err)
	}
	if res.Created || !res.WroteConfig || !res.PreviousExists || res.Previous != first {
		t.Fatalf("unexpected result for Switch to existing: %+v", res)
	}
	cfg, err = config.Load(home, "")
	if err != nil || cfg.Workspace != second {
		t.Fatalf("config.toml did not switch to second: %q, %v", cfg.Workspace, err)
	}

	// Switch back to first and confirm custom file was never overwritten.
	res, err = tracker.CreateWorkspace(home, first, tracker.CreateWorkspaceOptions{Switch: true})
	if err != nil {
		t.Fatalf("Switch back to first: %v", err)
	}
	if res.Created || !res.WroteConfig || res.Previous != second {
		t.Fatalf("unexpected result switching back: %+v", res)
	}
	got, err := os.ReadFile(sentinel)
	if err != nil || string(got) != "# Custom Profile\n" {
		t.Fatalf("existing Workspace file was overwritten: %q, %v", got, err)
	}
}

func TestCreateWorkspaceReplacesMissingConfiguredWorkspace(t *testing.T) {
	home := t.TempDir()
	cfgPath := config.Path(home)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(home, "deleted-workspace")
	if err := os.WriteFile(cfgPath, []byte("workspace = \""+missing+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(home, "fresh")
	res, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if !res.Created || !res.WroteConfig || res.PreviousExists || res.Previous != missing {
		t.Fatalf("unexpected result: %+v", res)
	}
	cfg, err := config.Load(home, "")
	if err != nil || cfg.Workspace != target {
		t.Fatalf("config.toml workspace = %q, %v; want %q", cfg.Workspace, err, target)
	}
}

func TestCreateWorkspaceHonoursXDGConfigHomeAndPreservesTables(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)

	cfgPath := filepath.Join(xdg, "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("[sweep]\ncommand = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(home, "ws")
	res, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if res.ConfigPath != cfgPath {
		t.Fatalf("ConfigPath = %q, want %q", res.ConfigPath, cfgPath)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	key, table := strings.Index(string(got), "workspace = "), strings.Index(string(got), "[sweep]")
	if key < 0 || table < 0 || key > table {
		t.Fatalf("workspace key not written above table:\n%s", got)
	}
}

func TestCreateWorkspaceGitFailureWritesNoConfig(t *testing.T) {
	home := t.TempDir()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho git broken >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	target := filepath.Join(home, "ws")
	_, err := tracker.CreateWorkspace(home, target, tracker.CreateWorkspaceOptions{})
	if err == nil || !strings.Contains(err.Error(), "git init failed: git broken") {
		t.Fatalf("err = %v, want git failure", err)
	}
	if _, err := os.Stat(config.Path(home)); !os.IsNotExist(err) {
		t.Fatalf("config.toml was written despite git failure: %v", err)
	}
}

func TestCreateWorkspaceValidatesInputsAndIsWorkspace(t *testing.T) {
	home := t.TempDir()
	if _, err := tracker.CreateWorkspace("", filepath.Join(home, "ws"), tracker.CreateWorkspaceOptions{}); err == nil {
		t.Error("expected error for empty home")
	}
	if _, err := tracker.CreateWorkspace(home, "   ", tracker.CreateWorkspaceOptions{}); err == nil {
		t.Error("expected error for blank target")
	}

	if tracker.IsWorkspace("") || tracker.IsWorkspace(filepath.Join(home, "missing")) {
		t.Error("missing or empty path reported as Workspace")
	}
	dirWithSubdir := filepath.Join(home, "trick")
	if err := os.MkdirAll(filepath.Join(dirWithSubdir, "workspace.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if tracker.IsWorkspace(dirWithSubdir) {
		t.Error("folder with directory named workspace.json reported as Workspace")
	}
	if _, err := tracker.CreateWorkspace(home, dirWithSubdir, tracker.CreateWorkspaceOptions{Switch: true}); err == nil {
		t.Error("expected refusal for folder holding a workspace.json directory")
	}
}

func TestLegacyWorkspaceRecognisedWithoutMigration(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if !tracker.IsWorkspace(root) {
		t.Fatal("legacy Workspace not recognised")
	}
	if _, err := os.Stat(filepath.Join(root, "rolecall.sqlite")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Workspace probe migrated legacy files")
	}
}
