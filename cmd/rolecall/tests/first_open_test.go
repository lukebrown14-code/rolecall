package main_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The full backup before V1 first opens a Workspace (ADR-0025), seen from outside the built
// program. The Desktop app's half is in cmd/rolecall/first_open_test.go, and a crash partway
// in internal/store/first_open_internal_test.go.

const (
	fixtures      = "../../../fixtures"
	firstOpenTime = 30 * time.Second
)

// openWithMCP starts command, which runs `rolecall mcp` on a Workspace, as an AI client that
// leaves at once does. The server exits 0 only if the Workspace opened.
func openWithMCP(t *testing.T, name string, args ...string) (opened bool, told string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), firstOpenTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := exitCode(t, cmd.Run())
	if stdout.Len() != 0 {
		t.Errorf("stdout is for protocol messages only, got %q", stdout.String())
	}
	return code == 0, stderr.String()
}

func TestMCPBacksUpBeforeV1FirstOpensAWorkspace(t *testing.T) {
	t.Skip("#521 saves the backup before V1 first opens a Workspace")
	binary := buildRolecall(t)
	testenv.FirstOpen(t, fixtures, func(t *testing.T, root string) (bool, string) {
		return openWithMCP(t, binary, "mcp", "--dir", root)
	})
}

// openInBrowserMode starts Browser mode on root and stops it once it prints its link.
func openInBrowserMode(t *testing.T, binary, root string) (opened bool, told string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), firstOpenTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--browser", "--no-open", "--dir", root)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(stdout)
	for !opened && lines.Scan() {
		opened = strings.HasPrefix(lines.Text(), "Rolecall is at ")
	}
	if opened {
		_ = cmd.Process.Signal(os.Interrupt)
	}
	_, _ = io.Copy(io.Discard, stdout)
	if code := exitCode(t, cmd.Wait()); !opened && code != 1 {
		t.Errorf("Browser mode exited %d without opening, want 1", code)
	}
	return opened, stderr.String()
}

func TestBrowserModeBacksUpBeforeV1FirstOpensAWorkspace(t *testing.T) {
	t.Skip("#521 saves the backup before V1 first opens a Workspace")
	binary := buildRolecall(t)
	testenv.FirstOpen(t, fixtures, func(t *testing.T, root string) (bool, string) {
		return openInBrowserMode(t, binary, root)
	})
}

// The first open is the Workspace's, not each program's: Browser mode after an AI client
// saves nothing more.
func TestTheFirstOpenBackupIsSavedOnceForEveryProgram(t *testing.T) {
	t.Skip("#521 saves the backup before V1 first opens a Workspace")
	binary := buildRolecall(t)
	root := testenv.BeforeV1Workspace(t, fixtures)
	if opened, told := openWithMCP(t, binary, "mcp", "--dir", root); !opened {
		t.Fatal(told)
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 1 {
		t.Fatalf("backups after rolecall mcp = %v, want 1", backups)
	}
	if opened, told := openInBrowserMode(t, binary, root); !opened {
		t.Fatal(told)
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 1 {
		t.Errorf("backups after Browser mode too = %v, want 1", backups)
	}
}

// A disk that fills partway through the backup stops the open. A limit on file size stands in
// for the full disk: the system refuses the write that would copy the large CV, after smaller
// files were copied, while everything else opening writes still fits.
func TestAFullDiskDuringTheFirstOpenBackupStopsTheOpen(t *testing.T) {
	t.Skip("#521 saves the backup before V1 first opens a Workspace")
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh sets the limit on file size, and is not installed")
	}
	const (
		limitBlocks = "8192"   // 4 MiB in the 512-byte blocks sh counts; 8 MiB if it counts 1 KiB
		largeCV     = 12 << 20 // over the limit either way
	)
	binary := buildRolecall(t)
	root := testenv.BeforeV1Workspace(t, fixtures)
	if err := os.WriteFile(filepath.Join(root, "cv", "large.pdf"), make([]byte, largeCV), 0o600); err != nil {
		t.Fatal(err)
	}
	before := testenv.WorkspaceState(t, root)

	opened, told := openWithMCP(t, sh, "-c", `ulimit -f "$1" && shift && exec "$@"`, "sh", limitBlocks, binary, "mcp", "--dir", root)
	if opened {
		t.Error("Workspace opened without a backup")
	} else if !strings.Contains(strings.ToLower(told), "back up") {
		t.Errorf("the Owner was not told the backup failed: %q", told)
	}
	testenv.RequireUnchanged(t, root, before)
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("left an incomplete backup: %v", backups)
	}

	if opened, told := openWithMCP(t, binary, "mcp", "--dir", root); !opened {
		t.Fatalf("Workspace did not open once there was room: %s", told)
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 1 {
		t.Errorf("backups once there was room = %v, want 1", backups)
	}
}

// A Workspace V1 creates has nothing from before V1 to keep. This holds already, so it is not
// skipped: it stops #521 from backing up every Workspace it has not seen.
func TestANewWorkspaceNeedsNoFirstOpenBackup(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	root := filepath.Join(home, ".rolecall", "workspace")
	create := exec.Command(binary)
	create.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "XDG_CONFIG_HOME=")
	if out, _, _ := launchUntil(t, create, exists(filepath.Join(home, ".config", "rolecall", "config.toml"))); !exists(filepath.Join(root, "rolecall.sqlite"))() {
		t.Fatalf("first run created no Workspace:\n%s", out)
	}
	for range 2 {
		if opened, told := openWithMCP(t, binary, "mcp", "--dir", root); !opened {
			t.Fatal(told)
		}
		if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
			t.Fatalf("backed up a new Workspace: %v", backups)
		}
	}
}
