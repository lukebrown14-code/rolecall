package screens

import (
	"strings"
	"testing"
)

// All three row renderers must submit the same Application ID for a bulk move
// and label the current Application, even when drawn on their own.
func TestSelectionAcrossRowComponents(t *testing.T) {
	tpl := (&app{}).listTemplates()
	row := queueRow{App: "design/fern", Company: "Fern & Fig", Pick: true, Current: true}
	for _, name := range []string{"queue-row", "pipeline-table", "pipeline-card"} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			var data any = row
			if name == "pipeline-table" {
				data = pipelineTable{Rows: []queueRow{row}}
			}
			if err := tpl.ExecuteTemplate(&out, name, data); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{`data-mark="ink" aria-hidden="true">FF</span>`, `data-bulk-pick`, `name="pick" value="design/fern"`, `aria-label="Select Fern &amp; Fig"`, `aria-current="true"`} {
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
		"queue-add", "add-lead", "add-selected", "bulk-dialog", "today-dashboard",
		"record-actions", "record-edit", "record-facts", "edit-dialog", "move-dialog",
		"application-events", "open-in-editor",
	} {
		part := tpl.Lookup(name)
		if part == nil || strings.TrimSpace(part.Tree.Root.String()) == "" {
			t.Errorf("missing or empty template %q", name)
		}
	}
}
