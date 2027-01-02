package screens

import (
	"strings"
	"testing"
)

// A row submits its Application's ID for a bulk action.
func TestARowTicksItsOwnApplication(t *testing.T) {
	tpl := (&app{}).listTemplates()
	for name, test := range map[string]struct {
		data any
		want []string
	}{
		"register-row": {registerRow{App: "design/fern", Company: "Fern & Fig", Ticks: true},
			[]string{`data-tick value="design/fern"`, `aria-label="Tick Fern &amp; Fig"`}},
	} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			if err := tpl.ExecuteTemplate(&out, name, test.data); err != nil {
				t.Fatal(err)
			}
			for _, want := range test.want {
				if strings.Count(out.String(), want) != 1 {
					t.Errorf("want one %s in %s", want, out.String())
				}
			}
		})
	}
}

// The list and Add handlers share these templates. A missing definition can
// leave a blank frame block even when parsing the outer page succeeds.
func TestListDialogsAndRecordControlsLoadTogether(t *testing.T) {
	tpl := (&app{}).listTemplates()
	for _, name := range []string{
		"add-lead", "bulk-dialog", "round", "close-search", "register",
		"record-body", "record-form", "edit-dialog", "move-dialog",
	} {
		part := tpl.Lookup(name)
		if part == nil || strings.TrimSpace(part.Tree.Root.String()) == "" {
			t.Errorf("missing or empty template %q", name)
		}
	}
}
