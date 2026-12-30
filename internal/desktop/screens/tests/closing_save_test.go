package screens_test

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// closingPost is a change a page sends, as the window does.
func closingPost(t *testing.T, l *live, form io.Reader) *http.Request {
	t.Helper()
	token := pageToken.FindStringSubmatch(body(t, l.get("/leads")))
	if token == nil {
		t.Fatal("the page holds no token")
	}
	req, err := http.NewRequest(http.MethodPost, l.base+"/settings/track/add", form)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", l.origin)
	req.Header.Set(tokenHeader, token[1])
	return req
}

// The Owner saves while an AI client is writing, then closes Rolecall. The save waits for its
// turn, so closing waits for the save, past the time it gives the pages to finish too.
func TestClosingKeepsASaveThatIsWaiting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Workspace lock yet (#503)")
	}
	t.Parallel()
	for name, busy := range map[string]time.Duration{"a moment": 200 * time.Millisecond, "past the grace period": 4 * time.Second} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), "workspace")
			must(t, testenv.PrepareSQLiteFixture(root, fixture))
			own := another(t, root)
			l := startLiveWithStore(t, own)
			req := closingPost(t, l, strings.NewReader("name=Robotics"))
			other := another(t, l.root)
			answered, stopped := make(chan struct{}), make(chan error, 1)
			must(t, other.Exclusively(context.Background(), func(*store.Store) error {
				go func() {
					defer close(answered)
					if res, err := l.client.Do(req); err == nil {
						res.Body.Close()
					}
				}()
				awaitWriter(t, own)
				go func() { stopped <- l.stop() }()
				time.Sleep(busy)
				return nil
			}))
			if err := <-stopped; err != nil {
				t.Errorf("stop: %v", err)
			}
			<-answered
			// Read once the run has ended, as nothing is saved after that.
			if names, err := other.Tracks(); err != nil || !slices.Contains(names, "Robotics") {
				t.Errorf("Tracks = %v, %v; the save made before closing was lost", names, err)
			}
		})
	}
}

// A page that stops half way through sending a form has saved nothing yet, so it does not
// keep Rolecall open.
func TestClosingDoesNotWaitForAHalfSentForm(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	form, sending := io.Pipe()
	defer sending.Close()
	req := closingPost(t, l, form)
	req.ContentLength = 100
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		if res, err := l.client.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	if _, err := io.WriteString(sending, "name="); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the server starts to read the form
	started := time.Now()
	if err := l.stop(); err != nil {
		t.Errorf("stop: %v", err)
	}
	if took := time.Since(started); took > 15*time.Second {
		t.Errorf("stopping took %v", took)
	}
	_ = sending.CloseWithError(io.ErrUnexpectedEOF)
	<-answered
}

// Closing the window drops the page's connection. A save already sent is still made, though
// it was waiting for another writer when the page went.
func TestClosingTheWindowKeepsAnEditThatIsWaiting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Workspace lock yet (#503)")
	}
	t.Parallel()
	m := editStart(t, editMeta)
	e := m.edit("acme").set("title", "Staff Engineer")
	other := another(t, m.root)
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- other.Exclusively(t.Context(), func(*store.Store) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	page, leave := context.WithCancel(t.Context())
	defer leave()
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		m.sendTo(http.MethodPost, m.base+e.action, func(r *http.Request) {
			*r = *r.WithContext(page)
			r.AddCookie(m.cookie)
			r.Header.Set("Origin", "http://"+m.host)
			r.Header.Set(tokenHeader, m.token)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Body = io.NopCloser(strings.NewReader(e.form.Encode()))
		})
	}()
	awaitWriter(t, m.store)
	leave()
	time.Sleep(100 * time.Millisecond) // long enough for a save that gives up to do so
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-saved
	m.wantMeta(replaced(t, m.opened, `title: "Engineer"`, `title: "Staff Engineer"`))
}
