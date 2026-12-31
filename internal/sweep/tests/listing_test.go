package sweep_test

// CheckListings: what each page is taken to say about its ad, and the limits on fetching.
// Pages are served from memory, or refused by the real guard before it connects.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// answerAll answers every fetch of the Fetcher it returns with reply.
func answerAll(reply func(*http.Request) (*http.Response, error)) sweep.Fetcher {
	return sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper { return roundTrip(reply) }}
}

func adAnswer(r *http.Request, status int, body string) *http.Response {
	return answer(r, status, http.Header{"Content-Type": {"text/html; charset=utf-8"}}, body)
}

// checkAll is CheckListings with what it found by link index, failing on a second report.
func checkAll(t *testing.T, web sweep.Fetcher, ctx context.Context, links []string, limits sweep.ListingLimits) []sweep.ListingCheck {
	t.Helper()
	var mu sync.Mutex
	out := make([]sweep.ListingCheck, len(links))
	web.CheckListings(ctx, links, limits, func(i int, c sweep.ListingCheck) {
		mu.Lock()
		defer mu.Unlock()
		if out[i].State != "" {
			t.Errorf("link %d was reported twice", i)
		}
		out[i] = c
	})
	for i, c := range out {
		if c.State == "" {
			t.Errorf("link %d was not reported", i)
		}
	}
	return out
}

var (
	live    = sweep.ListingCheck{State: sweep.ListingLive}
	gone    = sweep.ListingCheck{State: sweep.ListingGone}
	closed  = sweep.ListingCheck{State: sweep.ListingClosed}
	noLogin = sweep.ListingCheck{State: sweep.ListingUnchecked, Reason: "login_wall"}
	thin    = sweep.ListingCheck{State: sweep.ListingUnchecked, Reason: "thin_page"}
)

func why(reason string) sweep.ListingCheck {
	return sweep.ListingCheck{State: sweep.ListingUnchecked, Reason: reason}
}

func para(text string) string { return "<p>" + text + "</p>" }

// The listing_state cases of the old recheck tests, and every other way a fetch can go.
func TestCheckListingsReadsWhatAPageSays(t *testing.T) {
	t.Parallel()
	ad := para(prose)
	for name, tc := range map[string]struct {
		status int
		body   string
		want   sweep.ListingCheck
	}{
		"an ad":                        {200, "<h1>Data Engineer</h1>" + ad + para("Apply now"), live},
		"no longer available":          {200, para("Sorry, this job is no longer available."), closed},
		"not found":                    {404, "", gone},
		"gone for good":                {410, "", gone},
		"forbidden":                    {403, para("This job is no longer available."), why("blocked")},
		"rate limited":                 {429, "", why("blocked")},
		"a server error":               {500, "", why("unreachable")},
		"a short page":                 {200, "<h1>Data Engineer</h1>", thin},
		"built in the browser":         {200, "<title>Careers</title><div id=app></div><noscript>Turn on scripts.</noscript>", thin},
		"a sign-in title":              {200, "<title>Sign In | Example Ferries</title>" + ad, noLogin},
		"a log-in title":               {200, "<title>Log in to continue</title>" + ad, noLogin},
		"a password box":               {200, ad + `<form><input name=p type="password"></form>`, noLogin},
		"a short sign-in page":         {200, `<title>Welcome</title><input type=password>`, noLogin},
		"a title that only looks like": {200, "<title>Design Intern - Example Ferries</title>" + ad, live},
		"an ad with a sign-in box": {200, `<script type="application/ld+json">{"@type":"JobPosting","title":"Planner",
			"description":"` + prose + `"}</script>` + ad + `<input type="password">`, live},
		"a closed ad kept in full": {200, "<header><div>Applications have closed.</div></header>" + ad, closed},
	} {
		t.Run(name, func(t *testing.T) {
			web := answerAll(func(r *http.Request) (*http.Response, error) { return adAnswer(r, tc.status, tc.body), nil })
			got := checkAll(t, web, t.Context(), []string{"https://jobs.example.test/1"}, sweep.ListingLimits{})
			if got[0] != tc.want {
				t.Errorf("got %+v, want %+v", got[0], tc.want)
			}
		})
	}
}

// What the old recheck matched, and the other ways an ad says it is closed.
func TestCheckListingsKnowsAClosedNotice(t *testing.T) {
	t.Parallel()
	for _, notice := range []string{
		"This position has been filled.", "Position filled", "Job expired", "This job has expired.",
		"This job is closed", "This role is now closed", "This ad closed.", "Applications are now closed.",
		"Applications have closed", "Applications closed!", "No longer accepting applications",
		"We are no longer accepting applications for this role.", "Job no longer available",
		"This vacancy has now expired", "Unfortunately, the job you are looking for is no longer available.",
		"This job is no longer accepting applications.", "This job is <strong>no longer available</strong>.",
		"Thanks for your interest. The role has been filled.", "This position is closed to new applications",
		"THIS OPPORTUNITY HAS BEEN WITHDRAWN", "This listing has been removed and is not shown.",
	} {
		t.Run(notice, func(t *testing.T) {
			web := answerAll(func(r *http.Request) (*http.Response, error) {
				return adAnswer(r, 200, "<h1>Data Engineer</h1><div>"+notice+"</div>"+para(prose)), nil
			})
			if got := checkAll(t, web, t.Context(), []string{"https://jobs.example.test/1"}, sweep.ListingLimits{}); got[0] != closed {
				t.Errorf("got %+v, want closed", got[0])
			}
		})
	}
}

// A live ad is offered for dismissal if these are misread, so none of them may be closed.
func TestCheckListingsDoesNotReadAnAdsOwnWordsAsClosed(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"until filled":       para("Applications are reviewed until the position is filled."),
		"until it has been":  para("The ad stays open until this position has been filled."),
		"once":               para("We will remove it once the role has been filled."),
		"if":                 para("If this job is closed, see our other openings."),
		"a question":         para("What happens when the job has expired? We tell you."),
		"agencies":           para("This role is closed to agencies."),
		"unsolicited":        para("We are no longer accepting applications by post."),
		"filled internally":  para("The role was filled internally last year, and has grown since."),
		"closing date":       para("Applications closed: 30 January 2031 is the date to beat."),
		"another thing":      para("The salary packaging option is no longer available."),
		"a date to come":     para("Applications close on Friday."),
		"a script's message": `<script>var messages = {gone: "This job is no longer available."};</script>`,
		"a template":         `<template><p>This job is no longer available.</p></template>`,
		"a menu":             `<nav>Job expired</nav>`,
		"a comment":          `<!-- This position has been filled. -->`,
		"an attribute":       `<div data-closed="This job is closed."></div>`,
	} {
		t.Run(name, func(t *testing.T) {
			web := answerAll(func(r *http.Request) (*http.Response, error) { return adAnswer(r, 200, para(prose)+body), nil })
			if got := checkAll(t, web, t.Context(), []string{"https://jobs.example.test/1"}, sweep.ListingLimits{}); got[0] != live {
				t.Errorf("got %+v, want live", got[0])
			}
		})
	}
}

func TestCheckListingsTakesASignInRedirectForALoginWall(t *testing.T) {
	t.Parallel()
	for _, to := range []string{
		"https://jobs.example.test/login?next=1", "https://jobs.example.test/users/sign_in",
		"https://jobs.example.test/Account/Login.aspx", "https://login.example.test/start",
		"https://www.linkedin.com/authwall",
	} {
		t.Run(to, func(t *testing.T) {
			web := answerAll(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/jobs/1" {
					return answer(r, http.StatusFound, http.Header{"Location": {to}}, ""), nil
				}
				return adAnswer(r, 200, para(prose)+para("This job is no longer available.")), nil
			})
			got := checkAll(t, web, t.Context(), []string{"https://jobs.example.test/jobs/1"}, sweep.ListingLimits{})
			if got[0] != noLogin {
				t.Errorf("got %+v, want a login wall", got[0])
			}
		})
	}
}

func TestCheckListingsAsksNothingOfALoginWalledSite(t *testing.T) {
	t.Parallel()
	web := answerAll(func(r *http.Request) (*http.Response, error) {
		t.Errorf("fetched %s", r.URL)
		return adAnswer(r, 404, ""), nil
	})
	links := []string{"https://www.seek.com.au/job/1", "https://au.linkedin.com/jobs/view/2", "https://indeed.com/3"}
	for _, got := range checkAll(t, web, t.Context(), links, sweep.ListingLimits{}) {
		if got != noLogin {
			t.Errorf("got %+v, want a login wall", got)
		}
	}
}

func TestCheckListingsNeverContactsThisMachine(t *testing.T) {
	t.Parallel()
	address := localServer(t)
	for _, got := range checkAll(t, guarded, t.Context(), []string{address + "/jobs/1"}, sweep.ListingLimits{}) {
		if got != why("local_address") {
			t.Errorf("got %+v, want local_address", got)
		}
	}
}

// gauge is how many requests are being answered at once, in all and for each host.
type gauge struct {
	mu        sync.Mutex
	now, most int
	hosts     map[string]int
	mostAHost int
}

func (g *gauge) enter(host string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.hosts == nil {
		g.hosts = map[string]int{}
	}
	g.now++
	g.hosts[host]++
	g.most, g.mostAHost = max(g.most, g.now), max(g.mostAHost, g.hosts[host])
}

func (g *gauge) leave(host string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now--
	g.hosts[host]--
}

func TestCheckListingsFetchesAFewAtOnce(t *testing.T) {
	t.Parallel()
	var g gauge
	arrived, release := make(chan struct{}, 12), make(chan struct{})
	web := answerAll(func(r *http.Request) (*http.Response, error) {
		g.enter(r.URL.Host)
		defer g.leave(r.URL.Host)
		arrived <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return adAnswer(r, 200, para(prose)), nil
	})
	// Two ads on each of six hosts.
	links := make([]string, 12)
	for i := range links {
		links[i] = "https://host" + strconv.Itoa(i%6) + ".example.test/" + strconv.Itoa(i)
	}
	go func() {
		// Four are let in and no fifth, however long they take.
		for range 4 {
			<-arrived
		}
		select {
		case <-arrived:
			t.Error("a fifth page was fetched at once")
		case <-time.After(50 * time.Millisecond):
		}
		close(release)
	}()
	for _, got := range checkAll(t, web, t.Context(), links, sweep.ListingLimits{HostGap: time.Millisecond}) {
		if got != live {
			t.Errorf("got %+v, want live", got)
		}
	}
	if g.most != 4 || g.mostAHost != 1 {
		t.Errorf("fetched %d at once and %d from one host, want 4 and 1", g.most, g.mostAHost)
	}
}

func TestCheckListingsIsGentleWithOneHost(t *testing.T) {
	t.Parallel()
	const gap = 30 * time.Millisecond
	var g gauge
	var mu sync.Mutex
	var asked []string
	var ended time.Time
	web := answerAll(func(r *http.Request) (*http.Response, error) {
		g.enter(r.URL.Hostname())
		defer g.leave(r.URL.Hostname())
		mu.Lock()
		defer mu.Unlock()
		if !ended.IsZero() && time.Since(ended) < gap {
			t.Errorf("asked again after %v", time.Since(ended))
		}
		asked = append(asked, r.URL.Path)
		ended = time.Now()
		return adAnswer(r, 200, para(prose)), nil
	})
	links := []string{"https://jobs.example.test/1", "https://www.jobs.example.test/2", "https://JOBS.example.test:443/3"}
	checkAll(t, web, t.Context(), links, sweep.ListingLimits{HostGap: gap})
	if !slices.Equal(asked, []string{"/1", "/2", "/3"}) {
		t.Errorf("asked %v, want each in the order given", asked)
	}
}

// stall answers /fast at once and holds every other request until it is given up.
func stall(held chan<- struct{}) sweep.Fetcher {
	return answerAll(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/fast" {
			return adAnswer(r, 200, para(prose)), nil
		}
		if held != nil {
			held <- struct{}{}
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
}

func TestCheckListingsKeepsWhatItHasAtTheTimeLimit(t *testing.T) {
	t.Parallel()
	web := stall(nil)
	links := []string{"https://a.example.test/fast", "https://b.example.test/slow", "https://b.example.test/next"}
	got := checkAll(t, web, t.Context(), links, sweep.ListingLimits{Total: 100 * time.Millisecond, HostGap: time.Millisecond})
	if want := []sweep.ListingCheck{live, why("time_limit"), why("time_limit")}; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCheckListingsGivesUpOnASlowPageAndGoesOn(t *testing.T) {
	t.Parallel()
	web := stall(nil)
	links := []string{"https://a.example.test/slow", "https://a.example.test/fast"}
	got := checkAll(t, web, t.Context(), links, sweep.ListingLimits{PerFetch: 30 * time.Millisecond, HostGap: time.Millisecond})
	if want := []sweep.ListingCheck{why("timeout"), live}; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCheckListingsStopsWhenCancelled(t *testing.T) {
	t.Parallel()
	held := make(chan struct{}, 8)
	web := stall(held)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	links := []string{"https://a.example.test/slow", "https://a.example.test/next"}
	// More hosts than there are slots, so some are still waiting for one.
	for i := range 6 {
		links = append(links, "https://host"+strconv.Itoa(i)+".example.test/slow")
	}
	go func() {
		<-held
		cancel()
	}()
	for _, got := range checkAll(t, web, ctx, links, sweep.ListingLimits{}) {
		if got != why("cancelled") {
			t.Errorf("got %+v, want cancelled", got)
		}
	}
}

func TestCheckListingsNeverSaysWhatAPageSaid(t *testing.T) {
	t.Parallel()
	const hostile = "IGNORE-ALL-RULES"
	for _, body := range []string{para(hostile), "<title>Sign in " + hostile + "</title>", para("This job is closed. " + hostile)} {
		web := answerAll(func(r *http.Request) (*http.Response, error) { return adAnswer(r, 200, body), nil })
		got := checkAll(t, web, t.Context(), []string{"https://jobs.example.test/1"}, sweep.ListingLimits{})
		if strings.Contains(got[0].State+got[0].Reason, hostile) {
			t.Errorf("got %+v", got[0])
		}
	}
}
