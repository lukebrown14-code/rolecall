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

	// A folder made now is reported once its watch is armed.
	fresh := filepath.Join(track, "fresh")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new folder to be watched", func() bool { return w.known(fresh) })
	want = append(want, fresh)
	waitFor(t, "the delivered batches to be taken up", func() bool { return len(w.ready) == 0 })

	got := map[string]int{}
	batches := 0
	lost := func() bool {
		return slices.ContainsFunc(want, func(f string) bool { return got[f] == 0 })
	}
	for lost() {
		select {
		case b := <-w.Batches():
			batches++
			once := slices.Clone(b.Folders)
			slices.Sort(once)
			if len(slices.Compact(once)) != len(b.Folders) {
				t.Fatalf("a batch repeats itself: %v", b.Folders)
			}
			for _, f := range b.Folders {
				got[f]++
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("after %d batches: folders %v", batches, got)
		}
	}
	// The loop kept watching: a Document written in the new folder is reported by a batch of its own.
	if err := os.WriteFile(filepath.Join(fresh, "resume.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-w.Batches():
		if !slices.Contains(b.Folders, fresh) {
			t.Fatalf("a Document written in %s was reported as %v", fresh, b.Folders)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a Document written in the new folder was never reported")
	}
	// The queued ones, the merged one, and at most the new folder's own if its window
	// closed after reading began.
	if batches > batchBuffer+3 {
		t.Fatalf("%d batches queued, want the queue bounded at about %d", batches, batchBuffer+1)
	}
}
