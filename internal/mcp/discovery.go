package mcp

import (
	"context"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

const (
	discoveryExcluded = "excluded"
	discoverySkipped  = "skipped"
	discoveryReview   = "review"
	listingIncomplete = "incomplete"
	listingLive       = "live"
	listingUnverified = "unverified"
)

type discoveryInput struct {
	ListingStatus       string         `json:"listing_status,omitempty" jsonschema:"Observed listing status: live, expired, inaccessible, incomplete or unverified. Supply for Harness searches."`
	RememberSkip        *bool          `json:"remember_skip,omitempty" jsonschema:"Record skipped and excluded ads by default. Set false to opt out for this call"`
	PreferencesRevision store.Revision `json:"preferences_revision,omitempty" jsonschema:"Current Track preference revision when checking hard criteria"`
	Required            string         `json:"required,omitempty" jsonschema:"met, unmet or unknown for all Required criteria"`
	DealBreaker         string         `json:"deal_breaker,omitempty" jsonschema:"present, absent or unknown for any Deal-breaker"`

	OneOff     *store.DiscoveryThresholds `json:"one_off,omitempty" jsonschema:"Replace thresholds for this candidate only on explicit Owner request"`
	Ad         captureLeadInput           `json:"ad"`
	Assessment store.RoleAssessment       `json:"assessment"`
}
type discoveryResult struct {
	ListingStatus string `json:"listing_status,omitempty"`
	PreviousSkip  string `json:"previous_skip,omitempty"`
	Decision      string `json:"decision"`
	ID            string `json:"id,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

func (w *writer) discoverLead(in discoveryInput) (discoveryResult, error) {
	ad := in.Ad
	var out discoveryResult
	switch in.ListingStatus {
	case "", listingLive, "expired", "inaccessible", listingIncomplete, listingUnverified:
	default:
		return out, &Error{Code: Invalid, Reason: "listing_status must be live, expired, inaccessible, incomplete or unverified"}
	}
	keys, err := w.captureFields(ad)
	if err != nil {
		return out, err
	}
	same, why, err := w.savedAlready(keys, ad.JDMarkdown)
	if err != nil {
		return out, err
	}
	if same != "" {
		return discoveryResult{Decision: "duplicate", ID: applicationID(w.store.Root(), same), Reason: why, ListingStatus: in.ListingStatus}, nil
	}
	prefs, err := w.store.SearchPreferences(ad.Track)
	if err != nil {
		return out, preferenceError(err)
	}
	out, err = w.decideDiscovery(in, keys, prefs)
	if out.ListingStatus == "" {
		out.ListingStatus = in.ListingStatus
	}
	if err != nil || out.Decision == "saved" {
		return out, err
	}
	skip := ad.skipRecord()
	if (in.RememberSkip == nil || *in.RememberSkip) && (out.Decision == discoveryExcluded || out.Decision == discoverySkipped) {
		skip.Reason = out.Reason
		skip.PreferencesRevision = prefs.Revision
		if in.OneOff != nil {
			// A temporary threshold must never match a later search with saved preferences.
			skip.PreferencesRevision = store.RevisionOf([]byte(string(prefs.Revision) + ":" + in.OneOff.MinimumFit.String() + ":" + in.OneOff.MinimumInterest.String()))
		}
	}
	previous, err := w.store.DiscoverySkip(skip, ad.JDMarkdown)
	out.PreviousSkip = previous.Reason
	return out, err
}

func (ad captureLeadInput) skipRecord() store.SkippedAd {
	return store.SkippedAd{Track: ad.Track, URL: ad.URL, Company: ad.Company, Title: ad.Title}
}

func (w *writer) decideDiscovery(in discoveryInput, keys map[string]string, prefs store.SearchPreferences) (discoveryResult, error) {
	var out discoveryResult
	ad := in.Ad
	now := time.Now()
	if in.ListingStatus == "expired" {
		return discoveryResult{Decision: "excluded", Reason: "The listing has expired or closed"}, nil
	}
	findings, err := w.store.CheckDiscovery(sweep.CompileBlockers, keys, ad.JDMarkdown, now)
	if err != nil {
		return out, err
	}
	for _, f := range findings {
		if f.Certain {
			return discoveryResult{Decision: discoveryExcluded, Reason: f.Reason + " " + f.Note}, nil
		}
	}
	switch in.ListingStatus {
	case "inaccessible":
		return discoveryResult{Decision: discoveryReview, Reason: "The listing could not be accessed"}, nil
	case listingUnverified:
		return discoveryResult{Decision: discoveryReview, Reason: "The listing could not be verified as open"}, nil
	case listingIncomplete:
		return discoveryResult{Decision: discoveryReview, Reason: "Incomplete ad"}, nil
	case listingLive:
		if keys[keyURL] == "" || store.IsSearchURL(keys[keyURL]) {
			return discoveryResult{Decision: discoveryReview, ListingStatus: listingUnverified, Reason: "A verified posting needs its own ad URL"}, nil
		}
	}
	paused, err := w.store.PausedTracks()
	if err != nil {
		return out, err
	}
	if paused[ad.Track] {
		return discoveryResult{Decision: discoveryExcluded, Reason: "Track is paused"}, nil
	}
	if decision := in.hardCriteria(prefs); decision.Decision != "" {
		return decision, nil
	}
	if len(findings) > 0 {
		return discoveryResult{Decision: discoveryReview, Reason: findings[0].Note}, nil
	}
	if ad.JDCompleteness == "blurb" || strings.TrimSpace(ad.JDMarkdown) == "" ||
		(in.ListingStatus == listingLive && ad.JDCompleteness == "") {
		return discoveryResult{Decision: discoveryReview, ListingStatus: listingIncomplete, Reason: "Incomplete ad"}, nil
	}
	a := in.Assessment
	limits := prefs.Effective.Thresholds
	if in.OneOff != nil {
		limits = in.OneOff
	}
	reason, err := limits.BelowMinimum(a)
	if err != nil {
		return out, &Error{Code: Invalid, Reason: err.Error()}
	}
	if reason != "" {
		return discoveryResult{Decision: discoverySkipped, Reason: reason}, nil
	}
	if len(a.FitEvidence)+len(a.TransferableSkills)+len(a.Gaps)+len(a.Uncertainty)+len(a.InterestReasoning) > maxMarkdown {
		return out, &Error{Code: Invalid, Reason: "Provide ad text and keep assessment within " + markdownLimit}
	}
	keys[keyAddedBy] = "agent"
	folder, err := w.store.CaptureAssessed(keys, ad.JDMarkdown, now, a)
	if err != nil {
		return out, about(w.store.Root(), err)
	}
	return discoveryResult{Decision: "saved", ID: applicationID(w.store.Root(), folder)}, nil
}

// Free-text preferences require a Harness judgement tied to the exact criteria read.
func (in discoveryInput) hardCriteria(prefs store.SearchPreferences) discoveryResult {
	c := prefs.Effective.Search
	current := in.PreferencesRevision == prefs.Revision
	if current && c.Required != "" && in.Required == "unmet" {
		return discoveryResult{Decision: discoveryExcluded, Reason: c.Required}
	}
	if current && c.DealBreaker != "" && in.DealBreaker == "present" {
		return discoveryResult{Decision: discoveryExcluded, Reason: c.DealBreaker}
	}
	if c.Required != "" && (!current || in.Required != "met") {
		return discoveryResult{Decision: discoveryReview, Reason: "Verify requirement: " + c.Required}
	}
	if c.DealBreaker != "" && (!current || in.DealBreaker != "absent") {
		return discoveryResult{Decision: discoveryReview, Reason: "Check deal-breaker: " + c.DealBreaker}
	}
	return discoveryResult{}
}

func (w *writer) lookupDiscovery(_ context.Context, ad captureLeadInput) (discoveryResult, error) {
	keys, err := w.captureFields(ad)
	if err != nil {
		return discoveryResult{}, err
	}
	same, why, err := w.savedAlready(keys, ad.JDMarkdown)
	if err != nil {
		return discoveryResult{}, err
	}
	if same != "" {
		return discoveryResult{Decision: "duplicate", ID: applicationID(w.store.Root(), same), Reason: why}, nil
	}
	previous, err := w.store.DiscoverySkip(ad.skipRecord(), ad.JDMarkdown)
	if err != nil {
		return discoveryResult{}, err
	}
	if previous.Reason != "" {
		prefs, err := w.store.SearchPreferences(ad.Track)
		if err != nil {
			return discoveryResult{}, preferenceError(err)
		}
		if previous.PreferencesRevision != prefs.Revision {
			return discoveryResult{Decision: "assess", PreviousSkip: previous.Reason}, nil
		}
	}
	findings, err := w.store.CheckCapture(sweep.CompileBlockers, keys, "", time.Now())
	if err != nil {
		return discoveryResult{}, about(w.store.Root(), err)
	}
	for _, finding := range findings {
		if finding.Reason == store.FilterTitle {
			return discoveryResult{Decision: discoveryExcluded, Reason: finding.Note}, nil
		}
	}
	if previous.Reason != "" {
		return discoveryResult{Decision: discoverySkipped, PreviousSkip: previous.Reason}, nil
	}
	return discoveryResult{Decision: "assess"}, nil
}

type skippedAdsInput struct {
	Track string `json:"track"`
}
type skippedAdsResult struct {
	Ads []store.SkippedAd `json:"ads"`
}

func (w *writer) listSkippedAds(_ context.Context, in skippedAdsInput) (skippedAdsResult, error) {
	ads, err := w.store.SkippedAds(in.Track)
	return skippedAdsResult{Ads: ads}, err
}
