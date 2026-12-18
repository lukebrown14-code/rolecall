package mcp_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestSecondRoundPreparationUsesEvidenceAndKeepsPreviousRounds(t *testing.T) {
	root := t.TempDir()
	put(t, root+"/workspace.json", `{"tracks":["SWE"]}`)
	putApplication(t, root, "status-interviewing", "", "Interviewing")
	const id = "SWE/status-interviewing"
	put(t, inJobs(root, id+"/jd.md"), "Design reliable services and lead incident reviews.")
	put(t, root+"/profile/master-profile.md", "Built a test harness for a release pipeline.")
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	s, closeDB, err := store.OpenApplications(root)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	session := newSession(t, s, pluginDir(t))
	saveEvent := func(title, at, notes string) store.ApplicationEvent {
		return decode[store.ApplicationEvent](t, callTool(t, session, "save_application_event", map[string]any{
			"id": id, "event": map[string]any{"kind": "interview", "title": title, "at": at, "notes": notes},
		}))
	}
	roundOne := saveEvent("Screening", "2000-01-01", "Feedback: explain the release verification trade-offs.")
	roundTwo := saveEvent("Technical round", "2099-12-30", "")
	profile := readResource(t, session, "rolecall://profile")
	ad := decode[struct{ Text string }](t, callTool(t, session, "read_application_file", map[string]any{"id": id, "file": "jd"}))
	listEvents := func() []store.ApplicationEvent {
		return decode[struct{ Events []store.ApplicationEvent }](t, callTool(t, session, "list_application_events", map[string]any{"id": id})).Events
	}
	events := listEvents()
	if !strings.Contains(profile, "Built a test harness") || !strings.Contains(ad.Text, "incident reviews") ||
		len(events) != 2 || events[0].Notes != roundOne.Notes {
		t.Fatalf("missing grounding from Profile, ad or earlier round: %s / %+v / %+v", profile, ad, events)
	}
	args := map[string]any{
		"id": id, "event_id": roundTwo.ID, "event_revision": roundTwo.Revision,
		"preparation": map[string]any{
			"practice": []map[string]string{
				{"question": "How did you verify releases?", "example": "Built a test harness for a release pipeline.",
					"evidence": "profile/master-profile.md", "rationale": roundOne.Notes},
				{"question": "Have you led incident reviews?", "gap": "No Profile evidence of leading incident reviews."},
			},
			"questions_for_employer": []string{"How do you run incident reviews?"},
		},
	}
	callOK(t, session, "save_interview_preparation", args)

	list := func() string {
		return errorText(t, callTool(t, session, "list_interview_preparation", map[string]any{"id": id, "event_id": roundTwo.ID}))
	}
	for _, want := range []string{"Built a test harness", "No Profile evidence of leading incident reviews", roundOne.Notes} {
		if got := list(); !strings.Contains(got, want) {
			t.Fatalf("saved preparation missing %q: %s", want, got)
		}
	}
	args["preparation"] = map[string]any{"practice": []map[string]string{{"question": "What did you own?", "gap": "Ownership unclear."}}}
	callOK(t, session, "save_interview_preparation", args)
	if got := list(); !strings.Contains(got, "Ownership unclear") || !strings.Contains(got, roundOne.Notes) {
		t.Fatalf("previous preparation was lost: %s", got)
	}
	if got := listEvents(); !reflect.DeepEqual(got, events) {
		t.Fatalf("preparation changed event records: %+v", got)
	}
	if got := readResource(t, session, "rolecall://profile"); got != profile {
		t.Fatal("preparation changed the Profile")
	}
}
