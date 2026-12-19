package main

import (
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// AUD-012: the one-time import says what it is doing, without a line per Application.
func TestImportProgressReportsEachStepAndAtMostOneCountASecond(t *testing.T) {
	var out strings.Builder
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	report := importProgress(&out, func() time.Time { return now })
	report(store.ImportProgress{Step: store.ImportCopying})
	for i := range 500 {
		report(store.ImportProgress{Step: store.ImportApplications, Done: i, Total: 500})
		now = now.Add(5 * time.Millisecond)
	}
	report(store.ImportProgress{Step: store.ImportApplications, Done: 500, Total: 500})
	report(store.ImportProgress{Step: store.ImportChecking})
	report(store.ImportProgress{Step: store.ImportChecking})
	want := "Importing this Workspace into rolecall.sqlite. This happens once. Copying its files…\n" +
		"Imported 0 of 500 Applications\n" +
		"Imported 200 of 500 Applications\n" +
		"Imported 400 of 500 Applications\n" +
		"Imported 500 of 500 Applications\n" +
		"Checking the import…\n"
	if out.String() != want {
		t.Fatalf("progress:\n%s\nwant:\n%s", out.String(), want)
	}
}
