package sweep

// Whether saved ads are still up, for the check_listings tool. It reads and writes nothing in the Workspace.

import (
	"context"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The states of a checked ad. The first three are meta.yml's `listing` values; unchecked
// says nothing about the ad, so it is never written.
const (
	ListingLive      = "live"
	ListingGone      = "gone"
	ListingClosed    = "closed"
	ListingUnchecked = "unchecked"
)

// Why a check was stopped before it could read the ad.
const (
	reasonCancelled = "cancelled"
	reasonTimeLimit = "time_limit"
)

// ListingCheck is what one ad's page showed. Reason says why an unchecked one could not be
// checked: one word, never anything the page said.
type ListingCheck struct{ State, Reason string }

// ListingLimits bound CheckListings. A zero field takes its default.
type ListingLimits struct {
	// Total is how long the whole run may take; 5 minutes.
	Total time.Duration
	// PerFetch is how long one ad's page may take; 20 seconds.
	PerFetch time.Duration
	// Parallel is how many pages are fetched at once; 4. One host is only ever asked for
	// one page at a time.
	Parallel int
	// HostGap is the pause between two requests to the same host; 1 second.
	HostGap time.Duration
}

const (
	defaultParallel = 4
	defaultHostGap  = time.Second
)

func (l ListingLimits) withDefaults() ListingLimits {
	if l.Total <= 0 {
		l.Total = DefaultTimeLimit
	}
	if l.PerFetch <= 0 {
		l.PerFetch = adTimeout
	}
	if l.Parallel <= 0 {
		l.Parallel = defaultParallel
	}
	if l.HostGap <= 0 {
		l.HostGap = defaultHostGap
	}
	return l
}

// CheckListings checks the ad at each link and calls done once for every one, with its
// index, as soon as it is known. done is called from several goroutines at once, and every
// call has returned when CheckListings does. Ads of one host are checked in the order
// given. A link whose check the time limit or ctx stops is unchecked.
//
// Each check is one request through Fetch's guard, with its redirects. A site that serves
// ads only behind a login is not asked at all.
func (f Fetcher) CheckListings(ctx context.Context, links []string, limits ListingLimits, done func(int, ListingCheck)) {
	limits = limits.withDefaults()
	run, cancel := context.WithTimeout(ctx, limits.Total)
	defer cancel()
	stopped := func() (ListingCheck, bool) {
		switch {
		case ctx.Err() != nil:
			return unchecked(reasonCancelled), true
		case run.Err() != nil:
			return unchecked(reasonTimeLimit), true
		}
		return ListingCheck{}, false
	}

	queues := map[string][]int{}
	for i, link := range links {
		if inDomains(adHost(link), loginWalled) {
			done(i, unchecked(KindLoginWall))
			continue
		}
		host := HostOf(link)
		queues[host] = append(queues[host], i)
	}

	slots := make(chan struct{}, limits.Parallel)
	var wg sync.WaitGroup
	for _, queue := range queues {
		wg.Go(func() {
			for n, i := range queue {
				if n > 0 {
					select {
					case <-time.After(limits.HostGap):
					case <-run.Done():
					}
				}
				select {
				case slots <- struct{}{}:
				case <-run.Done():
					check, _ := stopped()
					done(i, check)
					continue
				}
				check, over := stopped()
				if !over {
					check = f.checkListing(run, links[i], limits.PerFetch)
					// A fetch the run's end cut off was not the site's doing.
					if check.Reason == KindTimeout || check.Reason == KindUnreachable {
						if why, over := stopped(); over {
							check = why
						}
					}
				}
				<-slots
				done(i, check)
			}
		})
	}
	wg.Wait()
}

func unchecked(reason string) ListingCheck {
	return ListingCheck{State: ListingUnchecked, Reason: reason}
}

// checkListing fetches one ad's page and says whether the ad is still up. Only a 404, a
// 410 or the page's own words make it gone or closed; anything that leaves doubt is
// unchecked.
func (f Fetcher) checkListing(ctx context.Context, link string, timeout time.Duration) ListingCheck {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	page, err := f.fetchAdPage(ctx, link)
	if err != nil {
		var failed *FetchError
		switch {
		case !errors.As(err, &failed):
			return unchecked(KindUnreachable)
		case KindFor(failed.Status) == KindNotFound:
			return ListingCheck{State: ListingGone}
		}
		return unchecked(failed.Kind)
	}
	switch {
	case isLoginAddress(link, page.url):
		return unchecked(KindLoginWall)
	case saysClosed(page.body):
		return ListingCheck{State: ListingClosed}
	case isLoginPage(page.body):
		return unchecked(KindLoginWall)
	}
	if text, _ := readAdPage(page.body, IsATS(link)); utf8.RuneCountInString(text) < minAdText {
		return unchecked(KindThinPage)
	}
	return ListingCheck{State: ListingLive}
}

// The path segments and first host labels of a sign-in page.
var (
	loginSegments = []string{"login", "log-in", "signin", "sign-in", "sign_in", "authwall", "sso"}
	loginLabels   = []string{"login", "signin", "auth", "accounts", "sso"}
)

// isLoginAddress reports that the address a page came from, asked for as link, is a
// sign-in page's.
func isLoginAddress(link, final string) bool {
	if inDomains(adHost(final), loginWalled) {
		return true
	}
	u, err := url.Parse(final)
	if err != nil {
		return false
	}
	if host := HostOf(final); host != HostOf(link) {
		if label, _, _ := strings.Cut(host, "."); slices.Contains(loginLabels, label) {
			return true
		}
	}
	return slices.ContainsFunc(strings.Split(strings.ToLower(u.Path), "/"), func(segment string) bool {
		return slices.Contains(loginSegments, strings.TrimSuffix(segment, path.Ext(segment)))
	})
}

var (
	loginTitleRe = regexp.MustCompile(`(?i)\b(?:sign[ -]?in|log[ -]?in)\b`)
	passwordRe   = regexp.MustCompile(`(?i)<input\b[^>]*\btype\s*=\s*["']?password\b`)
)

// signInTitle reports that the page's own title asks the reader to sign in. An icon's
// <title> inside an <svg> names the icon, not the page.
func signInTitle(page string) bool {
	var title strings.Builder
	icons, inTitle, done := 0, false, false
	pageTokens(page, func(t pageToken) {
		switch {
		case done:
		case t.start == svgElement:
			icons++
		case t.end == svgElement && icons > 0:
			icons--
		case t.start == titleElement && icons == 0:
			inTitle = true
		case t.end == titleElement && inTitle:
			done = true
		case inTitle:
			title.WriteString(t.text)
		}
	})
	return loginTitleRe.MatchString(title.String())
}

// isLoginPage reports that a page asks the reader to sign in. A page that describes a job
// posting is the ad, whatever sign-in box it also carries.
func isLoginPage(page string) bool {
	return (signInTitle(page) || passwordRe.MatchString(page)) && jobPosting(page) == nil
}

// The wordings that say this ad is closed. A sentence is one of them when it is nothing but
// a short notice, or when it names the ad ("this role", "the job") and then says it is
// closed. "Applications are reviewed until the position is filled" is neither.
const (
	// closedPreface is what may open a short notice.
	closedPreface = `(?:(?:sorry|unfortunately),? )?`
	closedNotice  = `(?:` +
		`(?:job|position|vacancy|role)(?: ad)? (?:(?:is |has been |has )?(?:now )?(?:closed|expired|filled)|(?:is )?no longer available)` +
		`|applications?(?: for this (?:job|role|position))? (?:(?:have|has|are|is) )?(?:now )?(?:been )?closed(?: for this (?:job|role|position))?` +
		`|(?:we are |we're |we are now |this employer is )?no longer (?:accepting|taking) applications(?: for this (?:job|role|position))?` +
		`)`
	closedSubject = `\b(?:this|the) (?:job|role|position|vacancy|advertisement|advert|ad|posting|listing|opportunity)` +
		`(?: (?:advertisement|advert|ad|posting|listing))?` +
		`(?: you(?:'re| are| were)? (?:looking for|requested|trying to (?:view|access|apply for)))?`
	closedState = ` (?:(?:is|was|has been|has) )?(?:now )?` +
		`(?:no longer (?:available|active|open|live|accepting applications|being advertised)` +
		`|closed|expired|been filled|filled|been closed|been removed|removed|been withdrawn)` +
		`(?: (?:for|to) (?:new )?applications)?`
)

var (
	closedNoticeRe = regexp.MustCompile(`^` + closedPreface + closedNotice + `$`)
	closedAdRe     = regexp.MustCompile(closedSubject + closedState + `(?:$| ?[,(:]| and | but )`)
	// conditionalRe before the ad is named makes it a rule about some day, not news of today.
	conditionalRe = regexp.MustCompile(`\b(?:until|unless|if|once|when|whether|after|before|as soon as|in case|may|might|will|should)\b`)
	sentenceEndRe = regexp.MustCompile(`[.!?;|\n]| [-–—] `)
)

// saysClosed reports that the words a reader sees say the ad is closed. Scripts, menus and
// templates are not read: they hold the messages a site might show, not what it shows.
func saysClosed(page string) bool {
	text := pageText(page, closedSkippedElements)
	text = strings.ReplaceAll(strings.ToLower(text), "’", "'")
	for _, sentence := range sentenceEndRe.Split(text, -1) {
		sentence = strings.Join(strings.FieldsFunc(sentence, isPageSpace), " ")
		if closedNoticeRe.MatchString(sentence) {
			return true
		}
		if at := closedAdRe.FindStringIndex(sentence); at != nil && !conditionalRe.MatchString(sentence[:at[0]]) {
			return true
		}
	}
	return false
}

// closedSkippedElements hold no notice a reader sees.
var closedSkippedElements = append(slices.Clone(skippedElementsLenient), "template")
