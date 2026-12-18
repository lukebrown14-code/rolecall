package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// waitFor polls until ok, or fails: the loop and the file system give no signal to wait on.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !ok() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("timed out waiting for " + what)
		}
	}
}

// With nobody reading, a full queue must not stop the Watcher reading file events: a new
// folder is still watched, what did not fit waits as one merged batch, and nothing is lost.
func TestAFullQueueLosesNothingAndKeepsWatching(t *testing.T) {
	jobs := filepath.Join(t.TempDir(), "jobs")
	track := filepath.Join(jobs, "SWE")
	if err := os.MkdirAll(track, 0o755); err != nil {
		t.Fatal(err)
	}
	const window = 5 * time.Millisecond
	w, err := Start(jobs, window)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// Fill the queue, one batch in each place.
	var want []string
	for i := range batchBuffer {
		want = append(want, filepath.Join(track, fmt.Sprintf("queued-%02d", i)))
		w.deliver(want[i : i+1])
		waitFor(t, "a batch to be queued", func() bool { return len(w.batches) == i+1 })
	}
	// One folder over and over, with no room left.
	again := filepath.Join(track, "again")
	for range 10 {
		w.deliver([]string{again})
	}
	want = append(want, again)

	// A folder made now is watched, so the document written in it is seen.
	fresh := filepath.Join(track, "fresh")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new folder to be watched", func() bool { return w.known(fresh) })
	documents := []string{"resume.md", "cover-letter.md"}
	for _, name := range documents {
		if err := os.WriteFile(filepath.Join(fresh, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		<-time.After(10 * window) // so each document is merged in from a window of its own
	}
	want = append(want, fresh)
	waitFor(t, "the delivered batches to be taken up", func() bool { return len(w.ready) == 0 })

	got, written := map[string]int{}, []string{}
	batches := 0
	lost := func() bool {
		return slices.ContainsFunc(want, func(f string) bool { return got[f] == 0 }) ||
			slices.ContainsFunc(documents, func(d string) bool { return !slices.Contains(written, DocumentKey(fresh, d)) })
	}
	for lost() {
		select {
		case b := <-w.Batches():
			batches++
			for _, list := range [][]string{b.Folders, b.Written} {
				once := slices.Clone(list)
				slices.Sort(once)
				if len(slices.Compact(once)) != len(list) {
					t.Fatalf("a batch repeats itself: %v", list)
				}
			}
			for _, f := range b.Folders {
				got[f]++
			}
			written = append(written, b.Written...)
		case <-time.After(10 * time.Second):
			t.Fatalf("after %d batches: folders %v, written %v", batches, got, written)
		}
	}
	// The queued ones, the merged one, and at most the new folder's own if its window
	// closed after reading began.
	if batches > batchBuffer+3 {
		t.Fatalf("%d batches queued, want the queue bounded at about %d", batches, batchBuffer+1)
	}
}
