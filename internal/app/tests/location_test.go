package app_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Desktop app's Add and Edit declare Location and Work arrangement; the base forms
// (AddFields and EditFields) do not include them.
func TestDesktopFormsDeclareLocationAndWorkArrangement(t *testing.T) {
	tracks := []string{"SWE"}
	for _, f := range [][]app.Field{app.AddFields(tracks, fieldClock), app.EditFields(store.Application{Track: "SWE"}, tracks, fieldClock)} {
		if slices.ContainsFunc(f, func(f app.Field) bool { return f.Key == app.KeyLocation || f.Key == app.KeyWorkArrangement }) {
			t.Error("the base form gained a location field")
		}
	}
	add := app.DesktopAddFields(tracks, fieldClock)
	if got := fieldLayout(add)[len(add)-3:]; !reflect.DeepEqual(got, []string{"location/Location/", "work_arrangement/Work arrangement/", "cover_letter_requirement/Cover letter requirement/"}) {
		t.Errorf("Add ends with %q", got)
	}
	saved := store.Application{Track: "SWE", AdFacts: store.AdFacts{Location: "Melbourne, VIC", WorkArrangement: store.WorkHybrid}}
	edit := app.DesktopEditFields(saved, tracks, fieldClock)
	where, how := fieldByKey(t, edit, app.KeyLocation), fieldByKey(t, edit, app.KeyWorkArrangement)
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
	typed := map[app.FieldKey]string{app.KeyTitle: "Engineer", app.KeyCompany: "Acme", app.KeyTrack: "SWE",
		app.KeyLocation: "  Melbourne, VIC ", app.KeyWorkArrangement: "hybrid"}
	create := app.ReadAnswers(func(k app.FieldKey) string { return typed[k] }, fieldWed).CreateFields()
	if create.Location != "Melbourne, VIC" || create.WorkArrangement != "hybrid" {
		t.Errorf("CreateFields = %+v", create)
	}
	// A form without the two fields writes neither.
	create = app.ReadAnswers(func(app.FieldKey) string { return "" }, fieldWed).CreateFields()
	if create.Location != "" || create.WorkArrangement != "" {
		t.Errorf("CreateFields = %+v", create)
	}
}

func editFormOf(a store.Application, typed map[app.FieldKey]string) app.EditForm {
	opened := map[app.FieldKey]string{}
	for _, f := range app.DesktopEditFields(a, []string{"SWE"}, fieldClock) {
		opened[f.Key] = f.Value
	}
	sent := map[app.FieldKey]string{}
	for k, v := range opened {
		sent[k] = v
	}
	for k, v := range typed {
		sent[k] = v
	}
	return app.EditForm{Opened: opened, Typed: sent}
}

func TestEditPlanCarriesLocationAndWorkArrangement(t *testing.T) {
	saved := store.Application{Title: "Engineer", Company: "Acme", Track: "SWE", Status: store.StatusLead,
		AdFacts: store.AdFacts{Location: "Melbourne, VIC", WorkArrangement: store.WorkHybrid}}
	plan := func(typed map[app.FieldKey]string) (app.EditPlan, []app.EditError) {
		return editFormOf(saved, typed).Plan(saved, "", []string{"SWE"}, fieldClock)
	}
	if p, refused := plan(nil); len(refused) > 0 || !p.Empty() {
		t.Errorf("an untouched form plans %+v, %v", p, refused)
	}
	p, refused := plan(map[app.FieldKey]string{app.KeyLocation: " Sydney, NSW ", app.KeyWorkArrangement: "remote"})
	if len(refused) > 0 || !reflect.DeepEqual(p.Patch.Scalars, map[string]string{"location": "Sydney, NSW", "work_arrangement": "remote"}) {
		t.Errorf("plan = %+v, %v", p.Patch.Scalars, refused)
	}
	// Only what changed is written.
	p, _ = plan(map[app.FieldKey]string{app.KeyWorkArrangement: "on-site"})
	if !reflect.DeepEqual(p.Patch.Scalars, map[string]string{"work_arrangement": "on-site"}) {
		t.Errorf("plan = %+v", p.Patch.Scalars)
	}
	// Clearing writes an empty value, which reads as not recorded.
	p, _ = plan(map[app.FieldKey]string{app.KeyLocation: "", app.KeyWorkArrangement: ""})
	if !reflect.DeepEqual(p.Patch.Scalars, map[string]string{"location": "", "work_arrangement": ""}) {
		t.Errorf("plan = %+v", p.Patch.Scalars)
	}
	if _, refused := plan(map[app.FieldKey]string{app.KeyWorkArrangement: "office"}); len(refused) != 1 || refused[0].Key != app.KeyWorkArrangement {
		t.Errorf("refused = %+v", refused)
	}
}

// An Edit of the two fields is undone byte for byte, as every Edit is: comments, an
// unknown key and the spacing around the old value come back.
func TestEditOfLocationAndWorkArrangementIsUndoneByteForByte(t *testing.T) {
	for name, extra := range map[string]string{
		"keys added":    editExtra,
		"keys replaced": editExtra + "location:   Melbourne   # head office\nwork_arrangement: hybrid # per the ad\n",
	} {
		t.Run(name, func(t *testing.T) {
			b := newMoveBench(t)
			b.add("role", store.StatusApplied, extra, "jd.md", "sent/jd.md", "out/Resume.pdf")
			meta, tree := b.meta("role"), b.tree()
			plan := &app.EditPlan{Patch: app.EditPatch{Scalars: map[string]string{"location": "Perth, WA", "work_arrangement": "remote"}}}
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
			if got := b.tree(); got != tree {
				t.Errorf("the undo changed another file:\n%s\nwant\n%s", got, tree)
			}
		})
	}
}
