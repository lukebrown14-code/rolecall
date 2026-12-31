package tracker_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func TestDesktopFormsDeclareLocationAndWorkArrangement(t *testing.T) {
	t.Parallel()
	tracks := []string{"SWE"}
	saved := store.Application{Track: "SWE", AdFacts: store.AdFacts{Location: "Melbourne, VIC", WorkArrangement: store.WorkHybrid}}
	edit := tracker.EditFields(saved, tracks, fieldClock)
	where, how := fieldByKey(t, edit, tracker.KeyLocation), fieldByKey(t, edit, tracker.KeyWorkArrangement)
	if where.Group != "Role" || how.Group != "Role" || where.Value != "Melbourne, VIC" || how.Value != store.WorkHybrid {
		t.Errorf("Edit fields: %+v, %+v", where, how)
	}
	if got := fieldValues(how.Choices); !reflect.DeepEqual(got, []string{"", "on-site", "hybrid", "remote"}) || how.Choices[0].Label != "not recorded" || how.Choices[1].Label != "On-site" {
		t.Errorf("Work arrangement choices = %+v", how.Choices)
	}
	if err := how.Check("office"); err == nil {
		t.Error("Work arrangement accepted office")
	}
	if err := how.Check(""); err != nil {
		t.Errorf("Work arrangement refused none: %v", err)
	}
	// They sit in the Role group, before the Next step, as the design draws them.
	layout := fieldLayout(edit)
	if slices.Index(layout, "work_arrangement/Work arrangement/Role") > slices.Index(layout, "next_step_at/When/Next step") {
		t.Errorf("layout %q", layout)
	}
}

func TestAddAnswersCarryLocationAndWorkArrangementToTheStore(t *testing.T) {
	t.Parallel()
	typed := map[tracker.FieldKey]string{tracker.KeyTitle: "Engineer", tracker.KeyCompany: "Acme", tracker.KeyTrack: "SWE",
		tracker.KeyLocation: "  Melbourne, VIC ", tracker.KeyWorkArrangement: "hybrid"}
	create := tracker.ReadAnswers(func(k tracker.FieldKey) string { return typed[k] }, fieldWed).CreateFields()
	if create.Location != "Melbourne, VIC" || create.WorkArrangement != "hybrid" {
		t.Errorf("CreateFields = %+v", create)
	}
	// A form without the two fields writes neither.
	create = tracker.ReadAnswers(func(tracker.FieldKey) string { return "" }, fieldWed).CreateFields()
	if create.Location != "" || create.WorkArrangement != "" {
		t.Errorf("CreateFields = %+v", create)
	}
}

func TestEditPlanCarriesLocationAndWorkArrangement(t *testing.T) {
	t.Parallel()
	saved := store.Application{Title: "Engineer", Company: "Acme", Track: "SWE", Status: store.StatusLead,
		AdFacts: store.AdFacts{Location: "Melbourne, VIC", WorkArrangement: store.WorkHybrid}}
	plan := func(typed map[tracker.FieldKey]string) (tracker.EditPlan, []tracker.EditError) {
		return editFormOf(saved, typed).Plan(saved, "", []string{"SWE"}, fieldClock)
	}
	if p, refused := plan(nil); len(refused) > 0 || !p.Empty() {
		t.Errorf("an untouched form plans %+v, %v", p, refused)
	}
	p, refused := plan(map[tracker.FieldKey]string{tracker.KeyLocation: " Sydney, NSW ", tracker.KeyWorkArrangement: "remote"})
	if len(refused) > 0 || !reflect.DeepEqual(p.Patch.Scalars, map[string]string{"location": "Sydney, NSW", "work_arrangement": "remote"}) {
		t.Errorf("plan = %+v, %v", p.Patch.Scalars, refused)
	}
	// Only what changed is written.
	p, _ = plan(map[tracker.FieldKey]string{tracker.KeyWorkArrangement: "on-site"})
	if !reflect.DeepEqual(p.Patch.Scalars, map[string]string{"work_arrangement": "on-site"}) {
		t.Errorf("plan = %+v", p.Patch.Scalars)
	}
	// Clearing writes an empty value, which reads as not recorded.
	p, _ = plan(map[tracker.FieldKey]string{tracker.KeyLocation: "", tracker.KeyWorkArrangement: ""})
	if !reflect.DeepEqual(p.Patch.Scalars, map[string]string{"location": "", "work_arrangement": ""}) {
		t.Errorf("plan = %+v", p.Patch.Scalars)
	}
	if _, refused := plan(map[tracker.FieldKey]string{tracker.KeyWorkArrangement: "office"}); len(refused) != 1 || refused[0].Key != tracker.KeyWorkArrangement {
		t.Errorf("refused = %+v", refused)
	}
}

// An Edit of the two fields is undone byte for byte, as every Edit is: the record reads as it
// did, and no other file changes.
func TestEditOfLocationAndWorkArrangementIsUndoneByteForByte(t *testing.T) {
	t.Parallel()
	for name, extra := range map[string]string{
		"keys added":    editExtra,
		"keys replaced": editExtra + "location: Melbourne\nwork_arrangement: hybrid\n",
	} {
		t.Run(name, func(t *testing.T) {
			b := newMoveBench(t)
			b.add("role", store.StatusApplied, extra, "jd.md", "sent/jd.md", "out/Resume.pdf")
			meta, files := b.meta("role"), b.files()
			plan := &tracker.EditPlan{Patch: tracker.EditPatch{Scalars: map[string]string{"location": "Perth, WA", "work_arrangement": "remote"}}}
			if wrote, err := b.saveEdit("role", plan); !wrote || err != nil {
				t.Fatalf("SaveEdit = %v, %v", wrote, err)
			}
			a := b.read("role")
			if a.Location != "Perth, WA" || a.WorkArrangement != store.WorkRemote {
				t.Fatalf("saved %q, %q", a.Location, a.WorkArrangement)
			}
			if u := b.undo1(); !u.Edit || !u.Wrote || u.Changed {
				t.Errorf("Undone = %+v", u)
			}
			if got := b.meta("role"); got != meta {
				t.Errorf("meta.yml is\n%s\nwant\n%s", got, meta)
			}
			if got := b.files(); got != files {
				t.Errorf("the undo changed another file:\n%s\nwant\n%s", got, files)
			}
		})
	}
}
