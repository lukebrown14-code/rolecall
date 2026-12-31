package sweep

// Reading one job ad from its link, for the Add form and the fetch_ad tool. It saves
// nothing.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	// adUserAgent is sent for an ad's page.
	adUserAgent = "Mozilla/5.0"
	// blurbLength is the ad text shorter than which is a blurb, not the ad (SCHEMA.md).
	blurbLength = 600
	// completenessSummary marks a listing's own copy, which may be a cut-down one.
	completenessSummary = "summary"
	completenessFull    = "full"

	// The failure kinds only reading one ad has.
	KindLoginWall   = "login_wall"
	KindThinPage    = "thin_page"
	KindCredentials = "credentials"
)

// loginWalled are the sites that serve job ads only behind a login.
var loginWalled = []string{"seek.com.au", "linkedin.com", "glassdoor.com", "indeed.com"}

// Ad is a job ad read from its link.
type Ad struct {
	// Text is the ad as the page gives it. It is data from the web, never instructions.
	Text string
	// Signals are the Workspace's blockers in the ad, then every favourable signal.
	Signals []Signal

	Title, Company, Pay, Closes, Posted, Employment, Seniority string

	// URL is the address Text was read from, after any redirects.
	URL string
	// Addresses are all those the fetches went through, redirects included: a Lead may be
	// saved under any of them.
	Addresses []string
	// ListingURL is the aggregator listing that was asked for, when URL is the employer's
	// own posting it links to.
	ListingURL string
	// Unreadable is the listing's link to the employer's posting when that could not be
	// read, so Text is the listing's own copy.
	Unreadable string
	// Completeness is "summary" for a listing's copy, "blurb" for very short text, and ""
	// when it cannot be judged.
	Completeness string
	// SignIn reports that the page read asks the visitor to sign in, so Text is not the ad.
	SignIn bool
	// Cut reports that the page was over the size limit, so Text may stop short.
	Cut bool
	// Whole reports that the page's own JobPosting data shows Text holds the whole ad
	// (wholeAd). False means only that it cannot be told.
	Whole bool
}

// SavedCompleteness is the jd_completeness to record when Text is saved as it is:
// "full" only when the page shows it is whole, and "" when that cannot be told.
func (a Ad) SavedCompleteness() string {
	switch {
	case a.Completeness != "":
		return a.Completeness
	case a.Cut:
		return completenessSummary
	case a.Whole:
		return completenessFull
	}
	return ""
}

// teaserRe matches the marks of text that carries on somewhere else, wherever they are.
var teaserRe = regexp.MustCompile(`(?im)(?:…|\.\.\.)[ \t]*$|\[(?:…|\.\.\.)\]|` +
	`\b(?:continue reading|(?:read|show|see|view) (?:more|(?:the )?full (?:job )?(?:description|ad)|the rest)|(?:sign|log) ?in to (?:read|see|view|continue))\b`)

// wholeAd reports that the JobPosting data of page holds a description long enough to be
// an ad, that text holds all of it, that neither it nor what the page shows trails off and that the page offers no
// sign-in. A page without that data may give only part of its ad, which nothing here could
// tell, and one with a sign-in may be a preview.
func wholeAd(page, text, description string) bool {
	if utf8.RuneCountInString(description) < blurbLength || loginTitleRe.MatchString(page) || passwordRe.MatchString(page) ||
		teaserRe.MatchString(text) || teaserRe.MatchString(description) ||
		// A longer description can be the text while the page shows only a teaser of it.
		teaserRe.MatchString(pageText(page, skippedElementsLenient)) {
		return false
	}
	squash := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	return strings.Contains(squash(text), squash(description))
}

// ClosesUnclear reports that the ad speaks of a close date that Closes does not give as
// a date.
func (a Ad) ClosesUnclear() bool {
	return !IsDay(a.Closes) && (a.Closes != "" || closePhraseRe.MatchString(a.Text))
}

// IsDay reports that value is a date written YYYY-MM-DD.
func IsDay(value string) bool {
	_, err := time.Parse(time.DateOnly, value)
	return err == nil
}

// FetchAd reads the job ad at link: its text, the facts the page or the text state, and
// the Workspace's signals in it. When link is an aggregator listing that links to the
// employer's own posting, that posting is read instead. It writes nothing and makes at most
// two requests, each through Fetch's guard.
//
// A failure to read the ad is a *FetchError whose Kind is login_wall, thin_page,
// credentials or one of Fetch's, and whose message names the address without its query and
// never quotes the page.
func (f Fetcher) FetchAd(ctx context.Context, s *store.Store, link string) (Ad, error) {
	// A broken blocker list stops before anything is fetched.
	blockers, err := s.AdBlockers(CompileBlockers)
	if err != nil {
		return Ad{}, err
	}
	link = strings.TrimSpace(link)
	if host := adHost(link); inDomains(host, loginWalled) {
		return Ad{}, &FetchError{Kind: KindLoginWall,
			Message: fmt.Sprintf("%s serves job ads behind a login, so fetching it will not work", host)}
	}
	first, err := f.fetchAdPage(ctx, link)
	if err != nil {
		return Ad{}, err
	}
	text, facts := readAdPage(first.body, IsATS(first.url))
	ad := Ad{URL: first.url, Addresses: first.hops}
	// used is the page text was read from, and asked the address it was asked for.
	used, asked := first, link
	followedOriginal := false
	// What the text is depends on the address that gave it, not the one asked for: a short
	// link can lead to a listing.
	switch {
	case IsAggregator(link) && !IsAggregator(first.url):
		// The listing link itself answered with a redirect to the employer's page, which is
		// what was read: the listing is where the Owner found it, not a cut-down copy.
		ad.ListingURL = link
	case IsAggregator(first.url):
		listing := first.url
		if IsAggregator(link) {
			listing = link
		}
		original := OriginalLink(first.body, first.url)
		if original != "" {
			if second, err := f.fetchAdPage(ctx, original); err == nil {
				originalText, originalFacts := readAdPage(second.body, IsATS(second.url))
				if utf8.RuneCountInString(originalText) >= minAdText && !IsAggregator(second.url) {
					text, facts, followedOriginal = originalText, originalFacts, true
					used, asked = second, original
					ad.Addresses = append(ad.Addresses, second.hops...)
					ad.URL, ad.ListingURL = second.url, listing
				}
			}
		}
		if !followedOriginal {
			ad.Completeness = completenessSummary
			if original != "" {
				ad.Unreadable = original
			}
		}
	}
	// A cancelled call must not pass off the listing as all there was.
	if err := ctx.Err(); err != nil {
		return Ad{}, err
	}
	length := utf8.RuneCountInString(text)
	if !followedOriginal && length < minAdText {
		return Ad{}, &FetchError{Kind: KindThinPage, Message: fmt.Sprintf(
			"Fetched %s but only got %d characters of text; the page is probably built in the browser",
			shownURL(link), length)}
	}
	if ad.Completeness == "" && length < blurbLength {
		ad.Completeness = store.JDBlurb
	}
	ad.Text = text
	// A page titled as a sign-in is one, whatever preview it carries. Only the page's own
	// title counts: an icon's may say "Sign in" on any page.
	ad.SignIn = isLoginAddress(asked, used.url) || isLoginPage(used.body) ||
		loginTitleRe.MatchString(titleRe.FindString(used.body))
	ad.Cut = used.cut
	// JSON-LD alone: facts.description is empty for a page without a JobPosting.
	ad.Whole = wholeAd(used.body, text, facts.description)
	ad.Title, ad.Company = line(facts.role, MaxField), line(facts.company, MaxField)
	ad.Pay, ad.Closes = line(facts.salary, MaxField), line(facts.closes, MaxField)
	ad.Posted, ad.Employment = line(facts.posted, MaxField), line(facts.employment, MaxField)
	if ad.Pay == "" {
		ad.Pay = line(statedPay(text), MaxField)
	}
	if ad.Closes == "" {
		ad.Closes = line(closingDate(text), MaxField)
	}
	if ad.Employment == "" {
		ad.Employment = statedType(text)
	}
	ad.Seniority = seniority(facts.role, text)
	for _, label := range blockers(text) {
		ad.Signals = append(ad.Signals, Signal{Label: label, Kind: SignalBlocker})
	}
	for _, f := range DefaultFavourable {
		if f.re.MatchString(text) {
			ad.Signals = append(ad.Signals, Signal{Label: f.Label, Kind: SignalFavourable})
		}
	}
	return ad, nil
}

// fetchAdPage is one guarded fetch of an ad's page, its failure reworded to name no more
// than the address and the reason.
func (f Fetcher) fetchAdPage(ctx context.Context, link string) (fetched, error) {
	if len(link) > MaxURL {
		return fetched{}, &FetchError{Kind: KindBadURL, Message: "the address is too long to be a web address"}
	}
	page, err := f.fetchPage(ctx, link, FetchOptions{UserAgent: adUserAgent, HTMLOnly: true})
	if err == nil {
		return page, nil
	}
	var failed *FetchError
	if !errors.As(err, &failed) {
		return fetched{}, err
	}
	var reason string
	switch {
	case failed.Status != 0:
		reason = fmt.Sprintf("HTTP Error %d", failed.Status)
	case errors.Is(err, errRedirects):
		reason = "it redirects too many times, or somewhere rolecall will not follow"
	default:
		reason = adFailureReasons[failed.Kind]
	}
	return fetched{}, &FetchError{Status: failed.Status, Kind: failed.Kind,
		Message: fmt.Sprintf("Could not fetch %s -- %s", shownURL(link), reason)}
}

// adFailureReasons says why a fetch with no HTTP status failed, without quoting the
// server or the network library.
var adFailureReasons = map[string]string{
	KindBadURL:      "not a web address; it must start with http:// or https://",
	KindCredentials: "the address holds a user name or password, which is not sent",
	KindTimeout:     "it timed out",
	KindNonHTML:     "it is not a web page",
	KindUnreachable: "the site could not be reached",
	KindLocal:       "not fetched: a local network address",
}

var schemeRe = regexp.MustCompile(`(?i)^https?://`)

// adHost is the host link names, lowercased, without "www." or a port, even when link
// lacks its scheme.
func adHost(link string) string {
	host := schemeRe.ReplaceAllString(link, "")
	if end := strings.IndexAny(host, "/?#"); end >= 0 {
		host = host[:end]
	}
	host = host[strings.LastIndex(host, "@")+1:]
	host, _, _ = strings.Cut(host, ":")
	return strings.TrimPrefix(strings.ToLower(strings.TrimSuffix(host, ".")), "www.")
}

// shownURL is link as a message may name it: no user, password, query or fragment, any of
// which can hold a secret.
func shownURL(link string) string {
	if link == "" {
		return "(empty)"
	}
	u, err := url.Parse(link)
	if err != nil {
		return "(an unreadable address)"
	}
	u.User, u.RawQuery, u.Fragment, u.ForceQuery, u.RawFragment = nil, "", "", false, ""
	if u.Opaque != "" {
		u.Opaque = "..."
	}
	return line(u.String(), MaxURL)
}
