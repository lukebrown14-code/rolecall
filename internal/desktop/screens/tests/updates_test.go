package screens_test

import (
	"context"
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
	for _, want := range []string{"GitHub will see your internet address", "No Profile or Application data is sent"} {
		if !strings.Contains(s.get("/today"), want) {
			t.Errorf("first run is missing %q", want)
		}
	}
	if page := s.get("/settings"); !strings.Contains(page, "Check for updates") || !strings.Contains(page, "v1.1.0") {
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
	if page := s.get("/settings"); !strings.Contains(page, "Automatic checks are off") {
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
		if got := s.get("/settings"); !strings.Contains(got, "Automatic checks are on") {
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
		{"numeric order and inline marker", `{"tag_name":"v1.10.0","body":"See **Security update** for details."}`, "v1.10.0 is available"},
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
	if notice := body(t, l.get("/updates/notice")); !strings.Contains(notice, "Rolecall v1.1.0 is available. Security update.") {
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
