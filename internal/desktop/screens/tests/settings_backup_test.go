package screens_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestWorkspaceBackup(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	writer := s.KeepingPrevious(nil)
	write := func(text string) {
		t.Helper()
		if err := writer.WriteDocument(filepath.Join(root, "jobs", restartID), "resume.md", []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	write("second")
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	write("later")
	dest := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	recovered := openProduction(t, dest)
	folder := filepath.Join(dest, "jobs", restartID)
	apps, err := recovered.Scan()
	if err != nil || len(apps) != 1 || apps[0].Folder != folder {
		t.Fatal(apps, err)
	}
	history, err := recovered.DocumentHistory(folder, "resume.md")
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
	old, err := recovered.ReadDocumentVersion(folder, "resume.md", history[1].ID)
	if err != nil || string(old) != "first" || restartFile(t, folder, "resume.md") != "second" {
		t.Fatal(string(old), err)
	}
}

func TestWorkspaceBackupDamage(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(backup, restartMeta), "damaged")
	dest := filepath.Join(t.TempDir(), "restored")
	for _, path := range []string{dest, root} {
		if err := store.RestoreBackup(backup, path); err == nil {
			t.Fatalf("accepted damaged backup at %s", path)
		}
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("published partial restore")
	}
	if apps, err := s.Scan(); err != nil || len(apps) != 1 || apps[0].Company != "Fern Systems" {
		t.Fatal(apps, err)
	}
}

func TestWorkspaceBackupDesktop(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	page := desktop.get("/settings?page=backup-and-export")
	says(t, page, "/settings/backup", "/settings/restore", "not encrypted", "Enter a full path")
	silent(t, page, "Choose backup parent…")
	backup := filepath.Join(t.TempDir(), "backup")
	dest := filepath.Join(t.TempDir(), "new workspace")
	says(t, desktop.post("/settings/backup", url.Values{"destination": {backup}}), "Backup saved")
	restore := func(path string) string {
		return desktop.post("/settings/restore", url.Values{"source": {backup}, "destination": {path}})
	}
	says(t, restore(filepath.Join(root, "nested")), "outside")
	says(t, restore(dest), "Restored")
	if apps, err := openProduction(t, dest).Scan(); err != nil || len(apps) != 1 {
		t.Fatal(apps, err)
	}
}

// Save backup names the Owner's file it cannot hold, and Settings no longer says that a copy
// leaves some behind.
func TestSaveBackupNamesWhatItCannotHoldOnTheScreen(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	put(t, filepath.Join(root, "certificate.txt"), "mine")
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "scans")); err != nil {
		t.Skip("no links on this system", err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	says(t, desktop.post("/settings/backup", url.Values{"destination": {backup}}),
		"Backup saved", "does not hold these in full: scans (it is a link to", "rolecall-backup-files.txt")
	if got, err := os.ReadFile(filepath.Join(backup, "certificate.txt")); err != nil || string(got) != "mine" {
		t.Errorf("certificate.txt = %q, %v", got, err)
	}
	says(t, desktop.get("/settings?page=backup-and-export"), "every other file in the Workspace folder")
}

// The notice after an upgrade that stopped part way names the backup an older version can read.
func TestTheFirstBackupNoticeNamesTheBackupFromBeforeAnUpgrade(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	record := s.FirstOpenBackup()
	// What a stopped upgrade records, with the one backup standing for both.
	record.Earlier = record.Backup
	record.More = 5
	value, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("UPDATE preferences SET value=? WHERE name='first_open_backup'", string(value)); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(record.Backup, "rolecall-backup-files.txt")
	says(t, desktop.get("/settings?page=backup-and-export"), "Rolecall cannot tell whether it is of this Workspace", "There are 5 more", list)
}

// A Workspace opened under the folder name of an earlier one is not told that the earlier one's
// backup is its own.
func TestAnotherWorkspaceUnderTheSameNameIsNotToldTheBackupIsItsOwn(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "workspace")
	open := func() *store.Store {
		t.Helper()
		s, err := store.OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	copyFixture := func(name string) {
		t.Helper()
		if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "..", "..", "fixtures", name))); err != nil {
			t.Fatal(err)
		}
	}
	copyFixture("v0.11-workspace")
	first := open()
	theirs := first.FirstOpenBackup().Backup
	if err := errors.Join(first.Close(), os.RemoveAll(root)); err != nil {
		t.Fatal(err)
	}
	// Another Workspace, already in this format and never opened here.
	copyFixture("v0.11-workspace")
	if err := open().Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{"DELETE FROM preferences WHERE name LIKE 'first_open_backup%'", "PRAGMA application_id=0"} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := open()
	t.Cleanup(func() { _ = s.Close() })
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	page := desktop.get("/settings?page=backup-and-export")
	says(t, page, theirs, "Rolecall cannot tell whether it is of this Workspace")
	if strings.Contains(page, "use the backup saved before the update") {
		t.Error("the notice claims another Workspace's backup")
	}
}

// Restoring a backup that holds a Guardrail at Allow says it came back at Ask each time, and
// says nothing of the kind when none was at Allow.
func TestWorkspaceRestoreSaysWhenAnAllowWasSetToAsk(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	restore := func(backup string) (string, string) {
		dest := filepath.Join(t.TempDir(), "restored")
		return dest, desktop.post("/settings/restore", url.Values{"source": {backup}, "destination": {dest}})
	}
	backUp := func() string {
		backup := filepath.Join(t.TempDir(), "backup")
		if err := s.Backup(backup); err != nil {
			t.Fatal(err)
		}
		return backup
	}

	if err := s.SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailTracks: store.GuardrailBlock}); err != nil {
		t.Fatal(err)
	}
	if _, got := restore(backUp()); !strings.Contains(got, "Restored") || strings.Contains(got, "Ask each time") {
		t.Errorf("restore with no Guardrail at Allow said %q", got)
	}

	if err := s.SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailProfile: store.GuardrailAllow}); err != nil {
		t.Fatal(err)
	}
	dest, got := restore(backUp())
	// A browser cannot switch Workspace: there is no folder picker.
	says(t, got, "Restored", "Guardrails at Allow were set to Ask each time", "Start Rolecall with --dir")
	modes, err := another(t, dest).GuardrailModes()
	if err != nil || modes[store.GuardrailProfile] != store.GuardrailAsk || modes[store.GuardrailTracks] != store.GuardrailBlock {
		t.Errorf("restored modes = %v, %v", modes, err)
	}
	if modes, err := s.GuardrailModes(); err != nil || modes[store.GuardrailProfile] != store.GuardrailAllow {
		t.Errorf("open Workspace modes = %v, %v; want Profile still at Allow", modes, err)
	}
}

func TestWorkspaceBackupRecoveryCommand(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	sent := filepath.Join("jobs", restartID, "sent", "resume.md")
	put(t, filepath.Join(root, sent), "submitted")
	s := openProduction(t, root)
	const original = "Experience\r\n- Led 17 builds\r\n"
	if err := s.UpdateOnboarding(store.OnboardingChange{
		Action: "import", Name: "original.txt", Original: []byte(original),
	}, "Desktop"); err != nil {
		t.Fatal(err)
	}
	onboarding, err := s.Onboarding()
	if err != nil || len(onboarding.Sources) != 1 {
		t.Fatal(onboarding, err)
	}
	writer := s.KeepingPrevious(nil)
	for _, text := range []string{"first", "second"} {
		if err := writer.WriteDocument(folder, "resume.md", []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}

	damaged := t.TempDir()
	const invalidDB = "damaged SQLite database"
	put(t, filepath.Join(damaged, "rolecall.sqlite"), invalidDB)
	xdg := t.TempDir()
	put(t, filepath.Join(xdg, "rolecall", "config.toml"), "workspace = "+strconv.Quote(damaged))
	binary := build(t)
	command := func(args ...string) (string, error) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Env = append(os.Environ(), "HOME="+xdg, "USERPROFILE="+xdg, "XDG_CONFIG_HOME="+xdg)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := command("mcp", "--dir", damaged); err == nil || !strings.Contains(out, "file is not a database") {
		t.Fatalf("damaged active Workspace opened: %v: %s", err, out)
	}
	dest := filepath.Join(t.TempDir(), "new workspace")
	if out, err := command("restore", backup, dest); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got := restartFile(t, damaged, "rolecall.sqlite"); got != invalidDB {
		t.Fatal("restore changed the active Workspace")
	}

	recovered := openProduction(t, dest)
	restoredFolder := filepath.Join(dest, "jobs", restartID)
	if apps, err := recovered.Scan(); err != nil || len(apps) != 1 || apps[0].Folder != restoredFolder {
		t.Fatal(apps, err)
	}
	history, err := recovered.DocumentHistory(restoredFolder, "resume.md")
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
	old, err := recovered.ReadDocumentVersion(restoredFolder, "resume.md", history[1].ID)
	if err != nil || string(old) != "first" || restartFile(t, restoredFolder, "resume.md") != "second" {
		t.Fatal("lost Document version", err)
	}
	if got := restartFile(t, dest, sent); got != "submitted" {
		t.Fatal("lost submitted bytes")
	}
	name, raw, err := recovered.ResumeSource(onboarding.Sources[0].ID)
	if err != nil || name != "original.txt" || string(raw) != original {
		t.Fatal("lost original Resume", err)
	}
	if err := os.Rename(filepath.Join(dest, "resume-sources"), filepath.Join(t.TempDir(), "sources")); err != nil {
		t.Fatal(err)
	}
	incomplete := filepath.Join(t.TempDir(), "incomplete")
	if err := recovered.Backup(incomplete); err == nil || !strings.Contains(err.Error(), "imported Resume") {
		t.Fatal("expected backup to reject the missing original Resume", err)
	}
	if _, err := os.Stat(incomplete); !os.IsNotExist(err) {
		t.Fatal("published an incomplete backup", err)
	}
}

func TestWorkspaceBackupSentCopies(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	sent := filepath.Join("jobs", restartID, "sent", "resume.md")
	put(t, filepath.Join(root, sent), "submitted")
	s := openProduction(t, root)
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, sent), "changed")
	dest := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	if got := restartFile(t, dest, sent); got != "submitted" {
		t.Fatal(got)
	}
	if err := s.Backup(filepath.Join(t.TempDir(), "damaged")); err == nil {
		t.Fatal("backed up a modified submission")
	}
}

func TestBackupPickerOnlySuggestsPaths(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	parent := t.TempDir()
	existing := filepath.Join(parent, "rolecall-backup-2026-11-01")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	host := &fakeHost{picks: []folderPick{
		{path: parent, ok: true}, {path: existing, ok: true}, {path: existing, ok: true},
		{path: parent, ok: true}, {path: root, ok: true}, {}, {err: errors.New("picker unavailable")},
	}}
	now := func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC) }
	m := signedInMover(t, startWithStore(t, openProduction(t, root), screens.WithHost(host), screens.WithClock(now)), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, desktop.get("/settings?page=backup-and-export"), "Choose backup parent…", "Choose existing backup…", "Choose restore parent…")
	pick := func(field string) string {
		return desktop.post("/settings/backup/pick?field="+field, url.Values{"source": {existing}})
	}
	says(t, pick("backup-destination"), existing+"-2", `hx-swap-oob="outerHTML"`, `data-draft`)
	says(t, pick("restore-source"), `id="restore-source"`, `value="`+existing+`"`)
	says(t, pick("restore-destination"), "outside the Workspace")
	restored := filepath.Join(parent, "rolecall-restored-2026-11-01")
	says(t, pick("restore-destination"), restored)
	says(t, pick("backup-destination"), "outside the Workspace")
	if got := pick("restore-source"); got != "" {
		t.Fatal("cancelling the picker replaced the typed value")
	}
	says(t, pick("backup-destination"), "Try again")
	for _, path := range []string{existing + "-2", restored} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("destination created before explicit submit: %v", err)
		}
	}
}

func TestCopyToDefaultWorkspace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := restartWorkspace(t)
	m := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	dest := filepath.Join(home, ".rolecall", "workspace")
	says(t, desktop.get("/settings?page=backup-and-export"), "Copy to default folder")
	says(t, desktop.post("/settings/backup/migrate", nil), "Verified", dest)
	if apps, err := openProduction(t, dest).Scan(); err != nil || len(apps) != 1 {
		t.Fatal(apps, err)
	}
	says(t, desktop.post("/settings/backup/migrate", nil), "already exists")
	if desktop.server.WorkspaceRoot() != root {
		t.Fatal("changed open workspace")
	}
}

func TestDesktopBackupRequiresMatchingPicks(t *testing.T) {
	root, parent := restartWorkspace(t), t.TempDir()
	backup := filepath.Join(parent, "rolecall-backup-2026-11-01")
	dest := filepath.Join(parent, "rolecall-restored-2026-11-01")
	host := &fakeHost{picks: []folderPick{{path: parent, ok: true}, {path: parent, ok: true}, {path: backup, ok: true}}}
	now := func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC) }
	m := signedInMover(t, startWithStore(t, openProduction(t, root), screens.WithHost(host), screens.WithClock(now)), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	pick := func(field string) string {
		return d.post("/settings/backup/pick?field="+field, url.Values{"destination": {filepath.Join(parent, "typed")}})
	}
	save := func(path string) string { return d.post("/settings/backup", url.Values{"destination": {path}}) }
	restore := func(path string) string {
		return d.post("/settings/restore", url.Values{"source": {backup}, "destination": {path}})
	}
	says(t, save(backup), "Choose")
	says(t, pick("backup-destination"), backup, "readonly")
	if host.pickCalls[0].initial == parent {
		t.Fatal("picker used a typed folder")
	}
	says(t, save(backup+"-changed"), "Choose")
	says(t, save(backup), "Backup saved")
	says(t, pick("restore-destination"), dest)
	says(t, save(dest), "Choose")
	says(t, restore(dest), "Choose")
	says(t, pick("restore-source"), backup)
	says(t, restore(dest+"-changed"), "Choose")
	restored := restore(dest)
	says(t, restored, "Restored", "Settings → Folders and editor → Switch Workspace")
	silent(t, restored, "--dir")
}

func TestBrowserBackupRejectsNetworkPaths(t *testing.T) {
	root := restartWorkspace(t)
	m := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	for _, path := range []string{`\\server\share`, `//server/share`, `/\server/share`, `\\?\UNC\server\share`, `\\.\C:\backup`, `\??\C:\folder`, `\\wsl.localhost\Ubuntu\backup`} {
		says(t, d.post("/settings/backup", url.Values{"destination": {path}}), "local folder")
		says(t, d.post("/settings/restore", url.Values{"source": {path}, "destination": {root}}), "local folder")
		says(t, d.post("/settings/restore", url.Values{"source": {root}, "destination": {path}}), "local folder")
	}
}

func TestPickerRejectsNetworkFolderBeforeUse(t *testing.T) {
	host := &fakeHost{picks: []folderPick{{path: "//server/share/backup", ok: true}, {path: "//server/share", ok: true}}}
	s := settingsStart(t, screens.WithHost(host))
	for _, field := range []string{"restore-source", "backup-destination"} {
		says(t, s.post("/settings/backup/pick?field="+field, nil), "Choose a local folder")
	}
}

// With very many files the screen says how many and what to do, and folds the names away.
func TestTheBackupScreensFoldAwayVeryManyNames(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	elsewhere := t.TempDir()
	var names []string
	for i := range 25 {
		names = append(names, fmt.Sprintf("link-%02d", i))
		if err := os.Symlink(elsewhere, filepath.Join(root, names[i])); err != nil {
			t.Skip("no links on this system", err)
		}
	}
	backup := filepath.Join(t.TempDir(), "backup")
	check := func(page, first string) {
		t.Helper()
		says(t, page, first, "25 files or folders", "<details>", "<summary>")
		if count, details := strings.Index(page, "25 files or folders"), strings.Index(page, "<details>"); count > details {
			t.Error("the count comes after the names")
		}
		for _, name := range names {
			if !strings.Contains(page, "<li>"+name+" (") {
				t.Errorf("%s is not listed", name)
			}
		}
	}
	check(desktop.post("/settings/backup", url.Values{"destination": {backup}}), "Backup saved")
	check(desktop.post("/settings/restore", url.Values{"source": {backup}, "destination": {filepath.Join(t.TempDir(), "restored")}}), "Restored")
}

// A name is drawn as it is: with one space where it has two, it would be another file's.
func TestTheBackupScreensKeepEverySpaceOfAName(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "First  Aid.pdf")); err != nil {
		t.Skip("no links on this system", err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	says(t, desktop.post("/settings/backup", url.Values{"destination": {backup}}), `<p class="exact">`, "First  Aid.pdf (")
	says(t, desktop.post("/settings/restore", url.Values{"source": {backup}, "destination": {filepath.Join(t.TempDir(), "restored")}}),
		`<p class="exact">`, "First  Aid.pdf (")
	// What keeps the spaces, here and in the notices of the first open and of privacy.
	says(t, read(t, "../static/app.css"), ".exact,\n.exact li,\n.first-backup code,\n.first-backup li {\n  white-space: pre-wrap;\n}")
}
