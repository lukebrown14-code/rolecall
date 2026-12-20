package documents_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// turns is a Builder.Writers that acts just before the Build takes its turn to publish.
type turns struct {
	taken, given  int
	beforePublish func()
}

func (l *turns) Lock() {
	l.taken++
	if l.taken == 2 && l.beforePublish != nil {
		l.beforePublish()
	}
}

func (l *turns) Unlock() { l.given++ }

// An input that is not as the Build read it stops it: the Profile, workspace.json and a
// Template the Workspace gains, not only the Application's own files.
func TestBuildWithWritersPublishesNothingAfterAnInputChanged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(w *workspace)
		want   string
	}{
		{"the Profile", func(w *workspace) { w.write("profile/master-profile.md", pipelineProfile+"\n") }, "profile/master-profile.md"},
		{"workspace.json appears", func(w *workspace) { w.write("workspace.json", `{"schema": 1}`) }, "workspace.json"},
		{"a Workspace Template appears", func(w *workspace) { w.write("templates/brand.typ", "#let brand = 1\n") }, "templates/brand.typ"},
		{"a Document goes", func(w *workspace) {
			if err := os.Remove(filepath.Join(w.folder, "cover-letter.md")); err != nil {
				w.t.Fatal(err)
			}
		}, "cover-letter.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorkspace(t)
			lock := &turns{beforePublish: func() { tc.change(w) }}
			w.builder.Writers = lock
			result, err := w.builder.Application(t.Context(), w.folder, documents.Options{})
			var failure *documents.Failure
			if !errors.As(err, &failure) || failure.Kind != documents.Changed || !strings.Contains(failure.Message, tc.want+" changed") {
				t.Errorf("err = %v, want %s changed", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(w.folder, "out")); len(result.PDFs) != 0 || !os.IsNotExist(err) {
				t.Errorf("published %v, out/: %v", result.PDFs, err)
			}
			if lock.taken != lock.given {
				t.Errorf("the lock was taken %d times and given back %d", lock.taken, lock.given)
			}
		})
	}
}

func TestBuildWithWritersCancelledWhileItWaitsPublishesNothing(t *testing.T) {
	w := newWorkspace(t)
	ctx, cancel := context.WithCancel(t.Context())
	lock := &turns{beforePublish: cancel}
	w.builder.Writers = lock
	result, err := w.builder.Application(ctx, w.folder, documents.Options{})
	if err == nil || !strings.Contains(err.Error(), "cancelled") || len(result.PDFs) != 0 || result.MovedToDraft {
		t.Errorf("result = %+v, err = %v", result, err)
	}
	if a, err := w.store.Rescan(w.folder); err != nil || a.Status != store.StatusLead {
		t.Errorf("Application = %+v, %v", a, err)
	}
	if lock.taken != 2 || lock.given != 2 {
		t.Errorf("the lock was taken %d times and given back %d", lock.taken, lock.given)
	}
}

// A Build that stops at a gate gives the lock back.
func TestBuildWithWritersGivesTheLockBackOnAFailure(t *testing.T) {
	w := newWorkspace(t)
	w.doc("resume.md", "No skills.\n")
	lock := &turns{}
	w.builder.Writers = lock
	if _, err := w.builder.Application(t.Context(), w.folder, documents.Options{}); err == nil {
		t.Fatal("want a gate failure")
	}
	if lock.taken != 1 || lock.given != 1 {
		t.Errorf("the lock was taken %d times and given back %d", lock.taken, lock.given)
	}
}

func TestBuildRejectsSQLiteSettingsChangeBeforePublish(t *testing.T) {
	w := newWorkspace(t)
	w.write("workspace.json", `{"tracks":["SWE"]}`)
	w.doc("meta.yml", "title: Developer\ncompany: Acme\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n")
	open := func() *store.Store {
		s, err := store.OpenWorkspace(w.root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		})
		return s
	}
	w.builder.Store = open()
	other := open()
	w.builder.Writers = &turns{beforePublish: func() {
		if err := other.AddTrack("Design"); err != nil {
			t.Fatal(err)
		}
	}}
	result, err := w.builder.Application(t.Context(), w.folder, documents.Options{})
	var failure *documents.Failure
	if !errors.As(err, &failure) || failure.Kind != documents.Changed || !strings.Contains(failure.Message, "workspace.json changed") {
		t.Fatalf("expected changed settings, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(w.folder, "out")); len(result.PDFs) != 0 || !os.IsNotExist(err) {
		t.Fatalf("published %v, out/: %v", result.PDFs, err)
	}
}
