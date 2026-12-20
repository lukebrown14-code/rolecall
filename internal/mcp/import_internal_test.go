package mcp

import (
	"fmt"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func BenchmarkImportPreview(b *testing.B) {
	s, err := store.OpenWorkspace(testenv.GenerateWorkspace(b, "../../examples/workspace", 500))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	w := writerFor(s)
	for _, n := range []int{1, 10, 100} {
		in := importInput{}
		for i := 0; i < n; i++ {
			in.Rows = append(in.Rows, importRow{Title: "Engineer", Company: fmt.Sprintf("Newco %d", i), Track: "SWE", URL: fmt.Sprintf("https://new.example.test/post/%d", i)})
		}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				err := w.exclusively(b.Context(), func(w *writer) error {
					out, err := w.importApplications(in)
					if err != nil {
						return err
					}
					if len(out.Results) != n {
						b.Fatal(len(out.Results))
					}
					for i, r := range out.Results {
						if r != (importResult{Row: i + 1, Action: "create", Status: "Lead"}) {
							b.Fatal(r)
						}
					}
					return nil
				})
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
