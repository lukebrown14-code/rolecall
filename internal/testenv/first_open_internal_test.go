package testenv

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
)

// Track ids differ between two imports, and the comparison must still see an Application
// that lands under another Track.
func TestImportedRecordsCompareTracksByName(t *testing.T) {
	fixtures := filepath.Join("..", "..", "fixtures")
	want, err := importedRecords(BeforeDatabaseWorkspace(t, fixtures))
	if err != nil {
		t.Fatal(err)
	}
	root := BeforeDatabaseWorkspace(t, fixtures)
	got, err := importedRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatal("two imports of the same Workspace differ")
	}
	db, err := sql.Open("sqlite", filepath.Join(root, databaseFile))
	if err != nil {
		t.Fatal(err)
	}
	res, err := db.Exec(`UPDATE applications SET track_id=(SELECT id FROM tracks WHERE name='Platform')
 WHERE id=(SELECT a.id FROM applications a JOIN tracks t ON t.id=a.track_id WHERE t.name='SWE' LIMIT 1)`)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("moved %d Applications: %v", n, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	moved, err := importedRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(moved, want) {
		t.Error("an Application under another Track compares the same")
	}
}
