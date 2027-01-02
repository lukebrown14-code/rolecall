package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestPipelineUpgrade(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	legacy := strings.NewReplacer("'Shortlisted',", "", "'Accepted',", "").Replace(strings.TrimSuffix(applicationSchema, offerSchema))
	if _, err = db.Exec(legacy); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO tracks(id,name,position) VALUES(1,'SWE',0); INSERT INTO applications(id,folder,track_id,title,company) VALUES(1,'jobs/a',1,'Engineer','A'); INSERT INTO status_history VALUES(1,1,'Draft','2025-01-01',0)"); err != nil {
		t.Fatal(err)
	}
	s, err := openFolder(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.db = db
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.upgradeApplicationTx(tx); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO status_history VALUES(1,2,'Shortlisted','2026-01-01',0)"); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = db.QueryRow("SELECT status FROM status_history WHERE seq=1").Scan(&status); err != nil || status != "Draft" {
		t.Fatalf("history %q: %v", status, err)
	}
	if _, err = db.Exec("UPDATE status_history SET status='Accepted'"); err == nil {
		t.Fatal("history mutable")
	}
}
