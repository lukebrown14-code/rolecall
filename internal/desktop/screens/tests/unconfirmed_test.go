package screens_test

import (
	"net/url"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const notConfirmed = "done, but not finished: the change was saved, but the disk did not confirm it"

// A change that the disk did not confirm is told as made, with its Undo and a warning (#704).
func TestAMoveThatTheDiskDoesNotConfirmIsToldAsMade(t *testing.T) {
	m := moveStart(t, moveRecord{slug: "draft", company: "Acme", status: "Draft", files: []string{"resume.md", "jd.md"}},
		moveRecord{slug: "lead", company: "Globex", status: "Lead"}, moveRecord{slug: "other", company: "Initech", status: "Lead"})
	testenv.LastFlushFails(t)

	page := m.move("draft", "Applied", "force", "1")
	says(t, page, "Acme · Moved to Applied · "+notConfirmed, "Undo last change")
	silent(t, page, "not changed", "Not moved")
	m.wantHistory("draft", "Lead", "Draft", "Applied")
	if !m.exists("draft", "sent") {
		t.Error("an Applied move has no sent/")
	}

	page = m.post("/move/followed-up", form("draft"))
	says(t, page, "Acme · Follow-up recorded", notConfirmed)
	silent(t, page, "not recorded")
	says(t, m.undo(page), "Undone · Acme · Follow-up recorded · "+notConfirmed)

	page = m.dismiss("", "lead")
	says(t, page, "Globex · Dismissed · "+notConfirmed)
	says(t, m.undo(page), "Undone · Globex · Dismissed · "+notConfirmed)
	m.wantHistory("lead", "Lead", "Dismissed", "Lead")

	page = m.post("/bulk/move", url.Values{"to": {"Dismissed"}, "pick": {"SWE/lead", "SWE/other"}, "seen": {"SWE%2Flead=Lead&SWE%2Fother=Lead"}})
	says(t, page, "2 ", notConfirmed)
	silent(t, page, "stopped")
	says(t, m.undo(page), "Undone", notConfirmed)
	m.wantHistory("other", "Lead", "Dismissed", "Lead")
}

func TestAnAppliedMoveUndoneIsToldAsUndone(t *testing.T) {
	m := moveStart(t, moveRecord{slug: "draft", company: "Acme", status: "Draft", files: []string{"resume.md", "jd.md"}})
	page := m.move("draft", "Applied", "force", "1")
	testenv.LastFlushFails(t)
	says(t, m.undo(page), "Undone · Acme · Moved to Applied · "+notConfirmed)
	m.wantHistory("draft", "Lead", "Draft", "Applied", "Draft")
	if m.exists("draft", "sent") {
		t.Error("sent/ is still there")
	}
}

func TestAProfileThatTheDiskDoesNotConfirmIsToldAsSaved(t *testing.T) {
	root := profileWorkspace(t, contactMaster, nil)
	s := startLists(t, root)
	action, was, _ := fileForm(t, s, "projects.md")
	testenv.LastFlushFails(t)
	page := s.form(action, url.Values{"was": {was}, "text": {"# Projects\n\nA parser.\n"}})
	says(t, page, "saved · "+notConfirmed, "Undo")
	silent(t, page, "could not be saved")
	if !hasProfileFile(t, root, "projects.md") {
		t.Error("projects.md is not there")
	}
	says(t, s.form(address(t, page, "hx-post", "/undo"), nil), "Undone", notConfirmed)
	if hasProfileFile(t, root, "projects.md") {
		t.Error("projects.md is still there")
	}
}
