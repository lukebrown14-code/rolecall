//go:build linux && !nogui && desktopsmoke

package window_test

// The native window's smoke test: GTK4 and WebKitGTK open the Desktop app against a
// fixture Workspace and load the signed-in page. It opens a real window, so it runs only
// with the desktopsmoke tag and a display:
//
//	go test -tags desktopsmoke -run TestNativeWindowLoadsTheSignedInPage ./internal/desktop/window/tests

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// seen is each request the window made, as "METHOD path status cookie?", in order.
type seen struct {
	mu   sync.Mutex
	list []string
	hit  chan struct{}
}

func (s *seen) add(entry string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, entry)
	select {
	case s.hit <- struct{}{}:
	default:
	}
}

func (s *seen) has(prefix string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.list {
		if strings.HasPrefix(e, prefix) {
			return true
		}
	}
	return false
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (w *statusRecorder) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func TestNativeWindowLoadsTheSignedInPage(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		t.Skip("no display")
	}
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	server, err := screens.Listen(s)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx) }()

	// The window loads the app through a recording proxy, which names the server's own
	// host to it, so the test sees each request and how it was answered.
	signIn, err := url.Parse(server.WindowURL())
	if err != nil {
		t.Fatal(err)
	}
	target := &url.URL{Scheme: signIn.Scheme, Host: signIn.Host}
	requests := &seen{hit: make(chan struct{}, 1)}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = target.Host
		if origin := r.In.Header.Get("Origin"); origin != "" {
			r.Out.Header.Set("Origin", target.Scheme+"://"+target.Host)
		}
	}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	front := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		proxy.ServeHTTP(rec, r)
		cookie := ""
		if len(r.Cookies()) > 0 {
			cookie = " cookie"
		}
		code := rec.code
		if code == 0 {
			code = http.StatusOK
		}
		requests.add(r.Method + " " + r.URL.Path + " " + http.StatusText(code) + cookie)
	})}
	go func() { _ = front.Serve(listener) }()
	defer func() { _ = front.Close() }()

	windowURL := *signIn
	windowURL.Host = listener.Addr().String()
	base := strings.TrimSuffix(signIn.Path, "/")

	// The window runs on this goroutine's thread; the check waits for the signed-in Today
	// page, its styles, and a request its scripts make once htmx has run.
	loaded := make(chan bool, 1)
	go func() {
		defer cancel()
		for {
			if requests.has("GET "+base+"/today OK cookie") && requests.has("GET "+base+"/static/app.css OK cookie") &&
				requests.has("GET "+base+"/today/count OK cookie") {
				loaded <- true
				return
			}
			select {
			case <-requests.hit:
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				loaded <- false
				return
			}
		}
	}()
	err = window.New().Run(ctx, window.Options{URL: windowURL.String(), Title: "Rolecall smoke test", Width: 900, Height: 700})
	if errors.Is(err, window.ErrNoDisplay) {
		t.Skip("no display the window can open on")
	}
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !<-loaded {
		requests.mu.Lock()
		defer requests.mu.Unlock()
		t.Fatalf("the window did not load the signed-in page and its assets; it asked for %q", requests.list)
	}
	// The first request is the sign-in link, answered without a cookie; none is refused.
	if !requests.has("GET "+base+"/ OK") || requests.has("GET "+base+"/ Unauthorized") {
		t.Errorf("sign-in requests %q", requests.list)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve: %v", err)
	}
}
