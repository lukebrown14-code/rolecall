package store_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// benchApplications is the generated Workspace's size for the benchmarks (AUD-033). Run
// them with: go test -run '^$' -bench . ./internal/store/tests ./internal/desktop/screens/tests
const benchApplications = 500

func benchStore(b *testing.B) *store.Store {
	b.Helper()
	s, err := store.OpenWorkspace(testenv.GenerateWorkspace(b, "../../../examples/workspace", benchApplications))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	return s
}

func BenchmarkScan(b *testing.B) {
	s := benchStore(b)
	b.ReportAllocs()
	for b.Loop() {
		apps, err := s.Scan()
		if err != nil || len(apps) != benchApplications {
			b.Fatalf("Scan: %d, %v", len(apps), err)
		}
	}
}

func BenchmarkRescanOne(b *testing.B) {
	s := benchStore(b)
	apps, err := s.Scan()
	if err != nil {
		b.Fatal(err)
	}
	folder := apps[len(apps)/2].Folder
	b.ReportAllocs()
	for b.Loop() {
		if _, err := s.Rescan(folder); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAllApplicationEvents(b *testing.B) {
	s := benchStore(b)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := s.AllApplicationEvents(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBackup(b *testing.B) {
	s := benchStore(b)
	parent := b.TempDir()
	i := 0
	for b.Loop() {
		i++
		if err := s.Backup(filepath.Join(parent, fmt.Sprintf("backup-%d", i))); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkImport(b *testing.B) {
	for b.Loop() {
		b.StopTimer()
		root := testenv.GenerateWorkspace(b, "../../../examples/workspace", benchApplications)
		b.StartTimer()
		s, err := store.OpenWorkspace(root)
		if err != nil {
			b.Fatal(err)
		}
		_ = s.Close()
	}
}

// BenchmarkPatch is one structured write: a title change, alternating so each one writes.
func BenchmarkPatch(b *testing.B) {
	s := benchStore(b)
	apps, err := s.Scan()
	if err != nil {
		b.Fatal(err)
	}
	folder := apps[len(apps)/2].Folder
	titles := []string{"Benchmark title A", "Benchmark title B"}
	i := 0
	b.ReportAllocs()
	for b.Loop() {
		i++
		if err := s.Patch(folder, map[string]string{"title": titles[i%2]}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkAppendStatus is one Status move and back, with the Search rule bookkeeping.
func BenchmarkAppendStatus(b *testing.B) {
	s := benchStore(b)
	apps, err := s.Scan()
	if err != nil {
		b.Fatal(err)
	}
	folder := apps[len(apps)/3].Folder
	statuses := []string{store.StatusShortlisted, store.StatusLead}
	i := 0
	b.ReportAllocs()
	for b.Loop() {
		i++
		if _, err := s.AppendStatus(folder, statuses[i%2], time.Now()); err != nil {
			b.Fatal(err)
		}
	}
}

// openBenchApplications is the size of the Workspace that opening and saving are measured on.
const openBenchApplications = 200

// BenchmarkOpenImported is every start after the first.
func BenchmarkOpenImported(b *testing.B) {
	root := testenv.GenerateWorkspace(b, "../../../examples/workspace", openBenchApplications)
	reopen := func() {
		s, err := store.OpenWorkspace(root)
		if err == nil {
			err = s.Close()
		}
		if err != nil {
			b.Fatal(err)
		}
	}
	reopen()
	for b.Loop() {
		reopen()
	}
}

// BenchmarkSaveSetting is one small write to the database.
func BenchmarkSaveSetting(b *testing.B) {
	s, err := store.OpenWorkspace(testenv.GenerateWorkspace(b, "../../../examples/workspace", openBenchApplications))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	for i := 0; b.Loop(); i++ {
		if err := s.SetSearchArea([]string{fmt.Sprintf("Place %d", i)}, "anywhere"); err != nil {
			b.Fatal(err)
		}
	}
}
