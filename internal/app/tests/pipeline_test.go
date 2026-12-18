package app_test

import (
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"testing"
)

func TestPipelineStages(t *testing.T) {
	var apps []store.Application
	for _, tc := range []struct {
		status, docs, stage string
		sent                bool
	}{
		{"Shortlisted", "", "Shortlisted", false}, {"Draft", "", "Preparing", false}, {"Draft", "Ready", "Ready", false}, {"Applied", "Ready", "Applied", true}, {"Interviewing", "", "Interview", true}, {"Accepted", "", "Accepted", true}, {"Rejected", "", "Closed", true}, {"Dismissed", "", "Dismissed", false},
	} {
		a := role(tc.status, tc.status, "2025-01-01")
		a.Documents = tc.docs
		if app.Stage(a) != tc.stage || a.EverSent() != tc.sent {
			t.Errorf("%s: %s sent %v", tc.status, app.Stage(a), a.EverSent())
		}
		apps = append(apps, a)
	}
	if n := reporting.Build(apps, now).Response.Applied; n != 4 {
		t.Fatalf("sent %d", n)
	}
}
