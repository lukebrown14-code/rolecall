package main

import (
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// AUD-012: a slow one-time import says what it is doing, without a line per Application;
// one that finishes within the quiet time says nothing.

func importRun(report func(store.ImportProgress), now *time.Time) {
	report(store.ImportProgress{Step: store.ImportCopying})
	for i := range 500 {
		report(store.ImportProgress{Step: store.ImportApplications, Done: i, Total: 500})
		*now = now.Add(5 * time.Millisecond)
	}
	report(store.ImportProgress{Step: store.ImportApplications, Done: 500, Total: 500})
	report(store.ImportProgress{Step: store.ImportChecking})
	report(store.ImportProgress{Step: store.ImportChecking})
	report(store.ImportProgress{Step: store.ImportDone})
}

func TestImportProgressReportsEachStepAndAtMostOneCountASecond(t *testing.T) {
	var out strings.Builder
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	importRun(importProgress(&out, 0, func() time.Time { return now }), &now)
	want := "Importing this Workspace into rolecall.sqlite. This happens once.\n" +
		"Copying its files…\n" +
		"Imported 0 of 500 Applications\n" +
		"Imported 200 of 500 Applications\n" +
		"Imported 400 of 500 Applications\n" +
		"Imported 500 of 500 Applications\n" +
		"Checking the import…\n"
	if out.String() != want {
		t.Fatalf("progress:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestImportProgressIsQuietForAQuickImport(t *testing.T) {
	var out strings.Builder
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	importRun(importProgress(&out, time.Hour, func() time.Time { return now }), &now)
	if out.Len() != 0 {
		t.Fatalf("a quick import wrote:\n%s", out.String())
	}
}

func TestImportProgressSpeaksUpWhenTheQuietTimePasses(t *testing.T) {
	var out strings.Builder
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	r := newImportReporter(&out, time.Hour, func() time.Time { return now })
	r.report(store.ImportProgress{Step: store.ImportCopying})
	r.speak() // what the quiet timer does
	r.report(store.ImportProgress{Step: store.ImportApplications, Done: 0, Total: 2})
	r.report(store.ImportProgress{Step: store.ImportDone})
	r.report(store.ImportProgress{Step: store.ImportChecking})
	want := "Importing this Workspace into rolecall.sqlite. This happens once.\nCopying its files…\nImported 0 of 2 Applications\n"
	if out.String() != want {
		t.Fatalf("progress:\n%s\nwant:\n%s", out.String(), want)
	}
}
