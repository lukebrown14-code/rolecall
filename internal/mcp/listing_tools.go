package mcp

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// Why check_listings did not check an Application, or did not record what it found, beyond
// the reasons a fetch itself gives.
const (
	reasonNotALead  = "not_a_lead"
	reasonNoURL     = "no_url"
	reasonChanged   = "changed"
	reasonNotSaved  = "write_failed"
	reasonCancelled = "cancelled"
	// reasonUnconfirmed is a result that was written.
	reasonUnconfirmed = "saved_but_disk_did_not_confirm"
)

type checkListingsInput struct {
	IDs []string `json:"ids,omitempty" jsonschema:"the Leads to check, as Application ids; leave out to check every Lead with an ad address"`
}

// listingRow is what check_listings found for one Application. Nothing in it comes from
// the page that was fetched.
type listingRow struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Company string `json:"company,omitempty"`
	State   string `json:"state" jsonschema:"live, gone, closed or unchecked"`
	Reason  string `json:"reason,omitempty" jsonschema:"why it is unchecked and nothing was written; for another state, what to know of the write that was made"`
}

type checkListingsOutput struct {
	Live      int          `json:"live"`
	Gone      int          `json:"gone"`
	Closed    int          `json:"closed"`
	Unchecked int          `json:"unchecked"`
	Listings  []listingRow `json:"listings"`
}

// listingCheck is one ad to fetch and the row its result goes in.
type listingCheck struct {
	row         int
	url, before string // before is the day it was last checked, "" never.
}

// listingTools is docs/reference/mcp.md's check_listings. It takes the writer's turn only for each
// write, never while it fetches.
func listingTools(w *writer, web sweep.Fetcher) []Tool {
	// One run at a time: parallel runs would hurry the same sites.
	running := make(chan struct{}, 1)
	return []Tool{NewTool("check_listings", "Fetch each Lead's ad and record whether it is still up: listing (live, gone or closed) and listing_checked. "+
		"An ad that cannot be read (a login wall, a 403, a timeout and so on) is unchecked and nothing is written. Takes a minute or more for many Leads. "+
		"Dismisses nothing: call check_rules next and show the Owner before apply_rules.", RecordsWeb,
		func(ctx context.Context, in checkListingsInput) (checkListingsOutput, error) {
			out := checkListingsOutput{Listings: []listingRow{}}
			select {
			case running <- struct{}{}:
				defer func() { <-running }()
			case <-ctx.Done():
				return out, &Error{Code: ExternalFailed, Reason: "the call was cancelled before anything was fetched"}
			}
			checks, err := w.listingsToCheck(in.IDs, &out)
			if err != nil {
				return out, err
			}
			links := make([]string, len(checks))
			for i, c := range checks {
				links[i] = c.url
			}
			web.CheckListings(ctx, links, sweep.ListingLimits{}, func(i int, found sweep.ListingCheck) {
				row := &out.Listings[checks[i].row]
				row.State, row.Reason = found.State, found.Reason
				if found.State != sweep.ListingUnchecked {
					if reason := w.recordListing(ctx, row.ID, checks[i].url, found.State); reason != "" {
						row.Reason = reason
						if reason != reasonUnconfirmed {
							row.State = sweep.ListingUnchecked
						}
					}
				}
			})
			for _, row := range out.Listings {
				switch row.State {
				case sweep.ListingLive:
					out.Live++
				case sweep.ListingGone:
					out.Gone++
				case sweep.ListingClosed:
					out.Closed++
				default:
					out.Unchecked++
				}
			}
			return out, nil
		})}
}

// listingsToCheck fills out with a row for each id, or for each Lead with an ad address,
// and returns the ads to fetch, those checked longest ago first, so that runs the time
// limit cuts short still get round to every one.
func (w *writer) listingsToCheck(ids []string, out *checkListingsOutput) ([]listingCheck, error) {
	if len(ids) == 0 {
		apps, err := w.store.Scan()
		if err != nil {
			return nil, err
		}
		for _, a := range apps {
			if a.Malformed == nil && a.Status == store.StatusLead && isWebAddress(a.URL) {
				ids = append(ids, applicationID(w.store.Root(), a.Folder))
			}
		}
	}
	var checks []listingCheck
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		row := listingRow{ID: id, State: sweep.ListingUnchecked}
		a, err := w.application(id)
		switch {
		case err != nil:
			row.Reason = string(toError(err).Code)
		default:
			row.Title, row.Company = a.Title, a.Company
			switch {
			case a.Status != store.StatusLead:
				row.Reason = reasonNotALead
			case !isWebAddress(a.URL):
				row.Reason = reasonNoURL
			default:
				checks = append(checks, listingCheck{row: len(out.Listings), url: a.URL, before: a.ListingChecked})
			}
		}
		out.Listings = append(out.Listings, row)
	}
	slices.SortStableFunc(checks, func(a, b listingCheck) int { return cmp.Compare(a.before, b.before) })
	return checks, nil
}

// recordListing writes what was found for the Lead id, whose ad was fetched from url. It
// returns "" when it did, and otherwise why not, or that the disk did not confirm it.
func (w *writer) recordListing(ctx context.Context, id, url, state string) string {
	same := false
	err := w.exclusively(ctx, func(w *writer) error {
		// Read again: the folder may have moved, gone or become a link while the ad was fetched.
		a, err := w.application(id)
		if err != nil {
			return nil
		}
		same, err = w.store.RecordListing(a.Folder, url, state, store.Today(time.Now()))
		return err
	})
	switch {
	case errors.Is(err, errWriteCancelled):
		return reasonCancelled
	case store.Made(err):
		return reasonUnconfirmed
	case err != nil:
		return reasonNotSaved
	case !same:
		return reasonChanged
	}
	return ""
}

func isWebAddress(address string) bool {
	return strings.HasPrefix(address, "http://") || strings.HasPrefix(address, "https://")
}
