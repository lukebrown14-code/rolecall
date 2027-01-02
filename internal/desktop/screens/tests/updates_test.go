package screens_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestUpdatesRequireConsentOrManualCheck(t *testing.T) {
	var requests atomic.Int32
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/releases/latest" || r.UserAgent() != "Rolecall" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" || r.ContentLength != 0 {
			t.Error("update request must be a generic, anonymous GET")
		}
		_, _ = io.WriteString(w, `{"tag_name":"v1.2.0","body":"Release notes\r\n  **Security update**  \r\n"}`)
	}))
	defer releases.Close()

	home := t.TempDir()
	machine := screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
		return config.Load(home, "")
	}}
	s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", releases.URL+"/releases/latest"))
	serveUpdateTest(t, s)
	for _, want := range []string{"GitHub will see your internet address", "Nothing about you or your applications is sent"} {
		if !strings.Contains(s.get("/today"), want) {
			t.Errorf("first run is missing %q", want)
		}
	}
	if page := s.get("/settings?page=whats-new"); !strings.Contains(page, "Check for updates") || !strings.Contains(page, "Rolecall 1.1.0") {
		t.Fatal("Settings must show the check beside the current version")
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("requests before manual check = %d", got)
	}
	result := s.post("/settings/updates/check", nil)
	for _, want := range []string{"v1.2.0", "Security update"} {
		if !strings.Contains(result, want) {
			t.Errorf("manual result is missing %q", want)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests after manual check = %d", got)
	}
	if page := s.get("/settings?page=whats-new"); !strings.Contains(page, "Automatic checks are off") {
		t.Error("manual check changed consent")
	}
	s.post("/settings/updates/choice", url.Values{"automatic": {"off"}})
	if page := s.get("/today"); strings.Contains(page, "GitHub will see your internet address") {
		t.Error("first-run question stayed after declining")
	}
}

// Use the real Browser mode startup as well as the authenticated screen handlers.
func serveUpdateTest(t *testing.T, s *settings) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.server.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + s.host + s.base + "/today")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
}

func TestAutomaticUpdateChecksOnOpenAndWaitADayAfterFailure(t *testing.T) {
	requests := make(chan struct{}, 4)
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		requests <- struct{}{}
	}))
	defer releases.Close()
	home := t.TempDir()
	machine := screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
		return config.Load(home, "")
	}}
	startAt := func(t *testing.T, when time.Time) *settings {
		return settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.0.0", releases.URL),
			screens.WithClock(func() time.Time { return when }))
	}
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	t.Run("consent", func(t *testing.T) {
		s := startAt(t, now)
		serveUpdateTest(t, s)
		s.post("/settings/updates/choice", url.Values{"automatic": {"on"}})
		if got := s.get("/settings?page=whats-new"); !strings.Contains(got, "Automatic checks are on") {
			t.Fatal("Settings did not retain consent")
		}
	})
	for _, tc := range []struct {
		name        string
		elapsed     time.Duration
		wantRequest bool
	}{
		{"first launch after consent", 0, true},
		{"launch one hour later", time.Hour, false},
		{"launch after clock moves backward", -time.Hour, true},
		{"launch one day later", 24 * time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startAt(t, now.Add(tc.elapsed))
			serveUpdateTest(t, s)
			if tc.wantRequest {
				select {
				case <-requests:
				case <-time.After(3 * time.Second):
					t.Fatal("no automatic request")
				}
			} else {
				cfg, _ := machine.Read()
				if cfg.LastUpdateCheck != now.Format(time.RFC3339Nano) {
					t.Fatalf("automatic check ran again at %s", cfg.LastUpdateCheck)
				}
			}
			if notice := s.get("/updates/notice"); strings.Contains(notice, "Could not check") {
				t.Fatal("automatic failure appeared on screen")
			}
		})
	}
	if len(requests) != 0 {
		t.Fatal("extra automatic request")
	}
}

func TestManualUpdateOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, release, want string
	}{
		{"same version", `{"tag_name":"v1.2.0"}`, "Rolecall is up to date"},
		{"older version", `{"tag_name":"v1.1.9"}`, "Rolecall is up to date"},
		{"numeric order and inline marker", `{"tag_name":"v1.10.0","body":"See **Security update** for details."}`, "1.10.0 is available"},
		{"draft", `{"tag_name":"v99.0.0","draft":true}`, "Could not check for updates"},
		{"prerelease", `{"tag_name":"v99.0.0","prerelease":true}`, "Could not check for updates"},
		{"preview tag", `{"tag_name":"v99.0.0-rc.1"}`, "Could not check for updates"},
		{"invalid response", `not JSON`, "Could not check for updates"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, tc.release)
			}))
			defer releases.Close()
			s := settingsStart(t, screens.WithUpdates("v1.2.0", releases.URL))
			result := s.post("/settings/updates/check", nil)
			if !strings.Contains(result, tc.want) || strings.Contains(result, "Security update.") || strings.Contains(result, "v99.0.0") {
				t.Errorf("unexpected result, wanted %q", tc.want)
			}
		})
	}
}

func TestAutomaticUpdateRefreshesAnOpenPage(t *testing.T) {
	reply := make(chan struct{})
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-reply:
			_, _ = io.WriteString(w, `{"tag_name":"v1.1.0","body":"**Security update**"}`)
		case <-r.Context().Done():
		}
	}))
	defer releases.Close()
	home := t.TempDir()
	machine := screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
		return config.Load(home, "")
	}}
	if _, err := config.Patch(machine.Path, "automatic_update_checks", true); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.OpenWorkspace(testenv.ImportedFixture(t, fixture))
	if err != nil {
		t.Fatal(err)
	}
	l := startLiveWithStore(t, workspace, screens.WithMachine(machine), screens.WithUpdates("v1.0.0", releases.URL))
	page := body(t, l.get("/today"))
	if !strings.Contains(page, `id="update-notice"`) || !strings.Contains(page, `hx-get="`+strings.TrimPrefix(l.base, l.origin)+`/updates/notice" hx-trigger="rolecall:refresh"`) {
		t.Fatal("open page is missing the update notice refresh target")
	}
	stream := l.stream()
	stream.next("refresh") // initial refresh on connection
	close(reply)
	stream.next("refresh") // a new release arrived after the page opened
	if notice := body(t, l.get("/updates/notice")); !strings.Contains(notice, `data-version="v1.1.0"`) || !strings.Contains(notice, ">Security update</button>") {
		t.Fatal("automatic release did not appear")
	}
}

func TestAutomaticUpdatesStayOffAfterRelaunch(t *testing.T) {
	for _, enableFirst := range []bool{false, true} {
		name := "declines first-run question"
		if enableFirst {
			name = "turns off automatic checks in Settings"
		}
		t.Run(name, func(t *testing.T) {
			releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("opening the app with saved consent off sent an automatic request")
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer releases.Close()
			home := t.TempDir()
			machine := screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
				return config.Load(home, "")
			}}
			options := []screens.Option{screens.WithMachine(machine), screens.WithUpdates("v1.0.0", releases.URL)}
			t.Run("save choice", func(t *testing.T) {
				s := settingsStart(t, options...)
				if enableFirst {
					s.post("/settings/updates/choice", url.Values{"automatic": {"on"}})
				}
				s.post("/settings/updates/choice", url.Values{"automatic": {"off"}})
			})
			s := settingsStart(t, options...)
			serveUpdateTest(t, s)
			cfg, _ := machine.Read()
			if cfg.LastUpdateCheck != "" {
				t.Fatal("opening the app with saved consent off reserved an automatic request")
			}
		})
	}
}

func TestUpdateCheckDoesNotFollowRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("update check followed a redirect")
	}))
	defer target.Close()
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer releases.Close()
	s := settingsStart(t, screens.WithUpdates("v1.0.0", releases.URL))
	if result := s.post("/settings/updates/check", nil); !strings.Contains(result, "Could not check for updates") {
		t.Fatal("redirect did not report a failed check")
	}
}

func TestUpdateCardShowsGainedVersionsAsText(t *testing.T) {
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[
			{"tag_name":"v1.2.0","body":"<script>evil()</script> ![image](https://example.test) <img src=x>"},
			{"tag_name":"v1.10.0","body":"Newest changes\n\n[link](https://example.test) `+strings.Repeat("long ", 4000)+`TRUNCATED END"},
			{"tag_name":"v1.1.1","body":""},
			{"tag_name":"v1.0.0","body":"Already installed"},
			{"body":"Unidentified version"},
			{"tag_name":"v2.0.0-rc.1","prerelease":true,"body":"Preview"}
		]`)
	}))
	defer releases.Close()
	s := settingsStart(t, screens.WithUpdates("v1.0.0", releases.URL))
	if strings.Contains(s.get("/today"), "data-update-open") {
		t.Fatal("Update button is visible before a release is found")
	}
	s.post("/settings/updates/check", nil)
	if !strings.Contains(s.get("/today"), "data-update-open") {
		t.Fatal("Update button is missing from the spine")
	}
	card := s.get("/updates/card")
	newest, older := strings.Index(card, "Newest changes"), strings.Index(card, "&lt;script&gt;evil()&lt;/script&gt;")
	if newest < 0 || older < newest {
		t.Fatalf("Release notes must show both gained versions, newest first, as text: %s", card)
	}
	if !strings.Contains(card, "These notes were shortened.") || strings.Contains(card, "TRUNCATED END") {
		t.Fatal("card must bound unusually long notes and explain the cut")
	}
	if !strings.Contains(card, "Release notes are unavailable for this version.") {
		t.Fatal("card must explain missing notes")
	}
	for _, forbidden := range []string{"Already installed", "Preview", "Unidentified version", "<script>", "<img ", `href="https://example.test`} {
		if strings.Contains(card, forbidden) {
			t.Errorf("card contains %q", forbidden)
		}
	}
}

func TestOnlyOneWindowClaimsAnUpdatePopUp(t *testing.T) {
	for _, security := range []bool{false, true} {
		t.Run(map[bool]string{false: "regular", true: "security"}[security], func(t *testing.T) {
			releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				body := "Changes"
				if security {
					body = "**Security update**"
				}
				_, _ = io.WriteString(w, `{"tag_name":"v1.2.0","body":"`+body+`"}`)
			}))
			defer releases.Close()
			home := t.TempDir()
			machine := screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
				return config.Load(home, "")
			}}
			now := time.Date(2026, 9, 1, 23, 30, 0, 0, time.FixedZone("test local time", -4*60*60))
			open := func(at time.Time) *settings {
				s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", releases.URL),
					screens.WithClock(func() time.Time { return at }))
				s.post("/settings/updates/check", nil)
				return s
			}
			first, second := open(now), open(now)
			results := make(chan string, 2)
			for _, s := range []*settings{first, second} {
				go func() { results <- s.post("/updates/pop-up", url.Values{"version": {"v1.2.0"}}) }()
			}
			shown := 0
			var receipt string
			for range 2 {
				popup := <-results
				if strings.Contains(popup, "See what changes") {
					shown++
					receipt = popupReceipt(t, popup)
				}
			}
			if shown != 2 {
				t.Fatalf("wanted both windows to receive a display candidate, got %d", shown)
			}
			if config.UpdateNoticeClaimed(machine.Path, receipt) {
				t.Fatal("serving a candidate created its receipt before display")
			}
			if unclaimed := first.post("/updates/pop-up", url.Values{"version": {"v1.2.0"}}); !strings.Contains(unclaimed, "See what changes") {
				t.Fatalf("unclaimed update offer was hidden: %s", unclaimed)
			}
			firstClaim := first.answer(first.request("/updates/notice/claim", url.Values{"receipt": {receipt}}))
			if firstClaim.Code != http.StatusOK {
				t.Fatalf("first visible notice claim = %d", firstClaim.Code)
			}
			if !config.UpdateNoticeClaimed(machine.Path, receipt) {
				t.Fatal("displayed update offer did not create its receipt")
			}
			if repeated := first.answer(first.request("/updates/pop-up", url.Values{"version": {"v1.2.0"}})); repeated.Code != http.StatusNoContent {
				t.Fatalf("claimed offer was served on the next page load: %d", repeated.Code)
			}
			secondClaim := second.answer(second.request("/updates/notice/claim", url.Values{"receipt": {receipt}}))
			if secondClaim.Code != http.StatusNoContent {
				t.Fatalf("second visible notice claim = %d", secondClaim.Code)
			}
			tomorrow := open(now.Add(time.Hour))
			candidate := tomorrow.answer(tomorrow.request("/updates/pop-up", url.Values{"version": {"v1.2.0"}}))
			if security {
				if candidate.Code != http.StatusOK || !strings.Contains(candidate.Body.String(), "Security update") {
					t.Fatalf("next-day security offer status/body = %d, %s", candidate.Code, candidate.Body.String())
				}
				claim := tomorrow.answer(tomorrow.request("/updates/notice/claim", url.Values{"receipt": {popupReceipt(t, candidate.Body.String())}}))
				if claim.Code != http.StatusOK {
					t.Fatalf("next-day security notice claim = %d", claim.Code)
				}
			} else if candidate.Code != http.StatusNoContent {
				t.Fatalf("regular notice repeated next day: %s", candidate.Body.String())
			}
		})
	}
}

func TestUpdateOfferSurvivesRestart(t *testing.T) {
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"tag_name":"v1.2.0","body":"Restart-safe notes"}`)
	}))
	defer releases.Close()
	home := t.TempDir()
	machine := screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
		return config.Load(home, "")
	}}
	open := func(version string) *settings {
		return settingsStart(t, screens.WithMachine(machine), screens.WithUpdates(version, releases.URL))
	}
	open("v1.1.0").post("/settings/updates/check", nil)
	offline := open("v1.1.0")
	if !strings.Contains(offline.get("/today"), "Rolecall 1.2.0 is available") ||
		!strings.Contains(offline.get("/updates/card"), "Restart-safe notes") {
		t.Fatal("restart lost the offer")
	}
	if strings.Contains(open("v1.2.0").get("/today"), "data-update-open") {
		t.Fatal("installed version still has an offer")
	}
	if strings.Contains(open("v1.1.0").get("/today"), "data-update-open") {
		t.Fatal("old offer was still saved after installation")
	}
}

func TestUpdateOfferFiltersUnfinishedReleasesAndWarnsAboutIncompleteHistory(t *testing.T) {
	for _, fullHistory := range []bool{false, true} {
		t.Run(map[bool]string{true: "complete", false: "incomplete"}[fullHistory], func(t *testing.T) {
			releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `[{"tag_name":"v9.0.0","draft":true},{"tag_name":"v8.0.0","prerelease":true},
					{"tag_name":"v2.0.0","body":"### Tools\n* **Bold** and `+"`code`"+`"},
					{"tag_name":"v1.9.0","body":"**Security update**"},`)
				for v := 1; v <= 95; v++ {
					_, _ = fmt.Fprintf(w, `{"tag_name":"v1.1.%d"},`, v)
				}
				tag := "v1.1.0"
				if fullHistory {
					tag = "v1.0.0"
				}
				_, _ = fmt.Fprintf(w, `{"tag_name":%q}]`, tag)
			}))
			defer releases.Close()
			s := settingsStart(t, screens.WithUpdates("v1.0.0", releases.URL))
			offer := s.post("/settings/updates/check", nil)
			if !strings.Contains(offer, ">Security update</button>") || strings.Contains(offer, "v9.0.0") || strings.Contains(offer, "v8.0.0") {
				t.Fatal("draft, prerelease or skipped security release affected the offer")
			}
			card := s.get("/updates/card")
			if strings.Contains(card, "Some release notes may be unavailable") == fullHistory {
				t.Fatal("wrong incomplete-history warning")
			}
			if !strings.Contains(card, "<h4>Tools</h4>") || strings.Contains(card, "**Bold**") || strings.Contains(card, "`code`") {
				t.Fatal("notes did not clean up Markdown")
			}
		})
	}
}
