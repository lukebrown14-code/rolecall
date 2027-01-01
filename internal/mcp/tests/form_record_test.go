package mcp_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

type formRowOut struct {
	ID           string   `json:"id"`
	State        string   `json:"state"`
	Reason       string   `json:"reason"`
	Revision     int64    `json:"revision"`
	NeedsAnswers []string `json:"needs_answers"`
}

type formOut struct {
	formRowOut
	Questions []store.FormQuestion `json:"questions"`
	Files     []store.FormFile     `json:"files"`
}

// The whole path: fill, list what waits, review, approve that revision, and list it as sent.
func TestFormRecordFromFillingToSubmission(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	// Recording a form is everyday work: it goes ahead whatever the Guardrails say.
	setModes(t, s, store.GuardrailBlock, store.Guardrails...)
	session := connect(t, mcp.Tools(s, defaultDays))
	const id = "SWE/fern"
	list := func(state string) []formRowOut {
		t.Helper()
		in := args{}
		if state != "" {
			in["state"] = state
		}
		return decode[struct{ Forms []formRowOut }](t, callTool(t, session, "list_form_records", in)).Forms
	}
	if got := failureOf(t, callTool(t, session, "read_form_record", args{"id": id})); got.Code != "not_found" {
		t.Errorf("no record = %+v", got)
	}
	packet := decode[store.Submission](t, callTool(t, session, "browser_submission", args{"id": id, "action": "prepare"}))
	form := args{"id": id, "revision": 0, "url": "https://jobs.example.test/apply", "files": []string{"resume"},
		"questions": []args{
			{"question": "Notice period", "sensitive": false, "blank": "Not known", "needs_answer": true},
			{"question": "Do you have a criminal record?", "sensitive": true, "answer": "SYNTHETIC-SECRET"},
			{"question": "Not marked either way", "answer": "SYNTHETIC-SECRET"},
		},
		"consents": []args{{"text": "I agree to the privacy policy", "sensitive": false, "ticked": true}}}
	saved := decode[formOut](t, callTool(t, session, "save_form_record", form))
	if saved.State != store.FormNeedsAnswers || !saved.Questions[1].NotKept || saved.Questions[1].Answer != "" || !saved.Questions[2].NotKept {
		t.Fatalf("saved = %+v", saved)
	}
	if got := list("needs_answers"); len(got) != 1 || got[0].ID != id || len(got[0].NeedsAnswers) != 1 || got[0].NeedsAnswers[0] != "Notice period" {
		t.Errorf("needs answers = %+v", got)
	}
	if got := list("ready_for_approval"); len(got) != 0 {
		t.Errorf("ready = %+v", got)
	}
	approve := args{"id": id, "action": "approve", "attempt": packet.Attempt, "approved": true, "form_revision": saved.Revision}
	if got := failureOf(t, callTool(t, session, "browser_submission", approve)); got.Code != "refused" || !strings.Contains(got.Message, "needs_answers") {
		t.Errorf("approve while a question waits = %+v", got)
	}

	form["revision"] = saved.Revision
	form["questions"] = []args{{"question": "Notice period", "sensitive": false, "answer": "Two weeks"}}
	ready := decode[formOut](t, callTool(t, session, "save_form_record", form))
	if got := list(""); len(got) != 1 || got[0].State != store.FormReady || got[0].Revision != ready.Revision {
		t.Errorf("listed = %+v, want ready at %d", got, ready.Revision)
	}
	if got := failureOf(t, callTool(t, session, "browser_submission", approve)); !strings.Contains(got.Message, "changed since that revision") {
		t.Errorf("the earlier revision = %+v", got)
	}
	approve["form_revision"] = ready.Revision
	if got := decode[store.Submission](t, callTool(t, session, "browser_submission", approve)); got.State != "submit_once" {
		t.Fatalf("approve = %+v", got)
	}
	form["revision"], form["url"] = ready.Revision, "https://jobs.example.test/other"
	if got := failureOf(t, callTool(t, session, "save_form_record", form)); got.Code != "refused" || !strings.Contains(got.Message, "new approval") {
		t.Errorf("a change after approval = %+v", got)
	}
	decode[store.Submission](t, callTool(t, session, "browser_submission", args{"id": id, "action": "confirm", "attempt": packet.Attempt, "confirmed": true}))
	if len(list("")) != 0 || len(list("submitted")) != 1 {
		t.Errorf("after submission: %+v, submitted %+v", list(""), list("submitted"))
	}
	read := decode[formOut](t, callTool(t, session, "read_form_record", args{"id": id}))
	if read.State != store.FormSubmitted || read.Questions[0].Answer != "Two weeks" || read.Files[0].Document != "resume" {
		t.Errorf("read = %+v", read)
	}
	if text, err := s.ReadText(folder, filepath.ToSlash("sent/form-record.md")); err != nil || !strings.Contains(string(text), "Two weeks") {
		t.Errorf("sent copy = %s, %v", text, err)
	}
}

func TestListFormRecordsRefusesAnUnknownState(t *testing.T) {
	t.Parallel()
	s, _ := browserWorkspace(t)
	session := connect(t, mcp.Tools(s, defaultDays))
	if got := failureOf(t, callTool(t, session, "list_form_records", args{"state": "done"})); got.Code != "invalid" {
		t.Errorf("unknown state = %+v", got)
	}
}
