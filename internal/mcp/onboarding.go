package mcp

import (
	"encoding/base64"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const toolOnboarding = "profile_onboarding"

// actionStatus is the one onboarding action that only reads.
const actionStatus = "status"

// The two actions that carry on the interview.
const (
	stepAnswer = "answer"
	stepSkip   = "skip"
)

// The first onboarding step is exempt from the Profile Guardrail, and the fact it records
// ends that. So that the first interview is not cut off, the session that made the first
// exempt step may still answer or skip its remaining questions at Ask each time. The
// questions are few and each is answered once, so this ends by itself.

// beginsInterview runs a call no Guardrail stops, and remembers req's session when the call
// is the first exempt onboarding step of this process.
func (w *writer) beginsInterview(req *sdk.CallToolRequest, name string, in any, run func(*writer) error) error {
	step, ok := in.(onboardingInput)
	first := name == toolOnboarding && ok && step.Action != actionStatus
	if first {
		begun, err := w.store.ProfileBegun()
		first = err == nil && !begun // or the mode is Allow
	}
	if err := run(w); err != nil || !first {
		return err
	}
	w.asks.mu.Lock()
	defer w.asks.mu.Unlock()
	if w.asks.interviewer == nil {
		w.asks.interviewer = req.Session
	}
	return nil
}

// interviewing reports that a call carries on the first interview, in the session that
// began it. The caller has found the mode is not Block.
func (w *writer) interviewing(req *sdk.CallToolRequest, name string, in any) bool {
	step, ok := in.(onboardingInput)
	if name != toolOnboarding || !ok || (step.Action != stepAnswer && step.Action != stepSkip) {
		return false
	}
	w.asks.mu.Lock()
	defer w.asks.mu.Unlock()
	return req.Session != nil && w.asks.interviewer == req.Session
}

type onboardingInput struct {
	Action    string `json:"action" jsonschema:"status, import, confirm, discard, answer or skip"`
	Revision  *int64 `json:"revision,omitempty" jsonschema:"Required for changes. Use the revision from status."`
	Text      string `json:"text,omitempty" jsonschema:"Proposed facts for import or Owner-reviewed text for confirm or answer."`
	Confirmed bool   `json:"confirmed,omitempty" jsonschema:"Only after explicit Owner approval."`
	Name      string `json:"name,omitempty" jsonschema:"Original filename for import."`
	Original  string `json:"original,omitempty" jsonschema:"Base64 original Resume bytes for import."`
}

func (w *writer) onboard(in onboardingInput) (store.Onboarding, error) {
	refused := &Error{Code: Refused, Reason: "Check status and revision. Import the original before review. Only confirm, answer, skip or discard with Owner approval."}
	if in.Action != actionStatus {
		if in.Revision == nil || (in.Action != "import" && !in.Confirmed) {
			return store.Onboarding{}, refused
		}
		c := store.OnboardingChange{Action: in.Action, Revision: *in.Revision, Text: in.Text, Name: in.Name}
		if in.Action == "import" {
			if len(in.Original) > base64.StdEncoding.EncodedLen(store.MaxAttachedSize) {
				return store.Onboarding{}, refused
			}
			data, err := base64.StdEncoding.DecodeString(in.Original)
			if err != nil {
				return store.Onboarding{}, refused
			}
			c.Original = data
		}
		if err := w.store.UpdateOnboarding(c, "Harness"); store.WouldWrite(err) {
			return store.Onboarding{}, err
		} else if err != nil {
			return store.Onboarding{}, refused
		}
	}
	return w.store.Onboarding()
}
