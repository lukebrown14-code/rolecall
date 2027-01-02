package screens_test

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// benchApplications is the generated Workspace's size for the page benchmarks (AUD-033).
const benchApplications = 500

// BenchmarkPage draws each screen at benchApplications, as a full page load (which reads
// the Workspace again) and as an htmx request (which uses the snapshot).
func BenchmarkPage(b *testing.B) {
	s, err := store.OpenWorkspace(testenv.GenerateWorkspace(b, "../../../../examples/workspace", benchApplications))
	if err != nil {
		b.Fatal(err)
	}
	server, err := screens.Listen(s)
	if err != nil {
		_ = s.Close()
		b.Fatal(err)
	}
	b.Cleanup(server.Close)
	link, err := url.Parse(server.URL())
	if err != nil {
		b.Fatal(err)
	}
	base := strings.TrimSuffix(link.Path, "/")
	h := server.Handler()
	get := func(target string, htmx bool, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = link.Host
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	in := get(base+"/?t="+link.Query().Get("t"), false, nil)
	if in.Code != http.StatusOK || len(in.Result().Cookies()) != 1 {
		b.Fatalf("sign in: %d", in.Code)
	}
	cookie := in.Result().Cookies()[0]
	// What choosing a row asks for: the record alone.
	for _, page := range []string{"/today", "/leads", "/applications"} {
		row := regexp.MustCompile(`id="row-[^"]*" href="([^"]*)"`).FindStringSubmatch(get(base+page, false, cookie).Body.String())
		if row == nil {
			b.Fatalf("%s lists no row", page)
		}
		b.Run(strings.TrimPrefix(page, "/")+"-row", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				req := httptest.NewRequest(http.MethodGet, html.UnescapeString(row[1]), nil)
				req.Host = link.Host
				req.AddCookie(cookie)
				req.Header.Set("HX-Request", "true")
				req.Header.Set("HX-Target", "record")
				rec := httptest.NewRecorder()
				if h.ServeHTTP(rec, req); rec.Code != http.StatusOK {
					b.Fatalf("%s: status %d", page, rec.Code)
				}
			}
		})
	}
	for _, page := range []string{"/today", "/leads", "/applications", "/stats"} {
		for _, htmx := range []bool{false, true} {
			name := strings.TrimPrefix(page, "/")
			if htmx {
				name += "-htmx"
			}
			b.Run(name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if rec := get(base+page, htmx, cookie); rec.Code != http.StatusOK {
						b.Fatalf("%s: status %d", page, rec.Code)
					}
				}
			})
		}
	}
}
