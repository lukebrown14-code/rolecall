package ui

import (
	"time"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// postedAge is a posting age as a row shows it (app.PostedAge).
func postedAge(a store.Application, now time.Time) string { return app.PostedAge(a, now) }

// ageWarning is what max_posting_age_days says of a Lead (app.AgeWarning).
func ageWarning(a store.Application, rules store.SearchRules, now time.Time) string {
	return app.AgeWarning(a, rules, now)
}

// filterReasonLabel is a filter_reason as the Owner reads it.
func filterReasonLabel(reason string) string { return app.FilterReasonLabel(reason) }
