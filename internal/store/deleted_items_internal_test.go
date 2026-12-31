package store

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Project the table back to the three columns shipped through version 3.
const oldSkipShape = `ALTER TABLE skipped_ads RENAME TO detailed_skips;` + discoverySchema + `
INSERT INTO skipped_ads SELECT track_id,ad_key,reason FROM detailed_skips;
DROP TABLE detailed_skips;`

var version2 = append(slices.Clone(newFormTables), oldSkipShape, "DROP TABLE deleted_items", "PRAGMA user_version=2")

// populated is the example Workspace with something in the tables and folders a Track,
// role family, CV and attached file live in, closed, and its root.
func populated(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS("../../examples/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	forgetSetupBackups(t, root)
	apps, err := s.Scan()
	if err != nil || len(apps) == 0 {
		t.Fatalf("Scan = %d, %v", len(apps), err)
	}
	upload, err := ReadUpload("Mine.pdf", strings.NewReader("mine"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.Attached(CVSlot())
	if err != nil {
		t.Fatal(err)
	}
	_, _, attach := s.Attach(CVSlot(), upload, held.Version())
	_, skip := s.DiscoverySkip(SkippedAd{Track: "SWE", URL: "https://example.test/jobs/1", Company: "Fern", Title: "Engineer", Reason: "too junior"}, "An ad.")
	_, write := s.WriteCV("second", []byte("# Alex Quinn\n"), false)
	if err := errors.Join(attach, skip, write,
		s.SetTrackPaused("SWE", true),
		s.SaveTrackPositioning("SWE", TrackPositioning{Emphasis: "Reliability"}),
		s.SaveTargetRole(TargetRole{ID: "sre", Track: "SWE", Category: "Operations", Priority: "primary",
			Titles: []string{"Site Reliability Engineer"}, SearchTerms: []string{"SRE"}, Evidence: "On call", Gaps: "None"}),
		s.WriteDocument(apps[0].Folder, resumeFile, []byte("# Alex Quinn\n\nRevised.\n")),
	); err != nil {
		t.Fatal(err)
	}
	return root
}

// databaseContents is every table's definition and rows, in a stable order.
func databaseContents(t *testing.T, root string) map[string]string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, databaseName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	out := map[string]string{}
	rows, err := db.Query("SELECT type, name, coalesce(sql,'') FROM sqlite_schema")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var kind, name, text string
		if err := rows.Scan(&kind, &name, &text); err != nil {
			t.Fatal(err)
		}
		out[kind+" "+name] = text
		if kind == "table" {
			tables = append(tables, name)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		rows, err := db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for rows.Next() {
			values := make([]any, len(columns))
			into := make([]any, len(columns))
			for i := range values {
				into[i] = &values[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%#v", values))
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
		slices.Sort(lines)
		out["rows of "+table] = strings.Join(lines, "\n")
	}
	return out
}

// The step that adds deleted_items changes nothing that was there, and runs only once a
// backup of the database as it was has been saved.
func TestAddingDeletedItemsChangesNothingElse(t *testing.T) {
	t.Parallel()
	root := populated(t)
	execAll(t, root, version2...)
	rows, files := databaseContents(t, root), ownerFiles(t, root)
	for _, table := range []string{"applications", "tracks", "paused_tracks", "track_positioning", "skipped_ads", "target_roles", "document_versions", "profile_versions"} {
		if rows["rows of "+table] == "" {
			t.Fatalf("%s is empty, so this test shows nothing about it", table)
		}
	}

	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v := versionOf(t, root); v != schemaVersion {
		t.Fatalf("version = %d, want %d", v, schemaVersion)
	}
	execAll(t, root, append(slices.Clone(newFormTables), oldSkipShape)...)
	after := databaseContents(t, root)
	if after["rows of deleted_items"] != "" || after["table deleted_items"] == "" {
		t.Errorf("deleted_items = %q %q, want an empty table", after["table deleted_items"], after["rows of deleted_items"])
	}
	delete(after, "table deleted_items")
	delete(after, "rows of deleted_items")
	if !maps.Equal(rows, after) {
		for name := range maps.Keys(rows) {
			if rows[name] != after[name] {
				t.Errorf("upgrade changed %s", name)
			}
		}
		t.Errorf("tables: %d before, %d after", len(rows), len(after))
	}
	if now := ownerFiles(t, root); !maps.Equal(files, now) {
		t.Errorf("upgrade changed the files: %d before, %d after", len(files), len(now))
	}

	backups := backupsOf(t, root)
	if len(backups) != 1 || !strings.Contains(backups[0], "-backup-v2-") {
		t.Fatalf("backups = %v, want one of version 2", backups)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := RestoreBackup(backups[0], restored); err != nil {
		t.Fatal(err)
	}
	if v := versionOf(t, restored); v != 2 {
		t.Errorf("restored version = %d, want 2", v)
	}
	if got := databaseContents(t, restored); !maps.Equal(rows, got) {
		t.Errorf("the backup does not hold the database as it was: %d tables before, %d restored", len(rows), len(got))
	}
	got := ownerFiles(t, restored)
	for file, sum := range files {
		if got[file] != sum {
			t.Errorf("the backup lost or changed %s", file)
		}
	}
}

// DeleteTrack keeps the rows of these tables. One that refers to tracks and is not here
// would be deleted with a Track and not restored.
func TestEveryTableOfATrackIsKept(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	db, err := workspaceDB(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT m.name FROM sqlite_schema m, pragma_foreign_key_list(m.name) f
 WHERE m.type='table' AND f."table"='tracks' ORDER BY m.name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	// applications holds a Track in place; the rest are in trackSnapshot.
	want := []string{"applications", "discovery_thresholds", "paused_tracks", "search_preferences", "skipped_ads", "target_roles", "track_positioning"}
	if err := rows.Err(); err != nil || !slices.Equal(tables, want) {
		t.Errorf("tables that refer to tracks = %v %v, want %v", tables, err, want)
	}
}

// keepsFiles fails every removal, as a disk that has gone read-only would.
type keepsFiles struct{ osFiles }

func (keepsFiles) Remove(string) error { return os.ErrPermission }

// A CV is kept before it is removed. A removal that fails leaves the file, and the copy
// does no harm.
func TestAFailedCVRemovalLosesNothing(t *testing.T) {
	t.Parallel()
	root := populated(t)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	path := filepath.Join(root, "cv", "second.md")
	text := []byte("# Alex Quinn\n")
	s.files = keepsFiles{}
	if _, err := s.DeleteCV("second", revisionOf(text)); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("delete = %v, want the removal's error", err)
	}
	s.files = nil
	if now, err := os.ReadFile(path); err != nil || string(now) != string(text) {
		t.Fatalf("CV = %q %v, want it as it was", now, err)
	}
	items, err := s.DeletedItems()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %v %v", items, err)
	}
	if _, err := s.RestoreDeleted(items[0].ID, string(revisionOf(text))); err != nil {
		t.Fatalf("restoring what is still there: %v", err)
	}
}

// Without a copy nothing is removed.
func TestNothingIsRemovedWithoutACopy(t *testing.T) {
	t.Parallel()
	root := populated(t)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.SetTracks(append(must(s.Tracks())(t), "Design")); err != nil {
		t.Fatal(err)
	}
	track := must(s.TrackRevision("Design"))(t)
	role := must(s.TargetRoles())(t)
	held := must(s.Attached(CVSlot()))(t)
	execAll(t, root, "DROP TABLE deleted_items")
	files, rows := ownerFiles(t, root), databaseContents(t, root)

	text := must(os.ReadFile(filepath.Join(root, "cv", "second.md")))(t)
	i := slices.IndexFunc(role, func(r TargetRole) bool { return r.ID == "sre" })
	_, trackErr := s.DeleteTrack("Design", track)
	_, roleErr := s.DeleteTargetRole("sre", role[i].Revision)
	_, cvErr := s.DeleteCV("second", revisionOf(text))
	_, removeErr := s.RemoveCVFile(held.Version())
	_, _, attachErr := s.AttachCVFile(must(ReadUpload("New.pdf", strings.NewReader("new")))(t), held.Version())
	_, writeErr := s.KeepingPrevious(nil).WriteCV("second", []byte("# Changed\n"), true)
	for name, err := range map[string]error{"Track": trackErr, "role": roleErr, "CV": cvErr, "remove": removeErr, "replace": attachErr, "write_cv": writeErr} {
		if err == nil {
			t.Errorf("%s was carried out with nowhere to keep a copy", name)
		}
	}
	if !maps.Equal(files, ownerFiles(t, root)) || !maps.Equal(rows, databaseContents(t, root)) {
		t.Error("something changed")
	}
}

// A CV whose built files cannot go back is not restored by halves.
func TestACVIsNotRestoredWithoutItsBuiltFiles(t *testing.T) {
	t.Parallel()
	root := populated(t)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	path, out := filepath.Join(root, "cv", "second.md"), filepath.Join(root, "cv", "out", "second")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "second.pdf"), []byte("%PDF-1.7"), 0o600); err != nil {
		t.Fatal(err)
	}
	item := must(s.DeleteCV("second", revisionOf(must(os.ReadFile(path))(t))))(t)
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, out); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreDeleted(item, ""); err == nil {
		t.Fatal("restored through a link")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("CV text = %v, want none after a refused restore", err)
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreDeleted(item, ""); err != nil {
		t.Fatal(err)
	}
	if data := must(os.ReadFile(filepath.Join(out, "second.pdf")))(t); string(data) != "%PDF-1.7" {
		t.Errorf("PDF = %q", data)
	}
}

func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}
