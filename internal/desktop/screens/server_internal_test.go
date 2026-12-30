package screens

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The limits a stuck or hostile client meets. Change one only with a reason.
func TestConnectionLimits(t *testing.T) {
	desktop, err := newServer()
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()
	server := desktop.httpServer()
	for name, limit := range map[string]struct{ got, want time.Duration }{
		"read header": {server.ReadHeaderTimeout, 5 * time.Second},
		"read":        {server.ReadTimeout, 30 * time.Second},
		"write":       {server.WriteTimeout, 60 * time.Second},
		"idle":        {server.IdleTimeout, 2 * time.Minute},
	} {
		if limit.got != limit.want {
			t.Errorf("%s timeout = %v, want %v", name, limit.got, limit.want)
		}
	}
	// Below this, cookies that another server on 127.0.0.1 sets lock the Owner out.
	if server.MaxHeaderBytes != 0 {
		t.Errorf("MaxHeaderBytes = %d, want Go's default of 1 MB", server.MaxHeaderBytes)
	}
}

// A POST that passes every check still cannot send more than a screen needs.
func TestPostBodyLimit(t *testing.T) {
	const limit = 1 << 20
	g := newGate("127.0.0.1:1")
	for _, tc := range []struct {
		size int
		over bool
	}{{limit, false}, {limit + 1, true}} {
		var read error
		reached := false
		next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			reached = true
			_, read = io.Copy(io.Discard, r.Body)
		})
		r := httptest.NewRequest(http.MethodPost, g.base+"/leads", strings.NewReader(strings.Repeat("x", tc.size)))
		r.Host = g.host
		r.Header.Set("Origin", "http://"+g.host)
		r.Header.Set(postTokenHeader, g.postToken)
		r.AddCookie(&http.Cookie{Name: g.cookieName, Value: g.session})
		g.protect(next).ServeHTTP(httptest.NewRecorder(), r)
		var tooLarge *http.MaxBytesError
		if !reached || errors.As(read, &tooLarge) != tc.over {
			t.Errorf("a body of %d bytes: reached the screen %v, read error %v; want it cut off: %v", tc.size, reached, read, tc.over)
		}
	}
}
