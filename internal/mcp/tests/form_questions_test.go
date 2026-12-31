package mcp_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

type commonOut struct {
	Answers map[string]any `json:"answers"`
	Common  []struct {
		Key      string `json:"key"`
		Question string `json:"question"`
		State    string `json:"state"`
		Answered string `json:"answered"`
	} `json:"common"`
}

func commonAnswers(t *testing.T, session *sdk.ClientSession) (commonOut, map[string]string) {
	t.Helper()
	out := decode[commonOut](t, callTool(t, session, "read_form_answers", map[string]any{}))
	states := map[string]string{}
	for _, c := range out.Common {
		if c.Question == "" {
			t.Errorf("%s has no question", c.Key)
		}
		states[c.Key] = c.State
	}
	return out, states
}

// The client can list what still has no answer, before anything is saved.
func TestCommonQuestionsAreListedBeforeAnyAnswer(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	_, states := commonAnswers(t, session)
	for _, key := range []string{
		"work_rights.visa_expiry", "declarations.criminal_convictions", "questions.travel_plans",
		"questions.current_pay", "consents.privacy_statement",
	} {
		if states[key] != "unanswered" {
			t.Errorf("%s = %q, want unanswered", key, states[key])
		}
	}
	for _, key := range []string{"questions.relatives_at_company", "declarations.answers_true"} {
		if states[key] != "ask_on_form" {
			t.Errorf("%s = %q, want ask_on_form", key, states[key])
		}
	}
}

// A common answer is saved only as the Owner chose, "always ask" reads as unknown, and pay
// and travel carry the day they were given.
func TestCommonAnswersAreSavedOrAlwaysAsked(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	setAnswer(t, session, "questions.current_pay", "91234")
	setAnswer(t, session, "consents.privacy_statement", "always_ask")
	setAnswer(t, session, "work_rights.visa_expiry", "always_ask")

	out, states := commonAnswers(t, session)
	if states["questions.current_pay"] != "saved" || states["consents.privacy_statement"] != "always_ask" || states["work_rights.visa_expiry"] != "always_ask" {
		t.Errorf("states = %v", states)
	}
	if got := formValue(formAnswersOut{Answers: out.Answers}, "consents", "privacy_statement"); got != nil {
		t.Errorf("always ask shows the answer %v", got)
	}
	if out.Answers["answered"] != nil {
		t.Errorf("answers holds the dates: %v", out.Answers["answered"])
	}
	for _, c := range out.Common {
		if c.Key == "questions.current_pay" && c.Answered != time.Now().Format(time.DateOnly) {
			t.Errorf("answered = %q", c.Answered)
		}
	}
	var resource commonOut
	if err := json.Unmarshal([]byte(readResource(t, session, "rolecall://profile/form-answers")), &resource); err != nil {
		t.Fatal(err)
	}
	if formValue(formAnswersOut{Answers: resource.Answers}, "work_rights", "visa_expiry") != nil {
		t.Errorf("resource = %+v", resource)
	}
}

func TestCommonAnswersNeedTheOwnersChoice(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	const secret = "SECRET-7391"
	for _, key := range []string{
		"work_rights.visa_expiry", "declarations.criminal_convictions", "questions.travel_plans", "questions.current_pay",
	} {
		revision := readAnswers(t, session).Revision
		refusedWith(t, session, "set_form_answer", map[string]any{"key": key, "value": secret, "revision": revision}, mcp.Refused)
		refusedWith(t, session, "capture_form_answer", map[string]any{"key": key, "text": secret, "source": "Owner", "basis": "explicit"}, mcp.Refused)
	}
	for _, key := range []string{"questions.relatives_at_company", "declarations.answers_true"} {
		revision := readAnswers(t, session).Revision
		refusedWith(t, session, "set_form_answer", map[string]any{"key": key, "value": secret, "revision": revision, "confirmed": true}, mcp.Refused)
		refusedWith(t, session, "capture_form_answer", map[string]any{"key": key, "text": secret, "source": "Owner", "basis": "explicit"}, mcp.Refused)
	}
	if read := readAnswers(t, session); read.Exists {
		t.Errorf("something was saved: %v", read.Answers)
	}

	// Saved as chosen, the value stays out of the activity log, refusals included.
	setAnswer(t, session, "questions.current_pay", secret)
	refusedWith(t, session, "set_form_answer", map[string]any{"key": "questions.current_pay", "value": secret, "revision": "old", "confirmed": true}, mcp.Refused)
	logged := 0
	for path, text := range snapshot(t, s.Root()) {
		if strings.HasSuffix(path, activityFile) {
			logged++
			if strings.Contains(text, secret) {
				t.Errorf("%s holds the answer", filepath.Base(path))
			}
		}
	}
	if logged == 0 {
		t.Fatal("no activity log to check")
	}
}
