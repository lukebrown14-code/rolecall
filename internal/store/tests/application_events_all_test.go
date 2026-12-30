package store_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// AUD-020: Today and the reminder poll read every Application's events in one query.
func TestAllApplicationEventsMatchesEachApplication(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../examples/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	apps, err := s.Scan()
	if err != nil || len(apps) < 3 {
		t.Fatalf("Scan: %d, %v", len(apps), err)
	}
	id := func(a store.Application) string {
		return strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(a.Folder, root)), "/jobs/")
	}
	interview := store.EventDetails{Kind: "interview", Title: "First round", At: "2026-12-22T10:00"}
	first, err := s.SaveApplicationEvent(id(apps[0]), 0, 0, interview)
	if err != nil {
		t.Fatal(err)
	}
	interview.Outcome = "Went well"
	if _, err = s.SaveApplicationEvent(id(apps[0]), first.ID, first.Revision, interview); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveApplicationEvent(id(apps[2]), 0, 0, store.EventDetails{Kind: "assessment", Title: "Take-home", Deadline: "2026-12-30"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveApplicationEvent(id(apps[0]), 0, 0, store.EventDetails{Kind: "other", Title: "Coffee"}); err != nil {
		t.Fatal(err)
	}
	all, err := s.AllApplicationEvents()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || len(all[apps[0].Folder]) != 2 || len(all[apps[0].Folder][0].History) != 1 {
		t.Fatalf("AllApplicationEvents = %+v", all)
	}
	for _, a := range apps {
		one, err := s.ApplicationEvents(id(a))
		if err != nil {
			t.Fatal(err)
		}
		if many := all[a.Folder]; len(one) != len(many) || len(one) > 0 && !reflect.DeepEqual(one, many) {
			t.Fatalf("%s: ApplicationEvents %+v, AllApplicationEvents %+v", a.Folder, one, many)
		}
	}
}
