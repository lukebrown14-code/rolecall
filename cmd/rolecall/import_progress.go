package main

import (
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// importQuiet is how long a one-time import runs before it is reported. A small Workspace
// imports within it and says nothing, so an MCP client sees a clean stderr.
const importQuiet = time.Second

// importReporter writes a one-time import's progress on w once it has run for quiet: the
// step it is on, then a line as each step starts and at most one count a second while
// Applications are imported. It writes to stderr, so `rolecall mcp` keeps stdout for the
// protocol.
type importReporter struct {
	mu    sync.Mutex
	w     io.Writer
	now   func() time.Time
	quiet time.Duration
	timer *time.Timer
	// started is set by the first report, loud once reporting has begun, and done by
	// ImportDone; current is the latest report, step the last one written.
	started, loud, done, announced bool
	current                        store.ImportProgress
	step                           string
	lastCount                      time.Time
}

func importProgress(w io.Writer, quiet time.Duration, now func() time.Time) func(store.ImportProgress) {
	return newImportReporter(w, quiet, now).report
}

func newImportReporter(w io.Writer, quiet time.Duration, now func() time.Time) *importReporter {
	return &importReporter{w: w, now: now, quiet: quiet}
}

func (r *importReporter) report(p store.ImportProgress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return
	}
	if p.Step == store.ImportDone {
		r.done = true
		if r.timer != nil {
			r.timer.Stop()
		}
		return
	}
	r.current = p
	if !r.started {
		r.started = true
		if r.quiet > 0 {
			r.timer = time.AfterFunc(r.quiet, r.speak)
			return
		}
		r.loud = true
	}
	if r.loud {
		r.write(p)
	}
}

// speak starts reporting an import still running after the quiet time.
func (r *importReporter) speak() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done || r.loud {
		return
	}
	r.loud = true
	r.write(r.current)
}

func (r *importReporter) write(p store.ImportProgress) {
	if !r.announced {
		r.announced = true
		_, _ = fmt.Fprintln(r.w, "Importing this Workspace into rolecall.sqlite. This happens once.")
	}
	started := p.Step != r.step
	r.step = p.Step
	switch {
	case started && p.Step == store.ImportCopying:
		_, _ = fmt.Fprintln(r.w, "Copying its files…")
	case p.Step == store.ImportApplications && (started || p.Done == p.Total || r.now().Sub(r.lastCount) >= time.Second):
		r.lastCount = r.now()
		_, _ = fmt.Fprintf(r.w, "Imported %d of %d Applications\n", p.Done, p.Total)
	case started && p.Step == store.ImportChecking:
		_, _ = fmt.Fprintln(r.w, "Checking the import…")
	}
}

// openWorkspaceReporting is store.OpenWorkspace with a slow import's progress on w.
func openWorkspaceReporting(w io.Writer) func(string) (*store.Store, error) {
	return func(root string) (*store.Store, error) {
		return store.OpenWorkspaceReporting(root, importProgress(w, importQuiet, time.Now), nil)
	}
}
