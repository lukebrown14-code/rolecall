package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A call cancelled while it waits, for a call before it or for another program, ends then,
// and never runs.
func TestACallCancelledWhileItWaitsWritesNothing(t *testing.T) {
	for _, behind := range []string{"another call", "another program"} {
		t.Run(behind, func(t *testing.T) {
			if behind == "another program" {
				testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
			}
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(`{"tracks":["SWE"]}`), 0o644); err != nil {
				t.Fatal(err)
			}
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			testenv.AllowGuardrails(t, s)
			other, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = other.Close() })
			testenv.AllowGuardrails(t, other)
			w := writerFor(s)
			ctx, cancel := context.WithCancel(t.Context())
			wait := func() {
				time.AfterFunc(20*time.Millisecond, cancel)
				err := w.exclusively(ctx, func(*writer) error { t.Error("the call ran"); return nil })
				if !errors.Is(err, errWriteCancelled) {
					t.Errorf("exclusively = %v", err)
				}
			}
			if behind == "another call" {
				w.turn.Lock()
				wait()
				w.turn.Unlock()
			} else if err := other.Exclusively(t.Context(), func(*store.Store) error { wait(); return nil }); err != nil {
				t.Fatal(err)
			}
			if err := w.exclusively(t.Context(), func(*writer) error { return nil }); err != nil {
				t.Errorf("the next call = %v", err)
			}
		})
	}
}
