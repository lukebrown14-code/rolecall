package store_test

import (
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const (
	backupList = "rolecall-backup-files.txt"
	backupSeal = "rolecall-backup.sha256"
	database   = "rolecall.sqlite"
	feedback   = ".rolecall-feedback.md"
	activity   = ".rolecall-activity.log"
	beforeV08  = "old-releases/v0.7.4"
)

// listOf is the text of the list in a whole backup.
func listOf(t *testing.T, backup string) string {
	t.Helper()
	return fileText(t, filepath.Join(backup, backupList))
}

// contents is what each path under root is: a file's text, where a link leads, or what kind
// of thing it is. What cannot be read says so. The lock and the database are left out: the one
// is empty and the other is compared by its records.
func contents(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		if rel == ".rolecall-lock" && entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil && info.Size() == 0 {
				return nil
			}
		}
		if rel == database || strings.HasPrefix(rel, database+"-") {
			return nil
		}
		switch {
		case walkErr != nil:
			found[rel] = "unreadable folder"
		case entry.IsDir():
			found[rel] = "folder"
		case entry.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			found[rel] = "link to " + link
		case entry.Type().IsRegular():
			b, err := os.ReadFile(path)
			if found[rel] = "file " + string(b); err != nil {
				found[rel] = "unreadable file"
			}
		default:
			found[rel] = "special"
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// missing are the paths in want that got lacks or holds differently.
func missing(want, got map[string]string) []string {
	var paths []string
	for path, is := range want {
		if got[path] != is {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return paths
}

// unasked are the paths in got that before does not have.
func unasked(got, before map[string]string) []string {
	var paths []string
	for path := range got {
		if _, ok := before[path]; !ok {
			paths = append(paths, path)
		}
	}
	return paths
}

func applications(t *testing.T, root string) []string {
	t.Helper()
	s := openAndClose(t, root)
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, a := range apps {
		found = append(found, filepath.Base(a.Folder)+" "+a.Status+" "+a.Title)
	}
	slices.Sort(found)
	return found
}

func link(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
}

// unreadable takes every permission from path until the test ends.
func unreadable(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	if f, err := os.Open(path); err == nil {
		_ = f.Close()
		t.Skip("this user can read it all the same")
	}
}

func firstMatch(t *testing.T, root string, pattern ...string) string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(append([]string{root}, pattern...)...))
	if err != nil || len(found) == 0 {
		t.Fatal(pattern, found, err)
	}
	return found[0]
}

const anySent = "jobs/*/*/sent"

// oddContents are things an Owner's folder may hold that do Rolecall no harm. put adds them
// and returns what the backup cannot hold in full, by path. Everything else must come back.
var oddContents = map[string]struct {
	put func(t *testing.T, root string) (named []string)
	// refused are the releases whose Workspace does not open with this in it, as its database
	// has to be upgraded first. v0.11.2 did not open the older ones either, as tried with a
	// build of it, nor main before v0.12 the one of v0.11.
	refused []string
	// unheld is something Rolecall manages that cannot be copied in full. No Workspace opens
	// with it, though v0.12 may open some: V1 goes nowhere without a full backup of those.
	unheld bool
}{
	"nothing odd": {put: func(*testing.T, string) []string { return nil }},
	"an ad v0.12 fetched and kept": {put: func(t *testing.T, root string) []string {
		dir := filepath.Join(root, store.FetchedAdsDir)
		putText(t, filepath.Join(dir, ".gitignore"), "*\n")
		putText(t, filepath.Join(dir, "0123456789abcdef0123456789abcdef"), "{}")
		return nil
	}},
	"unreadable file among the parts": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, "cv", "private.txt"), "private")
		unreadable(t, filepath.Join(root, "cv", "private.txt"))
		return []string{"cv/private.txt"}
	}, unheld: true},
	"unreadable file of the Owner's": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, "extra.txt"), "private")
		unreadable(t, filepath.Join(root, "extra.txt"))
		return []string{"extra.txt"}
	}},
	"unreadable folder of the Owner's": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, "mine", "note.txt"), "private")
		unreadable(t, filepath.Join(root, "mine"))
		return []string{"mine"}
	}},
	"unreadable feedback": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, feedback), "- a note\n")
		unreadable(t, filepath.Join(root, feedback))
		return []string{feedback}
	}, unheld: true},
	"unreadable folder among the parts": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, "profile", "old", "a.md"), "private")
		unreadable(t, filepath.Join(root, "profile", "old"))
		return []string{"profile/old"}
	}, unheld: true},
	"unreadable file with a name like Rolecall's": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, ".Rolecall-later"), "private")
		unreadable(t, filepath.Join(root, ".Rolecall-later"))
		return []string{".Rolecall-later"}
	}, unheld: true},
	"link among the parts to a file that cannot be read": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, "extra.txt"), "private")
		link(t, "../extra.txt", filepath.Join(root, "cv", "linked.md"))
		unreadable(t, filepath.Join(root, "extra.txt"))
		return []string{"cv/linked.md"}
	}, unheld: true},
	"link among the parts to another folder": {put: func(t *testing.T, root string) []string {
		link(t, t.TempDir(), filepath.Join(root, "cv", "linked"))
		return []string{"cv/linked"}
	}, unheld: true},
	"links": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, "mine", "note.txt"), "note")
		link(t, "note.txt", filepath.Join(root, "mine", "inside"))
		link(t, "nowhere", filepath.Join(root, "mine", "dangling"))
		link(t, "loop", filepath.Join(root, "mine", "loop"))
		link(t, t.TempDir(), filepath.Join(root, "outside"))
		link(t, "../../elsewhere", filepath.Join(root, "mine", "outside too"))
		return []string{"mine/outside too", "outside"}
	}},
	"link for the feedback": {put: func(t *testing.T, root string) []string {
		away := filepath.Join(t.TempDir(), "notes.md")
		putText(t, away, "- a note\n")
		link(t, away, filepath.Join(root, feedback))
		return []string{feedback}
	}, unheld: true},
	"link among the parts": {put: func(t *testing.T, root string) []string {
		link(t, "general.md", filepath.Join(root, "cv", "linked.md"))
		return nil
	}, refused: []string{beforeV08}},
	"folders where Rolecall keeps files": {put: func(t *testing.T, root string) []string {
		for _, name := range []string{feedback, activity} {
			if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
				t.Fatal(err)
			}
			putText(t, filepath.Join(root, name, "a.txt"), "a")
		}
		return nil
	}},
	"files with names an earlier design used": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, database+".first-open"), "mine")
		putText(t, filepath.Join(root, "rolecall-backup-all.sha256"), "mine")
		return nil
	}},
	"folder with a name an earlier design used": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, database+".first-open", "a.txt"), "mine")
		return nil
	}},
	"file with the name of the list": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, backupList), "mine")
		putText(t, filepath.Join(root, backupList+".yours"), "mine too")
		return nil
	}},
	"folder with the name of the list": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, backupList, "deep", "a.txt"), "mine")
		return nil
	}},
	"text in the lock": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, ".rolecall-lock"), "mine")
		return nil
	}},
	"extra files and folders": {put: func(t *testing.T, root string) []string {
		putText(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
		putText(t, filepath.Join(root, "cv", "extra.txt"), "extra")
		putText(t, filepath.Join(root, "old backup", backupSeal), "Rolecall backup v1\n")
		odd := "tab\tline\nquote\" é"
		if runtime.GOOS == "windows" {
			odd = "é 'quote' %20 #1" // which allows none of the first three in a name
		}
		putText(t, filepath.Join(root, odd), "odd name")
		if err := os.MkdirAll(filepath.Join(root, "empty", "folder"), 0o700); err != nil {
			t.Fatal(err)
		}
		putText(t, filepath.Join(firstMatch(t, root, anySent), "extra.txt"), "extra")
		return nil
	}},
	"name that is not UTF-8": {put: func(t *testing.T, root string) []string {
		if err := os.WriteFile(filepath.Join(root, "caf\xe9.txt"), []byte("old encoding"), 0o600); err != nil {
			t.Skip("this system has no such names:", err)
		}
		return nil
	}},
	// An upgrade needs records that check out.
	"hand-edited sent file": {put: func(t *testing.T, root string) []string {
		putText(t, firstMatch(t, root, anySent, "resume.md"), handEdited)
		return nil
	}, refused: upgraded},
	"missing sent file": {put: func(t *testing.T, root string) []string {
		if err := os.Remove(firstMatch(t, root, anySent, "resume.md")); err != nil {
			t.Fatal(err)
		}
		return nil
	}, refused: upgraded},
	"unreadable sent file": {put: func(t *testing.T, root string) []string {
		sent := firstMatch(t, root, anySent, "resume.md")
		unreadable(t, sent)
		rel, err := filepath.Rel(root, sent)
		if err != nil {
			t.Fatal(err)
		}
		return []string{filepath.ToSlash(rel)}
	}, unheld: true},
}

// upgraded are the releases whose database this one upgrades.
var upgraded = oldReleases[1:]

func TestOddContentsOpenAsInTheLastReleaseWithABackupOfEverything(t *testing.T) {
	for _, release := range append(slices.Clone(oldReleases), lastRelease) {
		plain := applications(t, copyOf(t, release))
		for _, name := range slices.Sorted(maps.Keys(oddContents)) {
			odd := oddContents[name]
			t.Run(release+"/"+name, func(t *testing.T) {
				t.Parallel()
				root := copyOf(t, release)
				named := odd.put(t, root)
				before := contents(t, root)
				s, err := store.OpenWorkspace(root)
				if refused := odd.unheld || slices.Contains(odd.refused, release); refused != (err != nil) {
					t.Fatalf("refused = %v, want %v: %v", err != nil, refused, err)
				}
				if err != nil {
					if changed := missing(before, contents(t, root)); len(changed) > 0 {
						t.Errorf("refused, and changed %q", changed)
					}
					if odd.unheld {
						requireRefusal(t, root, err, named)
					}
					return
				}
				told := s.FirstOpenBackup()
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				if changed := missing(before, contents(t, root)); len(changed) > 0 {
					t.Errorf("opening changed %q", changed)
				}

				backup := onlyBackup(t, root)
				if filepath.Base(told.Backup) != filepath.Base(backup) || told.Gone {
					t.Errorf("told %+v, want %s", told, backup)
				}
				if got := paths(told.NotHeld); !slices.Equal(got, named) {
					t.Errorf("told that the backup lacks %q, want %q", got, named)
				}
				list := listOf(t, backup)
				for path := range before {
					if !strings.Contains(list, "\t"+strconv.Quote(filepath.ToSlash(path))+"\t") {
						t.Errorf("the list does not name %q", path)
					}
				}

				restored := filepath.Join(t.TempDir(), "restored")
				report, err := store.RestoreBackupReport(backup, restored)
				if err != nil {
					t.Fatal(err)
				}
				if got := paths(report.NotHeld); !slices.Equal(got, named) || len(report.Unlisted) > 0 {
					t.Errorf("restore reports %+v, want %q", report, named)
				}
				for _, path := range named {
					if !strings.Contains(report.Note(), path) {
						t.Errorf("%q does not name %s", report.Note(), path)
					}
				}
				for _, path := range missing(before, contents(t, restored)) {
					if !slices.ContainsFunc(named, func(n string) bool {
						return n == filepath.ToSlash(path)
					}) {
						t.Errorf("%q did not come back, and no one was told", path)
					}
				}
				if extra := unasked(contents(t, restored), before); len(extra) > 0 {
					t.Errorf("restored what was not there: %q", extra)
				}
				if got := applications(t, restored); !slices.Equal(got, plain) {
					t.Errorf("restored Applications = %q, want %q", got, plain)
				}
			})
		}
	}
}

// requireRefusal checks that err says which file stops the first open, that nothing was
// changed, and what to do, and that no backup passes for one.
func requireRefusal(t *testing.T, root string, err error, named []string) {
	t.Helper()
	for _, want := range append(slices.Clone(named), "back up", "Nothing was changed", "retry opening") {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q does not say %q", err, want)
		}
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}

func paths(lacks []store.NotHeld) []string {
	var found []string
	for _, l := range lacks {
		if l.Why == "" {
			found = append(found, "no reason for")
		}
		found = append(found, l.Path)
	}
	return found
}

// changeDatabase runs statements on root's database, not through Rolecall.
func changeDatabase(t *testing.T, root string, statements ...string) error {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, database))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

// A database that SQLite cannot copy, but that opens, is kept as it is. Here a page of one
// table is overwritten.
func TestADamagedDatabaseThatOpensIsBackedUpAsItIs(t *testing.T) {
	root := copyOf(t, lastRelease)
	path := filepath.Join(root, database)
	if err := changeDatabase(t, root, "PRAGMA journal_mode=DELETE", "VACUUM", "CREATE TABLE damaged(name TEXT)", "INSERT INTO damaged VALUES('one')"); err != nil {
		t.Fatal(err)
	}
	// With no page free, a new table's one page is the file's last.
	b := []byte(fileText(t, path))
	const page = 512 // the smallest a page is
	for i := len(b) - page; i < len(b); i++ {
		b[i] = 0xFF
	}
	pageSize := int(b[16])<<8 | int(b[17])
	for i := len(b) - pageSize; i < len(b)-pageSize+page; i++ {
		b[i] = 0xFF
	}
	putText(t, path, string(b))
	if err := changeDatabase(t, root, "VACUUM INTO '"+filepath.Join(t.TempDir(), "copy")+"'"); err == nil {
		t.Fatal("SQLite copies it all the same")
	}
	was, plain := fileText(t, filepath.Join(root, database)), applications(t, copyOf(t, lastRelease))
	if told := openAndClose(t, root).FirstOpenBackup(); !slices.Equal(told.Differs, []string{database}) {
		t.Errorf("told %+v", told)
	}
	backup, restored := onlyBackup(t, root), filepath.Join(t.TempDir(), "restored")
	if fileText(t, filepath.Join(backup, database)) != was {
		t.Error("the backup's database is not as it was found")
	}
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	if got := applications(t, restored); !slices.Equal(got, plain) {
		t.Errorf("restored Applications = %q, want %q", got, plain)
	}
}

// A database that cannot be written cannot be upgraded, so it is refused as it was. Each try
// finds the backup of the one before rather than save another.
func TestADatabaseThatCannotBeWrittenIsRefusedWithOneBackup(t *testing.T) {
	root := copyOf(t, lastRelease)
	path := filepath.Join(root, database)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
		_ = f.Close()
		t.Skip("this user can write it all the same")
	}
	for range 3 {
		before := contents(t, root)
		if s, err := store.OpenWorkspace(root); err == nil {
			_ = s.Close()
			t.Fatal("upgraded a database that cannot be written")
		}
		if changed := missing(before, contents(t, root)); len(changed) > 0 {
			t.Errorf("refused, and changed %q", changed)
		}
		onlyBackup(t, root)
	}
}

// v1Opened is a copy of the v0.12 fixture that this Rolecall has opened, and its backup.
func v1Opened(t *testing.T) (root, backup string) {
	t.Helper()
	root = copyOf(t, lastRelease)
	if err := openAndClose(t, root).Close(); err != nil {
		t.Fatal(err)
	}
	return root, onlyBackup(t, root)
}

// Only the records themselves say that this Rolecall opened them. Files that a copy, sync or
// restore brings along do not.
func TestFilesFromAnOpenedWorkspaceDoNotStandInForABackup(t *testing.T) {
	opened, _ := v1Opened(t)
	for name, mix := range map[string]func(t *testing.T) string{
		"its files copied over a v0.12 Workspace": func(t *testing.T) string {
			root := copyOf(t, lastRelease)
			for path, is := range contents(t, opened) {
				if text, isFile := strings.CutPrefix(is, "file "); isFile {
					putText(t, filepath.Join(root, path), text)
				}
			}
			return root
		},
		"its database replaced by one from v0.12": func(t *testing.T) string {
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.CopyFS(root, os.DirFS(opened)); err != nil {
				t.Fatal(err)
			}
			putText(t, filepath.Join(root, database), fileText(t, filepath.Join(copyOf(t, lastRelease), database)))
			return root
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := mix(t)
			told := openAndClose(t, root).FirstOpenBackup()
			if backup := onlyBackup(t, root); filepath.Base(told.Backup) != filepath.Base(backup) || told.Gone {
				t.Errorf("told %+v, want %s", told, backup)
			}
		})
	}
}

// A copy of a Workspace this Rolecall has opened needs no second first backup. The notice
// does not say that the first is still there when it is not.
func TestACopyOfAnOpenedWorkspaceSaysWhetherTheBackupIsThere(t *testing.T) {
	opened, backup := v1Opened(t)
	root := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.CopyFS(root, os.DirFS(opened)); err != nil {
		t.Fatal(err)
	}
	if told := openAndClose(t, root).FirstOpenBackup(); told.Gone || filepath.Base(told.Backup) != filepath.Base(backup) {
		t.Errorf("told %+v, want %s", told, backup)
	}
	if err := os.Rename(backup, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if told := openAndClose(t, root).FirstOpenBackup(); !told.Gone {
		t.Errorf("told %+v, but the backup is gone", told)
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}

// The setting this Rolecall tells the Owner by is no setting of theirs, and one of that name
// neither stops an import nor stands in for a backup.
func TestASettingWithTheNameOfTheRecordStandsForNothingAndStays(t *testing.T) {
	const imitation = `{"backup":"/nowhere","seen":true}`
	owners := func(root string) (value string) {
		db, err := sql.Open("sqlite", filepath.Join(root, database))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if err := db.QueryRow("SELECT value FROM preferences WHERE name='first_open_backup'").Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := copyOf(t, beforeV08)
	settings := filepath.Join(before, "workspace.json")
	putText(t, settings, strings.Replace(fileText(t, settings), "{", `{"first_open_backup":`+imitation+`,`, 1))
	current := copyOf(t, lastRelease)
	if err := changeDatabase(t, current, "INSERT INTO preferences VALUES('first_open_backup','"+imitation+"')"); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{before, current} {
		told := openAndClose(t, root).FirstOpenBackup()
		if backup := onlyBackup(t, root); filepath.Base(told.Backup) != filepath.Base(backup) || told.Seen {
			t.Errorf("told %+v, want %s", told, backup)
		}
		s, err := store.OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(s.DismissFirstOpenBackup(), s.Close()); err != nil {
			t.Fatal(err)
		}
		if told := openAndClose(t, root).FirstOpenBackup(); !told.Seen || told.Backup == "/nowhere" {
			t.Errorf("after dismissing = %+v", told)
		}
		if got := owners(root); got != imitation {
			t.Errorf("the Owner's setting = %s, want %s", got, imitation)
		}
	}
}

// restoreOf restores backup to a new folder.
func restoreOf(t *testing.T, backup string) (store.RestoreReport, error) {
	t.Helper()
	return store.RestoreBackupReport(backup, filepath.Join(t.TempDir(), "restored"))
}

func TestARestoreIsNeverSaidToBeCompleteWhenItIsNot(t *testing.T) {
	saved := func(t *testing.T) string {
		t.Helper()
		root := copyOf(t, lastRelease)
		putText(t, filepath.Join(root, "extra.txt"), "extra")
		openAndClose(t, root)
		return onlyBackup(t, root)
	}
	for name, damage := range map[string]func(t *testing.T, backup string){
		backupList: func(t *testing.T, backup string) {
			if err := os.Remove(filepath.Join(backup, backupList)); err != nil {
				t.Fatal(err)
			}
		},
		"extra.txt": func(t *testing.T, backup string) {
			if err := os.Remove(filepath.Join(backup, "extra.txt")); err != nil {
				t.Fatal(err)
			}
		},
		// A line taken out of the list, with the file it names.
		backupList + " is damaged": func(t *testing.T, backup string) {
			var kept []string
			for line := range strings.Lines(listOf(t, backup)) {
				if !strings.Contains(line, "extra.txt") {
					kept = append(kept, line)
				}
			}
			putText(t, filepath.Join(backup, backupList), strings.Join(kept, ""))
		},
	} {
		t.Run(name, func(t *testing.T) {
			backup := saved(t)
			damage(t, backup)
			if _, err := restoreOf(t, backup); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("err = %v, want one that names %s", err, name)
			}
		})
	}
	t.Run("a file put in the backup since", func(t *testing.T) {
		backup := saved(t)
		putText(t, filepath.Join(backup, "cv", "later.txt"), "later")
		report, err := restoreOf(t, backup)
		if err != nil || !strings.Contains(report.Note(), "cv/later.txt") {
			t.Errorf("note = %q, %v", report.Note(), err)
		}
	})
}

// A retry uses the copy an earlier try saved only while it holds everything as it is now.
func TestARetriedImportCopiesAgainWhenAnyFileChanged(t *testing.T) {
	root := copyOf(t, beforeV08)
	putText(t, firstMatch(t, root, "jobs/*/*/meta.yml"), "title: [broken\n")
	for i, note := range []string{"- one\n", "- one\n- two\n", "- one\n- two\n"} {
		putText(t, filepath.Join(root, feedback), note)
		if s, err := store.OpenWorkspace(root); err == nil {
			_ = s.Close()
			t.Fatal("imported a broken record")
		}
		backups := testenv.BackupsBeside(t, root)
		if want := min(i+1, 2); len(backups) != want {
			t.Fatalf("try %d: backups = %v, want %d", i+1, backups, want)
		}
		if got := fileText(t, filepath.Join(backups[len(backups)-1], feedback)); got != note {
			t.Errorf("try %d: the backup holds %q, want %q", i+1, got, note)
		}
	}
}

// A file that another program never stops writing does not keep the Owner out.
func TestAFileThatKeepsChangingDoesNotStopTheOpen(t *testing.T) {
	// On a busy machine the writer may stand still while the file is read, and then the backup rightly
	// holds it.
	for range 10 {
		s, root := openedWhileWritten(t)
		named := paths(s.FirstOpenBackup().NotHeld)
		if _, err := restoreOf(t, onlyBackup(t, root)); err != nil {
			t.Fatal(err)
		}
		if slices.Equal(named, []string{"busy.log"}) {
			return
		}
		if len(named) != 0 {
			t.Fatalf("told that the backup lacks %q", named)
		}
	}
	t.Error("the file never changed while it was read, so nothing was shown")
}

// openedWhileWritten is a Workspace after its first open, during which busy.log was written to
// without a stop.
func openedWhileWritten(t *testing.T) (*store.Store, string) {
	t.Helper()
	root := copyOf(t, lastRelease)
	busy := filepath.Join(root, "busy.log")
	putText(t, busy, "0")
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		f, err := os.OpenFile(busy, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = f.Close() }()
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = f.WriteString("0")
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	return openAndClose(t, root), root
}

func TestAWorkspaceWithAVeryLongNameIsBackedUp(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, strings.Repeat("é", 120))
	if err := os.CopyFS(root, os.DirFS(filepath.Join(firstOpenFixtures, lastRelease))); err != nil {
		t.Skip("this system has no names that long:", err)
	}
	openAndClose(t, root)
	if found, err := filepath.Glob(filepath.Join(parent, "*-backup-v*")); err != nil || len(found) != 1 {
		t.Errorf("backups = %q, %v", found, err)
	}
}
