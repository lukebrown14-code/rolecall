// Package upgrade finds what an upgrade lost or changed in a Workspace (#524). It reads the
// Workspace the old release left without help from the code that upgrades it: rows by SQL
// that names no column, files by their bytes and, for a Workspace from before the database,
// records by a reader of its own.
//
// Three comparisons make it:
//
//   - records: every row and column of every table, for a Workspace that had a database;
//   - files: every file and folder, byte for byte;
//   - facts: every value an Owner typed, as this build reads and shows it.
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
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	databaseName = "rolecall.sqlite"
	lockName     = ".rolecall-lock"
)

// Original is a Workspace as an old release left it, read before anything opened it.
type Original struct {
	// files are the contents of every file by slash path, and folders end with a slash.
	files map[string]string
	// version and rows are its database's, or zero and nil for a Workspace without one.
	version int
	rows    map[string]map[string]row
	facts   facts
}

// HasDatabase reports whether the old release kept a database.
func (o Original) HasDatabase() bool { return o.rows != nil }

// Read reads the Workspace at root, which must not have been opened by this build. It only
// reads.
func Read(t testing.TB, root string) Original {
	t.Helper()
	files, err := readFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	original := Original{files: files}
	if _, ok := files[databaseName]; ok {
		delete(original.files, databaseName)
		if original.version, original.rows, err = readRows(root); err != nil {
			t.Fatal(err)
		}
		original.facts, err = databaseFacts(root)
	} else {
		original.facts, err = fileFacts(root)
	}
	if err != nil {
		t.Fatal(err)
	}
	return original
}

// Differences is everything of original that the Workspace at root, which this build has
// opened and closed, lost or changed. None means nothing was.
func Differences(original Original, root string) []string {
	var found []string
	found = append(found, fileDifferences(original, root)...)
	if original.HasDatabase() {
		found = append(found, rowDifferences(original, root)...)
	}
	return append(found, factDifferences(original, root)...)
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
		if rel == lockName || strings.HasPrefix(path.Base(rel), databaseName+"-") {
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
	// A file added beside the Owner's can change what is shown, so only what Intended names
	// may appear.
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if _, ok := original.files[name]; !ok && name != databaseName && !addedOnPurpose(original, name) {
			found = append(found, "file "+name+": added")
		}
	}
	return found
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
