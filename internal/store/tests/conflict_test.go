package store_test

import (
	"path/filepath"
	"testing"
	"time"
)

// A second writer's change between a read and a write is store.ErrConflict, and the other
// writer's change stands: TestSQLiteStaleRevisionIsAConflict in
// internal/store/sqlite_guards_internal_test.go proves it. Writers in one process also take
// turns (TestParallelPatchesAllLand).

func TestAppendStatusReportsNoOp(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := filepath.Join(s.Root(), "jobs/SWE/orbit")
	if wrote, err := s.AppendStatus(folder, "Applied", time.Now()); err != nil || wrote {
		t.Fatalf("no-op reported wrote=%v err=%v", wrote, err)
	}
}
