package screens_test

import (
	"html"
	"net/url"
	"regexp"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An old Workspace's empty status_log imports as a Lead with no Status date (#617).
func TestAnApplicationWithNoStatusHistoryOpensMovesAndUndoes(t *testing.T) {
	t.Parallel()
	root := testenv.EmptyHistoryWorkspace(t, "../../../../fixtures")
	m := signedInMover(t, startIn(t, root), root)
	says(t, m.get("/leads"), "Engineer no-key")
	says(t, m.get("/leads?app=Platform%2Fno-key"), "Engineer no-key", "Read the ad again")
	says(t, m.get("/today"), "Today")
	says(t, m.get("/applications"), "Engineer no-key")
	says(t, m.get("/stats"), "How it’s going")
	dialog := m.get("/move?app=Platform%2Fno-key")
	booked := regexp.MustCompile(`name="booked" value="([^"]*)"`).FindStringSubmatch(dialog)
	if booked == nil {
		t.Fatal("the dialog does not show the appointment")
	}
	moved := m.post("/move", url.Values{"app": {"Platform/no-key"}, "to": {"Shortlisted"}, "seen": {seenIn(t, dialog)},
		"booked": {html.UnescapeString(booked[1])}, "plan": {"keep"}})
	says(t, moved, "Shortlisted")
	says(t, m.undo(moved), "Undone")
}
