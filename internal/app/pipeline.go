package app

import "github.com/lukebrown14-code/rolecall/internal/store"

// Stage projects the current packet without changing the recorded Status history.
func Stage(a store.Application) string {
	if a.Filtered() {
		return "Filtered"
	}
	if a.Unsent() && a.Documents == store.DocsReady {
		return "Ready"
	}
	switch a.Status {
	case store.StatusDraft:
		return "Preparing"
	case store.StatusInterviewing:
		return "Interview"
	case store.StatusRejected, store.StatusWithdrawn:
		return "Closed"
	}
	return a.Status
}
