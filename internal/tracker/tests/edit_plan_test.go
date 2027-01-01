package tracker_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func editFormOf(a store.Application, typed map[tracker.FieldKey]string) tracker.EditForm {
	opened := map[tracker.FieldKey]string{}
	for _, f := range tracker.EditFields(a, []string{"SWE"}, fieldClock) {
		opened[f.Key] = f.Value
	}
	sent := map[tracker.FieldKey]string{}
	for k, v := range opened {
		sent[k] = v
	}
	for k, v := range typed {
		sent[k] = v
	}
	form := tracker.EditForm{Opened: opened, Typed: sent, PeopleWas: tracker.ContactsRevision(a.Contacts)}
	for _, c := range a.Contacts {
		form.People = append(form.People, tracker.PersonInput{Was: c, Name: c.Name, Role: c.Role, Reach: c.Reach()})
	}
	return form
}

func TestEditPlanUsesOneDayForRelativeDates(t *testing.T) {
	t.Parallel()
	saved := store.Application{Track: "SWE", Status: store.StatusLead}
	form := editFormOf(saved, map[tracker.FieldKey]string{tracker.KeyCloses: "tomorrow", tracker.KeyNextAt: "tomorrow"})
	day := fieldWed
	clock := func() time.Time {
		today := day
		day = day.AddDate(0, 0, 1)
		return today
	}
	plan, refused := form.Plan(saved, "", []string{"SWE"}, clock)
	if len(refused) != 0 || plan.Patch.NextStep == nil || plan.Patch.NextStep.To == nil {
		t.Fatalf("plan = %+v, refused = %v", plan, refused)
	}
	want := fieldWed.AddDate(0, 0, 1).Format(time.DateOnly)
	if closes, at := plan.Patch.Scalars["closes"], plan.Patch.NextStep.To.At; closes != want || at != want {
		t.Fatalf("closes = %q, next step = %q, want both %q", closes, at, want)
	}
}

func TestEditPlanPreservesConcurrentAndUnknownValues(t *testing.T) {
	t.Parallel()
	saved := store.Application{Title: "Engineer", Track: "SWE", Status: store.StatusLead}
	form := editFormOf(saved, map[tracker.FieldKey]string{tracker.KeyTitle: "Senior Engineer"})
	saved.Track = "New track"
	saved.WorkArrangement = "custom"
	saved.NextStep = &store.NextStep{At: "2026-11-25", What: "Call"}
	saved.Contacts = []store.Contact{{Name: "Alex"}}
	plan, refused := form.Plan(saved, "", []string{"SWE"}, fieldClock)
	want := tracker.EditPatch{Scalars: map[string]string{"title": "Senior Engineer"}}
	if len(refused) > 0 || !reflect.DeepEqual(plan.Patch, want) {
		t.Fatalf("patch = %+v, refused = %v", plan.Patch, refused)
	}
}
