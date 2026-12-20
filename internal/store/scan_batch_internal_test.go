package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// AUD-010: Scan reads every record in a fixed number of queries and gives, for each
// folder, what ScanFolder gives on its own.

// countingDriver counts the statements a database/sql handle prepares or runs. Its Conn
// offers only Prepare, so database/sql sends every query and exec through it.
type countingDriver struct {
	inner driver.Driver
	count *atomic.Int64
}

func (d countingDriver) Open(name string) (driver.Conn, error) {
	c, err := d.inner.Open(name)
	if err != nil {
		return nil, err
	}
	return countingConn{c, d.count}, nil
}

type countingConn struct {
	driver.Conn
	count *atomic.Int64
}

func (c countingConn) Prepare(query string) (driver.Stmt, error) {
	c.count.Add(1)
	return c.Conn.Prepare(query)
}

func (c countingConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

var registerCounting sync.Once

// countQueries swaps s's database for one that counts statements on the same file.
func countQueries(t *testing.T, s *Store) *atomic.Int64 {
	t.Helper()
	count := &atomic.Int64{}
	registerCounting.Do(func() {
		sql.Register("sqlite-counting", countingDriver{inner: s.applications.Driver(), count: count})
	})
	// The registered driver keeps the first counter; reuse it and start from zero.
	counted, err := sql.Open("sqlite-counting", "file:"+filepath.ToSlash(filepath.Join(s.root, databaseName))+"?mode=rw&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = counted.Close() })
	previous := s.applications
	s.applications = counted
	t.Cleanup(func() { s.applications = previous })
	d, _ := counted.Driver().(countingDriver)
	d.count.Store(0)
	return d.count
}

// exampleStore imports a copy of examples/workspace and makes its document states varied.
func exampleStore(t *testing.T) *Store {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../examples/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	apps, err := s.Scan()
	if err != nil || len(apps) < 10 {
		t.Fatalf("Scan: %d, %v", len(apps), err)
	}
	stale := 0
	for _, a := range apps {
		if a.ResumeBuilt && stale < 2 {
			// A Resume edited after its build: staleSource finds the recorded source differs.
			path := filepath.Join(a.Folder, resumeFile)
			if err := os.WriteFile(path, []byte("# Changed after the build\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-time.Hour)
			_ = os.Chtimes(path, old, old)
			stale++
		}
	}
	if stale == 0 {
		t.Fatal("examples/workspace has no built Resume to make stale")
	}
	return s
}

func TestScanMatchesScanFolderForEveryApplication(t *testing.T) {
	s := exampleStore(t)
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	folders, err := s.applicationFolders()
	if err != nil {
		t.Fatal(err)
	}
	var one []Application
	for _, folder := range folders {
		if s.ArchivedApplication(folder) {
			continue
		}
		a, err := s.ScanFolder(folder)
		if err != nil {
			t.Fatal(err)
		}
		one = append(one, *a)
	}
	if !reflect.DeepEqual(apps, one) {
		for i := range min(len(apps), len(one)) {
			if !reflect.DeepEqual(apps[i], one[i]) {
				t.Fatalf("%s: Scan\n%#v\nScanFolder\n%#v", apps[i].Folder, apps[i], one[i])
			}
		}
		t.Fatalf("Scan read %d Applications, ScanFolder %d", len(apps), len(one))
	}
	outOfDate := false
	for _, a := range apps {
		outOfDate = outOfDate || a.ResumeOutOfDate
	}
	if !outOfDate {
		t.Fatal("no Resume read as out of date; the comparison does not cover recorded sources")
	}
}

func TestScanMalformedRowMatchesScanFolder(t *testing.T) {
	s := exampleStore(t)
	if _, err := s.applications.Exec("UPDATE applications SET fit='Superb' WHERE id=(SELECT min(id) FROM applications)"); err != nil {
		t.Fatal(err)
	}
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	var bad *Application
	for i := range apps {
		if apps[i].Malformed != nil {
			bad = &apps[i]
		}
	}
	if bad == nil || !strings.Contains(bad.Malformed.Error(), "invalid Fit") {
		t.Fatalf("malformed row not reported: %+v", bad)
	}
	one, err := s.ScanFolder(bad.Folder)
	if err != nil || !reflect.DeepEqual(*one, *bad) {
		t.Fatalf("ScanFolder %+v, %v; Scan %+v", one, err, bad)
	}
}

// The CI-safe guard for Scan's cost: it counts statements, not time.
func TestScanQueryCountDoesNotGrowWithApplications(t *testing.T) {
	s := exampleStore(t)
	count := countQueries(t, s)
	scan := func() int64 {
		count.Store(0)
		apps, err := s.Scan()
		if err != nil || len(apps) == 0 {
			t.Fatalf("Scan: %d, %v", len(apps), err)
		}
		return count.Load()
	}
	before := scan()
	for i := range 20 {
		if _, err := s.Create(CreateFields{Title: "Engineer", Company: "Company " + string(rune('A'+i)), Track: "SWE"}, time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	after := scan()
	t.Logf("Scan statements: %d before, %d after 20 more Applications", before, after)
	if after != before {
		t.Fatalf("Scan ran %d statements before 20 more Applications and %d after", before, after)
	}
	if before > 6 {
		t.Fatalf("Scan ran %d statements; it should need a handful", before)
	}
}

func TestDuplicateCheckScansOncePerBatch(t *testing.T) {
	s := exampleStore(t)
	count := countQueries(t, s)
	if _, err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	one := count.Swap(0)
	check := s.DuplicateCheck()
	for i := range 100 {
		keys := map[string]string{keyURL: "https://new.example.test/ad/" + strconv.Itoa(i), keyAggregatorURL: "https://board.example.test/post/12345"}
		if got, err := check.Find(keys, ""); err != nil || got != nil {
			t.Fatalf("row %d: %+v, %v", i, got, err)
		}
	}
	if n := count.Load(); one == 0 || n != one {
		t.Fatalf("100 duplicate checks ran %d statements, one scan uses %d", n, one)
	}
}
