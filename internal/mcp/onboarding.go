package mcp

import (
	"encoding/base64"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// actionStatus is the one onboarding action that only reads.
const actionStatus = "status"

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
