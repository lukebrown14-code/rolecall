package main

import (
	"fmt"
	"io"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// importProgress reports a one-time import of a legacy Workspace on w: a line as each step
// starts, then at most one a second while Applications are imported, and the last count.
// Without it a writer opening a large legacy Workspace says nothing for the whole import.
// It writes to stderr, so `rolecall mcp` keeps stdout for the protocol.
func importProgress(w io.Writer, now func() time.Time) func(store.ImportProgress) {
	step, last := "", time.Time{}
	return func(p store.ImportProgress) {
		started := p.Step != step
		step = p.Step
		switch {
		case started && p.Step == store.ImportCopying:
			_, _ = fmt.Fprintln(w, "Importing this Workspace into rolecall.sqlite. This happens once. Copying its files…")
		case p.Step == store.ImportApplications && (started || p.Done == p.Total || now().Sub(last) >= time.Second):
			last = now()
			_, _ = fmt.Fprintf(w, "Imported %d of %d Applications\n", p.Done, p.Total)
		case started && p.Step == store.ImportChecking:
			_, _ = fmt.Fprintln(w, "Checking the import…")
		}
	}
}

// openWorkspaceReporting is store.OpenWorkspace with an import's progress on w.
func openWorkspaceReporting(w io.Writer) func(string) (*store.Store, error) {
	return func(root string) (*store.Store, error) {
		return store.OpenWorkspaceReporting(root, importProgress(w, time.Now))
	}
}
