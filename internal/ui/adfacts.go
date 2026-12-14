package ui

import (
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// closesUnclearText is a close date the ad did not let the Sweep read.
const closesUnclearText = "date unclear"

// adFactRow is one detail row of what the ad says, with an optional warning under it.
type adFactRow struct{ label, value, warn string }

// adFactRows are the detail rows of the ad's own facts, each only when the ad says.
func (m model) adFactRows(a store.Application) []adFactRow {
	var rows []adFactRow
	if a.Recruiter != "" {
		rows = append(rows, adFactRow{label: "RECRUITER", value: a.Recruiter + " · for " + a.Company})
	}
	if t := app.TermText(a.AdFacts); t != "" {
		rows = append(rows, adFactRow{label: "TYPE", value: t})
	}
	if pay, warn := app.PayText(a.AdFacts, m.payFX); pay != "" || warn != "" {
		rows = append(rows, adFactRow{label: "PAY", value: pay, warn: warn})
	}
	if a.Sponsorship != "" {
		rows = append(rows, adFactRow{label: "SPONSORSHIP", value: a.Sponsorship})
	}
	if a.JDCompleteness != "" {
		v := a.JDCompleteness
		if v == store.JDBlurb {
			v = app.AdBadgeBlurbText
		}
		rows = append(rows, adFactRow{label: "AD", value: v})
	}
	if a.AddedBy != "" || a.SearchQuery != "" {
		parts := []string{}
		if a.AddedBy != "" {
			parts = append(parts, a.AddedBy)
		}
		if a.SearchQuery != "" {
			parts = append(parts, strconv.Quote(a.SearchQuery))
		}
		rows = append(rows, adFactRow{label: "ADDED BY", value: strings.Join(parts, " · ")})
	}
	if a.Listing != "" || a.ListingChecked != "" {
		parts := []string{}
		if a.Listing != "" {
			parts = append(parts, a.Listing)
		}
		if a.ListingChecked != "" {
			parts = append(parts, "checked "+a.ListingChecked)
		}
		rows = append(rows, adFactRow{label: "LISTING", value: strings.Join(parts, " · ")})
	}
	return rows
}

// adBadges are a row's badges against the Owner's visa (app.AdBadges).
func (m model) adBadges(a store.Application) []app.AdBadge { return app.AdBadges(a, m.visa) }
