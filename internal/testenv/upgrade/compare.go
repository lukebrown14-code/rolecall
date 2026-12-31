// Package upgrade finds what an upgrade lost or changed in a Workspace (#524). It reads the
// Workspace the old release left without help from the code that upgrades it: rows by SQL
// that names no column, files by their bytes and, for a Workspace from before the database,
// records by a reader of its own.
//
// Four comparisons make it:
//
//   - records: every row and column of every table, for a Workspace that had a database;
//   - files: every file and folder, byte for byte;
//   - facts: every value an Owner typed, as this build reads and shows it, through each
//     function that reads it;
//   - metadata: the meta.yml text that ReadBuildFile and ReadEditFiles rebuild for each
//     Application, read back as a meta.yml says;
//   - acts: on a disposable copy, each deleted item is restored, each pending submission
//     carried to its end, and each Application edited and its edit undone.
//
// An upgrade that changes something on purpose is named in Intended, with why. Nothing is
// loosened any other way.
package upgrade

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	databaseName = "rolecall.sqlite"
	lockName     = ".rolecall-lock"
)

// sideFiles are SQLite's own, beside the database at the top of the Workspace.
var sideFiles = []string{databaseName + "-wal", databaseName + "-shm", databaseName + "-journal"}

// Original is a Workspace as an old release left it, read before anything opened it.
type Original struct {
	// files are the contents of every file by slash path, and folders end with a slash.
	files map[string]string
	// version and rows are its database's, or zero and nil for a Workspace without one.
	version int
	rows    map[string]map[string]row
	facts   facts
	// written are the columns each meta.yml gives a value for, by Application folder, for a
	// Workspace without a database.
	written map[string][]string
	// draftNewer are the attached files, as "<folder>/<document>", whose draft is newer.
	draftNewer map[string]bool
	// deleted and submissions are what a disposable copy is made to restore and send.
	deleted     []deleted
	submissions []submission
}

// Upgrade is what the caller saw of the upgrade: where the backup it restores is, and when
// the upgrade ran.
type Upgrade struct {
	Backup       string
	Began, Ended time.Time
}

// HasDatabase reports whether the old release kept a database.
func (o Original) HasDatabase() bool { return o.rows != nil }

// Read reads the Workspace at root, which must not have been opened by this build. It only
// reads.
func Read(t testing.TB, root string) Original {
	t.Helper()
	original, err := read(root)
	if err != nil {
		t.Fatal(err)
	}
	return original
}

// Unreadable is why the Workspace at root cannot be compared, or nil: it holds something the
// reader does not know.
func Unreadable(root string) error {
	_, err := read(root)
	return err
}

func read(root string) (Original, error) {
	files, err := readFiles(root)
	if err != nil {
		return Original{}, err
	}
	original := Original{files: files}
	r := &reader{root: root, facts: facts{}, written: map[string][]string{}, draftNewer: map[string]bool{}}
	if _, ok := files[databaseName]; ok {
		delete(original.files, databaseName)
		if original.version, original.rows, err = readRows(root); err != nil {
			return Original{}, err
		}
		r.version = original.version
		err = r.database()
	} else {
		r.fromFiles()
		err = r.err
	}
	if err != nil {
		return Original{}, err
	}
	r.statuses()
	original.facts, original.written, original.draftNewer = r.facts, r.written, r.draftNewer
	original.deleted, original.submissions = r.deleted, r.submissions
	for i, s := range original.submissions {
		prefix := s.folder + "/.submission-" + s.attempt + "/out/"
		original.submissions[i].files = map[string]string{}
		for name, content := range files {
			if file, ok := strings.CutPrefix(name, prefix); ok && file != "" {
				original.submissions[i].files["sent/out/"+file] = content
			}
		}
	}
	return original, nil
}

// Differences is everything of original that the Workspace at root, which this build has
// opened and closed, lost or changed. None means nothing was.
func Differences(original Original, root string, upgrade Upgrade) []string {
	var found []string
	found = append(found, fileDifferences(original, root)...)
	if original.HasDatabase() {
		found = append(found, rowDifferences(original, root)...)
	} else {
		found = append(found, importedRows(original, root)...)
	}
	found = append(found, noticeProblems(original, root, upgrade.Backup)...)
	found = append(found, metadataDifferences(original, root)...)
	found = append(found, factDifferences(original, root, upgrade)...)
	found = append(found, readerDifferences(original, root, upgrade.Backup)...)
	return append(found, actedDifferences(original, root)...)
}

// readFiles is every file and folder under root but the lock, which is empty, and SQLite's
// side files, whose records readRows reads through the database.
func readFiles(root string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == root {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == lockName || slices.Contains(sideFiles, rel) {
			return nil
		}
		switch {
		case entry.IsDir():
			files[rel+"/"] = ""
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(name)
			files[rel] = "link to " + target
			return err
		default:
			data, err := os.ReadFile(name)
			files[rel] = fmt.Sprintf("%x", sha256.Sum256(data))
			return err
		}
		return nil
	})
	return files, err
}

func fileDifferences(original Original, root string) []string {
	now, err := readFiles(root)
	if err != nil {
		return []string{"files: " + err.Error()}
	}
	var found []string
	for _, name := range slices.Sorted(maps.Keys(original.files)) {
		if got, ok := now[name]; !ok {
			found = append(found, "file "+name+": removed")
		} else if got != original.files[name] {
			found = append(found, "file "+name+": changed")
		}
	}
	return append(found, addedFiles(original, now)...)
}

// AfterRestore is original as a backup's restore gives it back: the same, but that a
// guardrail the Owner had set to allow asks again (Intended).
func (o Original) AfterRestore() Original {
	o.facts = maps.Clone(o.facts)
	for name, value := range o.facts {
		if kind(name) == "guardrail" && value == "allow" {
			o.facts[name] = "ask"
		}
	}
	if was, ok := o.rows["preferences"][guardrailRow]; ok {
		preferences := maps.Clone(o.rows["preferences"])
		asks := maps.Clone(was)
		asks["value"] = strings.ReplaceAll(was["value"], `\"allow\"`, `\"ask\"`)
		preferences[guardrailRow] = asks
		o.rows = maps.Clone(o.rows)
		o.rows["preferences"] = preferences
	}
	return o
}

// Renamed is o with each file renames names (old slash path to new) moved to its new name, as a
// restore on a system that cannot keep a name gives it another.
func (o Original) Renamed(renames map[string]string) Original {
	files := make(map[string]string, len(o.files))
	for name, sum := range o.files {
		if to, ok := renames[name]; ok {
			name = to
		}
		files[name] = sum
	}
	o.files = files
	return o
}

const guardrailRow = `name="ai_guardrails"`

// Unopened is what differs between original and a copy of it that nothing has opened, such
// as a restored backup. No upgrade has run, so nothing may differ at all.
func Unopened(t testing.TB, original Original, root string) []string {
	t.Helper()
	now := Read(t, root)
	found := differs("file", original.files, now.files)
	if now.version != original.version {
		found = append(found, fmt.Sprintf("records: schema version %d, was %d", now.version, original.version))
	}
	for _, name := range slices.Sorted(maps.Keys(merged2(original.rows, now.rows))) {
		was, got := original.rows[name], now.rows[name]
		for _, id := range slices.Sorted(maps.Keys(merged2(was, got))) {
			if !maps.Equal(was[id], got[id]) {
				found = append(found, fmt.Sprintf("table %s [%s]: not the same row", name, id))
			}
		}
	}
	return append(found, differs("V1 fact", original.facts, now.facts)...)
}

func merged2[V any](a, b map[string]V) map[string]V {
	all := maps.Clone(a)
	if all == nil {
		all = map[string]V{}
	}
	maps.Copy(all, b)
	return all
}

func differs(what string, was, got map[string]string) []string {
	var found []string
	for _, name := range slices.Sorted(maps.Keys(merged2(was, got))) {
		a, had := was[name]
		b, has := got[name]
		if a != b || had != has {
			found = append(found, what+" "+name+": not the same")
		}
	}
	return found
}
