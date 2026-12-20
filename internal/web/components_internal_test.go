package web

import (
	"strings"
	"testing"
)

// All three row renderers must submit the same Application ID for a bulk move
// and label the current Application, even when drawn on their own.
func TestSelectionAcrossRowComponents(t *testing.T) {
	tpl := (&app{}).listTemplates()
	row := queueRow{App: "design/fern", Company: "Fern & Fig", Pick: true, Current: true}
	for _, name := range []string{"queue-row", "pipeline-row", "pipeline-card"} {
		t.Run(name, func(t *testing.T) {
			var out strings.Builder
			if err := tpl.ExecuteTemplate(&out, name, row); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{`data-bulk-pick`, `name="pick" value="design/fern"`, `aria-label="Select Fern &amp; Fig"`, `aria-current="true"`} {
				if strings.Count(out.String(), want) != 1 {
					t.Errorf("want one %s in %s", want, out.String())
				}
			}
		})
	}
}
