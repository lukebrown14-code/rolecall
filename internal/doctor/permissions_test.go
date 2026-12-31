package doctor

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestCheckReportsLooseWorkspaceFilesAndFolders(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	root := t.TempDir()
	nested := filepath.Join(root, "Applications")
	private := filepath.Join(nested, "Example")
	if err := os.MkdirAll(private, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(private, "profile.md")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{root: 0o755, nested: 0o755, file: 0o644} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}

	warnings, err := Check(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(warnings, "\n")
	for _, want := range []string{
		root + " (directory): permissions 0755; fix with chmod 700 " + root,
		nested + " (directory): permissions 0755; fix with chmod 700 " + nested,
		file + " (file): permissions 0644; fix with chmod 600 " + file,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings missing %q:\n%s", want, got)
		}
	}
}

func TestCheckReportsLooseFilesInsideWorkspace(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(root, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(private, "profile.md")
	if err := os.WriteFile(file, []byte("fictional"), 0o644); err != nil {
		t.Fatal(err)
	}

	warnings, err := Check(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], file+" (file)") || !strings.Contains(warnings[0], "chmod 600 "+file) {
		t.Fatalf("warnings = %v, want file warning with chmod fix for %s", warnings, file)
	}
}

// A Workspace that is a git repository reports no warnings about .git: git manages its
// own file modes, and the walk must not descend into hidden directories.
func TestCheckIgnoresGitDirectory(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "init", root).Run(); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	warnings, err := Check(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("fresh git Workspace warnings = %v, want none", warnings)
	}
}

func TestCheckReportsAllClearForPrivateWorkspace(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "private.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	warnings, err := Check(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("private Workspace warnings = %v, want none", warnings)
	}
}

// A copied Workspace trips every file: one summary line carries the one command, and the
// other warnings keep their place.
func TestCollapsePermissionsFoldsPerPathWarnings(t *testing.T) {
	in := []string{
		"/w/a (file): permissions 0644; fix with chmod 600 /w/a",
		"/w/b (file): permissions 0644; fix with chmod 600 /w/b",
		"/w/c (directory): permissions 0755; fix with chmod 700 /w/c",
		"git remote origin is public",
	}
	got := CollapsePermissions(in, "/w")
	if len(got) != 2 || !strings.Contains(got[0], "3 files and folders") || !strings.Contains(got[0], "rolecall doctor --fix") || strings.Contains(got[0], "chmod -R go-rwx /w") != (private.Windows == nil) || got[1] != in[3] {
		t.Fatalf("collapsed = %q", got)
	}
	// One path keeps its own, more precise line.
	if one := CollapsePermissions(in[:1], "/w"); len(one) != 1 || one[0] != in[0] {
		t.Fatalf("single warning changed: %q", one)
	}
}

// .previous/ is hidden, and holds the Owner's own words, so a copied Workspace must not leave it open.
func TestKeptCopiesAreCheckedAndFixed(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	root := t.TempDir()
	kept := filepath.Join(root, "cv", ".previous")
	if err := os.MkdirAll(kept, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(kept, "general.md")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{root: 0o700, kept: 0o755, file: 0o644} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	warnings, err := Check(root, nil)
	if err != nil || len(warnings) != 2 {
		t.Errorf("Check = %v, %v, want .previous/ and the file in it", warnings, err)
	}
	if fixed, err := Fix(root); err != nil || fixed != 2 {
		t.Errorf("Fix = %d, %v", fixed, err)
	}
}

// Fix tightens exactly what Check reports, so Check is quiet after it. A hidden folder
// (git's) and a symlink's target are left as they were.
func TestFixMakesTheWorkspacePrivate(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	root := t.TempDir()
	folder := filepath.Join(root, "jobs", "role")
	hidden := filepath.Join(root, ".git")
	for _, dir := range []string{folder, hidden} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(folder, "resume.md")
	gitFile := filepath.Join(hidden, "config")
	outside := filepath.Join(t.TempDir(), "outside.md")
	for _, path := range []string{file, gitFile, outside} {
		if err := os.WriteFile(path, []byte("fictional"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(folder, "link.md")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, filepath.Join(root, "jobs"), folder} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Execute-only for the group stays an exec bit for the Owner: Fix removes group and
	// other bits and nothing else.
	script := filepath.Join(folder, "run.sh")
	if err := os.WriteFile(script, nil, 0o751); err != nil {
		t.Fatal(err)
	}

	fixed, err := Fix(root)
	if err != nil {
		t.Fatal(err)
	}
	if fixed != 5 {
		t.Errorf("Fix fixed %d paths, want 5 (3 folders, 2 files)", fixed)
	}
	for path, want := range map[string]os.FileMode{
		root: 0o700, folder: 0o700, file: 0o600, script: 0o700, gitFile: 0o644, outside: 0o644,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", path, got, want)
		}
	}
	if warnings, err := Check(root, nil); err != nil || len(warnings) != 0 {
		t.Errorf("Check after Fix = %v, %v; want none", warnings, err)
	}
}

func TestDoctorOnWindowsAsksTheAccessLists(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "profile.md")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	warnings, err := Check(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 2 || !strings.Contains(warnings[1], file) || strings.Contains(strings.Join(warnings, ""), "chmod") {
		t.Errorf("warnings = %q", warnings)
	}
	if one := CollapsePermissions(warnings, root); len(one) != 1 || !strings.Contains(one[0], "doctor --fix") || strings.Contains(one[0], "chmod") {
		t.Errorf("collapsed = %q", one)
	}
	if fixed, err := Fix(root); err != nil || fixed != 2 || len(k.Folders) != 1 || len(k.Insides) != 1 {
		t.Errorf("fixed %d, %v: folders %q, files %q", fixed, err, k.Folders, k.Insides)
	}
	k.InsideErr = private.ErrLinked // one that is left as it is does not stop the rest
	if fixed, err := Fix(root); !errors.Is(err, private.ErrLinked) || fixed != 1 {
		t.Errorf("fixed %d, %v", fixed, err)
	}
	k.Err = private.ErrNoPermissions
	if warnings, err = Check(root, nil); err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "FAT") {
		t.Errorf("on a disk without permissions: %q, %v", warnings, err)
	}
}

// .rolecall-fetched/ is hidden, and holds ads and their addresses.
func TestFetchedAdsAreCheckedAndFixed(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	root := t.TempDir()
	dir := filepath.Join(root, store.FetchedAdsDir)
	file := filepath.Join(dir, "ad")
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if fixed, err := Fix(root); err != nil || fixed != 1 {
		t.Errorf("Fix = %d, %v, want the fetched ad", fixed, err)
	}
}
