package screens

import (
	"strings"
	"testing"
)

// Both row renderers must submit the same Application ID for a bulk move.
func TestSelectionAcrossRowComponents(t *testing.T) {
	tpl := (&app{}).listTemplates()
	for name, test := range map[string]struct {
		data any
		want []string
	}{
		"queue-row": {queueRow{App: "design/fern", Company: "Fern & Fig", Pick: true},
			[]string{`data-mark="ink" aria-hidden="true">FF</span>`, `name="pick" value="design/fern"`, `aria-label="Select Fern &amp; Fig"`}},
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

func TestCompanyMark(t *testing.T) {
	for name, want := range map[string]string{"Blue Fig via Northgate Talent": "BF", "Élan": "É", "港湾 鉄道": "港鉄", "Studio 42": "S4", "...": "·"} {
		if got := companyMark(name); got != want {
			t.Errorf("companyMark(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestCompanyMotif(t *testing.T) {
	for _, name := range []string{"Paperbark Software", "Tidewater Analytics", "Ironbark Energy"} {
		if companyMotif(name) != companyMotif(strings.ToUpper(name)+" via Recruitment") {
			t.Errorf("mark changed for %s", name)
		}
	}
	if companyMotif("Paperbark Software") == companyMotif("Ironbark Energy") {
		t.Error("example employers should have distinct marks")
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
