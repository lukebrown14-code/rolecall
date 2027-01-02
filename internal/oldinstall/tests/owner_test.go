//go:build linux

// Package oldinstall_test covers who may remove an old install. A test that is not root cannot
// make files of another user, or be root, so these give the command the user it runs as.
package oldinstall_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/oldinstall"
)

// remove runs `rolecall old-install remove` as user uid on a temporary computer with a package and
// an old install, with home as the home folder. It returns what it says and whether the old
// program is still there.
func remove(t *testing.T, uid int, home string) (said string, kept bool) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("ROLECALL_PLUGIN", "")
	root, prefix := t.TempDir(), filepath.Join(t.TempDir(), "apps")
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	const old = "the 0.x program"
	new := filepath.Join(root, "opt/rolecall/rolecall")
	write(new, "the V1 program", 0o755)
	write(new+"-desktop", "the window", 0o755)
	write(filepath.Join(root, "opt/rolecall/plugin/README.md"), "the Plugin", 0o644)
	write(filepath.Join(root, "opt/rolecall/old-install-files.txt"), fmt.Sprintf("%x  v0.11.2/rolecall\n", sha256.Sum256([]byte(old))), 0o644)
	program := filepath.Join(prefix, "share/rolecall/rolecall")
	write(program, old, 0o755)
	if err := os.MkdirAll(filepath.Join(root, "usr/bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(new, filepath.Join(root, "usr/bin/rolecall")); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": home, "ROLECALL_PREFIX": prefix}
	var out bytes.Buffer
	oldinstall.Command([]string{"remove"}, oldinstall.Env{
		Executable: new, Getenv: func(name string) string { return env[name] }, UID: uid, Out: &out, Err: &out,
		Root: root, MountInfo: "/proc/self/mountinfo",
	})
	_, err := os.Lstat(program)
	return out.String(), err == nil
}

func TestRemoveByTheOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root never removes")
	}
	if said, kept := remove(t, os.Getuid(), t.TempDir()); kept {
		t.Errorf("the Owner's own old install stayed:\n%s", said)
	}
}

// /usr is a home folder that root owns, which is how root's own run looks.
func TestRootNeverRemoves(t *testing.T) {
	if said, kept := remove(t, 0, "/usr"); !kept || !strings.Contains(said, "never removed as root") {
		t.Errorf("kept %v:\n%s", kept, said)
	}
}

func TestOnlyTheOwnerOfAnInstallRemovesIt(t *testing.T) {
	if said, kept := remove(t, os.Getuid()+1, t.TempDir()); !kept || !strings.Contains(said, "belongs to another user") {
		t.Errorf("kept %v:\n%s", kept, said)
	}
}
