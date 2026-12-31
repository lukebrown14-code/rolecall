package mcp

// The ad fetch_ad read, kept for capture_lead to save by reference. capture_lead makes no
// request of its own: an address a model wrote is only ever sent by fetch_ad, which a
// client can be set to ask before. The text and facts are from a web page: data, saved and
// never acted on.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

const (
	argumentAdRef    = "ad_ref"
	completenessFull = "full"
)

// keptAd is what fetch_ad keeps of one ad.
type keptAd struct {
	// Asked is the address fetch_ad was given, and URL the one the text came from.
	Asked, URL, Listing               string
	Addresses                         []string
	Text, Title, Company              string
	Posted, Closes                    string
	ClosesUnclear, Cut, ListingUnread bool
	Completeness                      string
}

// keepAd saves ad, read for asked, and returns its reference, or why there is none.
func keepAd(s *store.Store, asked string, ad sweep.Ad) (ref, warning string) {
	const paste = ": to save this ad, send its text to capture_lead as jd_markdown"
	switch {
	case ad.SignIn:
		return "", "the page asks you to sign in, so it may not be the ad, and there is no ad_ref" + paste
	case len(ad.Text) > maxMarkdown:
		return "", "the text is over " + markdownLimit + ", so there is no ad_ref" + paste
	}
	kept := keptAd{Asked: strings.TrimSpace(asked), URL: ad.URL, Listing: ad.ListingURL, Addresses: ad.Addresses, Text: ad.Text,
		Title: ad.Title, Company: ad.Company, ClosesUnclear: ad.ClosesUnclear(), Cut: ad.Cut,
		ListingUnread: ad.Unreadable != "", Completeness: ad.SavedCompleteness()}
	if sweep.IsDay(ad.Posted) {
		kept.Posted = ad.Posted
	}
	if sweep.IsDay(ad.Closes) {
		kept.Closes = ad.Closes
	}
	data, err := json.Marshal(kept)
	if err == nil {
		ref, err = s.SaveFetchedAd(data)
	}
	if err != nil {
		return "", "the ad could not be kept, so there is no ad_ref" + paste
	}
	return ref, ""
}

// useKeptAd fills in from the ad in.AdRef names: its text, how complete that is, and the
// facts the client left out. What the client gives wins. It returns what the Owner should
// be told.
func (w *writer) useKeptAd(in *captureLeadInput) ([]string, error) {
	if in.JDMarkdown != "" {
		return nil, &Error{Code: Invalid, Reason: "send ad_ref or jd_markdown, not both"}
	}
	var ad keptAd
	data, err := w.store.FetchedAd(in.AdRef)
	if err == nil {
		err = json.Unmarshal(data, &ad)
	}
	switch {
	case errors.Is(err, store.ErrNoFetchedAd):
		return nil, &Error{Code: NotFound, Reason: fmt.Sprintf("ad_ref is unknown or has expired (it lasts %s), so nothing was saved. Call fetch_ad again, or send the pasted text as jd_markdown", store.FetchedAdLife)}
	case err != nil:
		return nil, err
	}
	// The client may say the text is less than it looks, never more.
	if in.JDCompleteness == completenessFull && ad.Completeness != completenessFull {
		return nil, &Error{Code: Invalid, Reason: "leave out jd_completeness: the page did not show that this text is the whole ad"}
	}
	if in.JDCompleteness == "" {
		in.JDCompleteness = ad.Completeness
	}
	in.JDMarkdown = ad.Text
	in.from = &ad

	// The address asked for is not a correction of the one the text came from. An address
	// too long or odd to save is left as it was asked.
	if in.URL == "" || in.URL == ad.Asked {
		in.URL = ad.Asked
		if final, ok := readAddress(ad.URL); ok && len(final) <= sweep.MaxURL {
			in.URL = final
		}
	}
	if in.AggregatorURL == "" && ad.Listing != in.URL {
		in.AggregatorURL = ad.Listing
	}
	var taken []string
	take := func(key string, to *string, value string) {
		if value, _ = readText(value); *to == "" && value != "" {
			*to = value
			taken = append(taken, fmt.Sprintf("%s %q", key, value))
		}
	}
	take(keyTitle, &in.Title, ad.Title)
	take(keyCompany, &in.Company, ad.Company)
	take("posted", &in.Posted, ad.Posted)
	if !in.ClosesUnclear {
		take("closes", &in.Closes, ad.Closes)
		in.ClosesUnclear = in.Closes == "" && ad.ClosesUnclear
	}

	var notes []string
	if len(taken) > 0 {
		notes = append(notes, "taken from the page, so check them: "+strings.Join(taken, ", "))
	}
	switch {
	case ad.ListingUnread:
		notes = append(notes, "the employer's posting could not be read, so jd.md is the listing's own copy and may be partial")
	case ad.Cut:
		notes = append(notes, "the page was too large to read whole, so jd.md may be cut off")
	case in.JDCompleteness == "":
		notes = append(notes, "jd_completeness is not recorded: the page does not show that jd.md is the whole ad. Read it, and replace it with update_jd if part is missing")
	case in.JDCompleteness != completenessFull:
		notes = append(notes, "jd.md is recorded as "+in.JDCompleteness+": if the Owner has the whole ad, save it with update_jd")
	}
	return notes, nil
}
