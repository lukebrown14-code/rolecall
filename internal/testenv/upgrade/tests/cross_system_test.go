package upgrade_test

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv/upgrade"
)

// crossSystem holds the backups committed for every system to restore.
var crossSystem = filepath.Join("..", "..", "..", "..", "fixtures", "cross-system")

// heldBackup is a copy of the committed backup of that name.
func heldBackup(t *testing.T, name string) string {
	t.Helper()
	held := filepath.Join(t.TempDir(), "backup")
	copyFolder(t, filepath.Join(crossSystem, name), held)
	return held
}

// TestMakeCrossSystemBackup writes the backup V1 saves when it first opens fullDatabase, on the
// system it runs on, to the folder named by ROLECALL_MAKE_BACKUP, which must not exist. Normal
// runs skip it. The committed linux-made, macos-made and windows-made were written this way on those systems,
// from a clean checkout: Git keeps no empty folder, so a backup that lists one cannot be committed.
func TestMakeCrossSystemBackup(t *testing.T) {
	dest := os.Getenv("ROLECALL_MAKE_BACKUP")
	if dest == "" {
		t.Skip("set ROLECALL_MAKE_BACKUP to a folder that does not exist to make the backup")
	}
	done, err := opened(t, collected()[fullDatabase](t))
	if err != nil {
		t.Fatal(err)
	}
	copyFolder(t, done.Backup, dest)
}

// restoredAndChecked restores backup, and fails unless what it holds is what original held,
// file by file and field by field, with only the names in want changed, each to the one it gives,
// and nothing left out or left unlisted.
func restoredAndChecked(t *testing.T, original upgrade.Original, backup string, want map[string]string) {
	t.Helper()
	// A checkout gives every file its own time, which says whether an attached Cover letter is
	// stale. The times a collected Workspace is given are the ones it is compared with.
	held := filepath.Join(t.TempDir(), "backup")
	copyFolder(t, backup, held)
	fixTimes(t, held)
	restored := filepath.Join(t.TempDir(), "restored")
	report, err := store.RestoreBackupReport(held, restored)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.NotHeld) != 0 || len(report.Unlisted) != 0 {
		t.Errorf("restore not full: not held %v, unlisted %v", report.NotHeld, report.Unlisted)
	}
	got := map[string]string{}
	for _, r := range report.Renamed {
		got[r.Path] = r.As
	}
	if !maps.Equal(got, want) {
		t.Errorf("renamed = %v, want %v", got, want)
	}
	original = original.AfterRestore().Renamed(want)
	nothing(t, "restored", upgrade.Unopened(t, original, restored))
	done, err := opened(t, restored)
	if err != nil {
		t.Fatal(err)
	}
	nothing(t, "restored and upgraded", upgrade.Differences(original, restored, done))
}

// A backup made on one system restores on every system to the Workspace it was made from.
func TestABackupMadeOnAnotherSystemRestoresHere(t *testing.T) {
	t.Parallel()
	failIfSkipped(t)
	for _, name := range []string{"linux-made", "macos-made", "windows-made"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			failIfSkipped(t)
			original := upgrade.Read(t, collected()[fullDatabase](t))
			restoredAndChecked(t, original, heldBackup(t, name), nil)
		})
	}
}

// hardNames are names some system cannot hold. Each is written where this system allows it.
var hardNames = []string{
	"notes/Case.md", "notes/case.md", "notes/CON.md", "notes/nul.txt", "notes/a:b.md",
	"notes/q?.md", "notes/star*.md", "notes/quote\".md", "notes/back\\slash.md", "notes/dot.",
	"notes/space ", "notes/café.md", "notes/café.md",
}

// writtenHere writes each of hardNames under root that this system lets it be written, and
// returns the names it refused.
func writtenHere(t *testing.T, root string) (refused []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range hardNames {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("fictional "+name+"\n"), 0o600); err != nil {
			refused = append(refused, name)
		}
	}
	return refused
}

// A backup made on this system, holding every name this system took, restores here to the
// same files. It is the backup V1 saves when it first opens the Workspace.
func TestABackupMadeHereWithHardNamesRestoresHere(t *testing.T) {
	t.Parallel()
	failIfSkipped(t)
	for _, name := range []string{fullDatabase, fullLast} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			failIfSkipped(t)
			root := collected()[name](t)
			refused := writtenHere(t, root)
			t.Logf("%s refused %d of %d names: %q", runtime.GOOS, len(refused), len(hardNames), refused)
			original := upgrade.Read(t, root)
			done, err := opened(t, root)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{}
			if runtime.GOOS == "windows" {
				// Newer releases of Windows take a device name. Others do not, so a restore renames it on all.
				for name, as := range map[string]string{"notes/CON.md": "notes/CON_.md", "notes/nul.txt": "notes/nul_.txt"} {
					if !slices.Contains(refused, name) {
						want[name] = as
					}
				}
			}
			restoredAndChecked(t, original, done.Backup, want)
		})
	}
}

// windowsForm is the name a Windows disk can hold for a name with characters it reserves, as
// WSL writes it: each reserved character becomes U+F000 plus its code. A Linux name may be
// written this way, which is how a Workspace on a WSL drive holds it.
func windowsForm(name string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*\`, r) {
			return 0xf000 + r
		}
		return r
	}, name)
}

// transportable are names that can sit in one folder on a Windows disk, once reserved characters
// are in WSL's form. The others cannot be stored in a folder that a Windows or macOS checkout
// writes: letter-case pairs, device names, trailing dots and spaces, and the composed and
// decomposed forms of one accent, which a macOS disk takes as one name.
var transportable = []string{
	"notes/a:b.md", "notes/q?.md", "notes/star*.md", "notes/quote\".md", "notes/back\\slash.md",
}

// writtenWindowsForm writes the transportable names in WSL's form under root.
func writtenWindowsForm(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range transportable {
		name = windowsForm(name)
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("fictional "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestMakeCrossSystemNamesBackup writes the backup V1 saves when it first opens a Workspace with
// names in WSL's form, to the folder named by ROLECALL_MAKE_NAMES_BACKUP. Normal runs skip it.
func TestMakeCrossSystemNamesBackup(t *testing.T) {
	dest := os.Getenv("ROLECALL_MAKE_NAMES_BACKUP")
	if dest == "" {
		t.Skip("set ROLECALL_MAKE_NAMES_BACKUP to a folder that does not exist to make the backup")
	}
	root := collected()[fullDatabase](t)
	writtenWindowsForm(t, root)
	done, err := opened(t, root)
	if err != nil {
		t.Fatal(err)
	}
	copyFolder(t, done.Backup, dest)
}

// A backup made on Linux of names in WSL's form restores on every system under the same names.
func TestBackupWithWindowsFormNamesRestoresOnEverySystem(t *testing.T) {
	t.Parallel()
	failIfSkipped(t)
	root := collected()[fullDatabase](t)
	writtenWindowsForm(t, root)
	original := upgrade.Read(t, root)
	// Windows keeps a name in WSL's form, so nothing is renamed on any system.
	restoredAndChecked(t, original, heldBackup(t, "linux-made-names"), nil)
}

// A device name, or a name that ends in a dot or a space, is one Windows cannot keep. A restore
// that has Windows's rules gives each its own safe name and lists every rename, with the old
// name and the new one. The rules are simulated, so this runs on Linux only; CI runs the real
// rules on Windows, where these names are refused when they are written.
//
// It does not run in parallel: SimulateWindowsNames changes a value every test reads.
func TestWindowsRestoreListsEveryRename(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Windows rules are simulated here; TestABackupMadeHereWithHardNamesRestoresHere has the real ones")
	}
	failIfSkipped(t)
	want := map[string]string{
		"notes/AUX":     "notes/AUX_",
		"notes/CON.md":  "notes/CON_.md",
		"notes/dot.":    "notes/dot_",
		"notes/nul.txt": "notes/nul_.txt",
		"notes/space ":  "notes/space_",
	}
	root := collected()[fullDatabase](t)
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name := range want {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("fictional "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	original := upgrade.Read(t, root)
	done, err := opened(t, root)
	if err != nil {
		t.Fatal(err)
	}
	undo := store.SimulateWindowsNames()
	defer undo()
	restored := filepath.Join(t.TempDir(), "restored")
	report, err := store.RestoreBackupReport(done.Backup, restored)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range report.Renamed {
		got[r.Path] = r.As
	}
	if !maps.Equal(got, want) {
		t.Errorf("renamed = %v, want %v", got, want)
	}
	listed, err := os.ReadFile(report.RenamedList)
	if err != nil {
		t.Fatal(err)
	}
	for old, as := range want {
		if !strings.Contains(string(listed), strconv.Quote(old)+" as "+strconv.Quote(as)) {
			t.Errorf("the list does not name %q as %q", old, as)
		}
	}
	nothing(t, "restored under the new names", upgrade.Unopened(t, original.AfterRestore().Renamed(want), restored))
}

// A backup that holds a name Windows cannot store loses that file when it is copied to Windows. The
// restore says so, rather than calling the Owner's backup damaged, and writes nothing. Where it was
// made, the same backup restores.
//
// It does not run in parallel: SimulateWindowsNames changes a value every test reads.
func TestWindowsRefusalNamesTheFileItCannotStore(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux can make the backup")
	}
	failIfSkipped(t)
	root := collected()[fullDatabase](t)
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "q?.md"), []byte("fictional\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	original := upgrade.Read(t, root)
	done, err := opened(t, root)
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	refusal := func(backup string) error {
		defer store.SimulateWindowsNames()()
		_, err := store.RestoreBackupReport(backup, filepath.Join(parent, "restored"))
		return err
	}
	// Damage to files before and after the missing one must still be told as damage.
	for _, name := range []string{"certificates/vibration.pdf", "templates/brand.typ"} {
		damaged := filepath.Join(t.TempDir(), "backup")
		copyFolder(t, done.Backup, damaged)
		if err := os.WriteFile(filepath.Join(damaged, filepath.FromSlash(name)), []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := refusal(damaged); err == nil || !strings.Contains(err.Error(), "damaged") || !strings.Contains(err.Error(), name) {
			t.Errorf("refusal with %s damaged = %v", name, err)
		}
	}
	err = refusal(done.Backup)
	if err == nil || !strings.Contains(err.Error(), `"notes/q?.md"`) || !strings.Contains(err.Error(), "computer that made it") || strings.Contains(err.Error(), "damaged") {
		t.Errorf("refusal = %v", err)
	}
	if left, err := os.ReadDir(parent); err != nil || len(left) != 0 {
		t.Errorf("the refused restore left %v (%v)", left, err)
	}
	restoredAndChecked(t, original, done.Backup, nil)
}
