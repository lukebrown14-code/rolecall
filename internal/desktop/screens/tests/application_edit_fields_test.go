package screens_test

import (
	"slices"
	"strings"
	"testing"
)

// The Edit dialog shows Location and Work arrangement in its Role group, as the design's
// Edit does (SCHEMA.md → Who may change what, Desktop app).

// editWhere is editMeta with the two keys saved, a comment after one as a hand edit leaves it.
var editWhere = strings.Replace(editMeta, "closes: 2026-12-01\n",
	"closes: 2026-12-01\nlocation: Melbourne   # from the ad\nwork_arrangement: hybrid\n", 1)

func TestEditShowsLocationAndWorkArrangementInTheRoleGroup(t *testing.T) {
	t.Parallel()
	m := editStart(t, editWhere)
	e := m.edit("acme")
	if e.form.Get("location") != "Melbourne" || e.form.Get("work_arrangement") != "hybrid" {
		t.Errorf("the form opens with %q and %q", e.form.Get("location"), e.form.Get("work_arrangement"))
	}
	// What each opened with travels beside it, so a save writes only what changed.
	if e.form.Get("was_location") != "Melbourne" || e.form.Get("was_work_arrangement") != "hybrid" {
		t.Errorf("the form does not carry what they opened with: %v", e.form)
	}
	role := between(t, e.page, "<legend>Role</legend>", "</fieldset>")
	for _, want := range []string{`<label for="edit-location">Location</label>`, `<label for="edit-work_arrangement">Work arrangement</label>`,
		`<option value="hybrid" selected>Hybrid</option>`, `<option value="on-site">On-site</option>`, `<option value="remote">Remote</option>`,
		`<option value="">not recorded</option>`} {
		if !strings.Contains(role, want) {
			t.Errorf("the Role group lacks %q", want)
		}
	}
	if strings.Index(role, `name="location"`) < strings.Index(role, `name="cover_letter_requirement"`) {
		t.Errorf("Location sits before the Cover letter requirement, not after the role's last field")
	}
	// Not offered where nothing is saved to show: a fresh Application opens them empty.
	bare := editStart(t, editMeta).edit("acme")
	if bare.form.Get("location") != "" || bare.form.Get("work_arrangement") != "" {
		t.Errorf("an Application with neither opens with %q and %q", bare.form.Get("location"), bare.form.Get("work_arrangement"))
	}
}

// Every save changes only the lines of what was edited; Undo puts every byte back.
func TestEditSavesLocationAndWorkArrangementAndUndoRestoresThem(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		from string
		edit func(e *editing) *editing
		want []string
	}{
		"location": {editWhere, func(e *editing) *editing { return e.set("location", "  Sydney, NSW ") },
			[]string{"location: Melbourne   # from the ad", `location: "Sydney, NSW"   # from the ad`}},
		"work arrangement": {editWhere, func(e *editing) *editing { return e.set("work_arrangement", "remote") },
			[]string{"work_arrangement: hybrid", `work_arrangement: "remote"`}},
		"both added": {editMeta, func(e *editing) *editing { return e.set("location", "Perth", "work_arrangement", "on-site") },
			[]string{"status_log:", "location: \"Perth\"\nwork_arrangement: \"on-site\"\nstatus_log:"}},
		"both cleared": {editWhere, func(e *editing) *editing { return e.set("location", "", "work_arrangement", "") },
			[]string{"location: Melbourne   # from the ad\nwork_arrangement: hybrid\n", "location: \"\"   # from the ad\nwork_arrangement: \"\"\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := editStart(t, c.from)
			out := c.edit(m.edit("acme")).save()
			says(t, out, "Acme", "Saved", `aria-label="Undo Acme · Edited"`)
			m.wantMeta(replaced(t, c.from, c.want...))
			says(t, m.undo(out), "Undone · Acme · Edited")
			m.wantMeta(c.from)
		})
	}
}

func TestEditWithLocationAndWorkArrangementUntouchedWritesNothing(t *testing.T) {
	t.Parallel()
	m := editStart(t, editWhere)
	says(t, m.edit("acme").set("company", "Globex").save(), "Saved")
	m.wantMeta(replaced(t, editWhere, "company: Acme", `company: "Globex"`))
	// Left alone, they are not rewritten: the comment after location stays.
	if !strings.Contains(m.meta("acme"), "location: Melbourne   # from the ad\nwork_arrangement: hybrid\n") {
		t.Errorf("an untouched Location or Work arrangement was rewritten:\n%s", m.meta("acme"))
	}
}

// A refused value keeps what was typed, marks its field, and writes nothing.
func TestEditRefusesAWorkArrangementAndKeepsEverythingTyped(t *testing.T) {
	t.Parallel()
	m := editStart(t, editWhere)
	e := m.edit("acme").set("company", "Globex", "location", "Brisbane", "work_arrangement", "office")
	out := e.save()
	says(t, out, "Work arrangement is not one of the choices", "data-draft")
	if !strings.Contains(between(t, out, `id="edit-work_arrangement"`, ">"), `aria-invalid="true"`) {
		t.Errorf("Work arrangement is not marked:\n%s", out)
	}
	again := m.readForm(out)
	for key, want := range e.form {
		if got := again.form[key]; !slices.Equal(got, want) {
			t.Errorf("%s came back as %q, typed %q", key, got, want)
		}
	}
	if !strings.Contains(out, `<option value="office" selected>office</option>`) {
		t.Errorf("the refused choice is not shown as chosen:\n%s", out)
	}
	m.wantMeta(editWhere)
}

func TestEditEscapesAHostileLocation(t *testing.T) {
	t.Parallel()
	m := editStart(t, editWhere)
	out := m.edit("acme").set("location", `"><script>alert(1)</script>`, "work_arrangement", "office").save()
	if strings.Contains(out, "<script>alert(1)") {
		t.Errorf("a typed Location is drawn raw:\n%s", out)
	}
}
