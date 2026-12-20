package screens

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// recordFailures records each response of next with a server error in workspace's activity
// log, by its route pattern without base: the address can name an Application, and the
// body is a page.
func recordFailures(next http.Handler, workspace *store.Store, base string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(status, r)
		if status.code >= http.StatusInternalServerError {
			// ServeMux sets Pattern on the request it was handed, which is r.
			workspace.RecordActivity(store.Activity{Event: "http_error", Source: strings.Replace(r.Pattern, base, "", 1), Outcome: strconv.Itoa(status.code)})
		}
	})
}

// statusWriter notes the status a handler writes. It flushes, for the live-refresh stream,
// and unwraps, for http.ResponseController.
type statusWriter struct {
	http.ResponseWriter
	code    int
	written bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.written {
		w.code, w.written = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.written = true
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	w.written = true
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
