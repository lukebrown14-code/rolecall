package mcp

import (
	"net/url"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// Option changes how a table of tools is served. Without any, a tool reaches the web
// through the zero sweep.Fetcher and keeps no record.
type Option func(*options)

type options struct {
	fetcher sweep.Fetcher
	record  func(FetchRecord)
}

// WithFetcher sets how fetch_ad, run_sweep and check_listings reach the web. Production
// leaves the zero sweep.Fetcher; a test serves recorded pages through it.
func WithFetcher(f sweep.Fetcher) Option {
	return func(o *options) { o.fetcher = f }
}

func optionsOf(opts []Option) options {
	o := options{record: func(FetchRecord) {}}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// FetchRecord is one call of a tool that sends an address the model wrote to the web: the
// host it named, when, and how the call ended (ok, or a failure kind such as too_long or
// not_found). It never holds the path, the query string or the page, because those are
// where data the model was talked into sending would be.
type FetchRecord struct {
	Tool    string
	Host    string
	At      time.Time
	Outcome string
}

// WithFetchRecord has record called once for each fetch_ad call, after it ends. It runs on
// the call's goroutine, so it must return quickly; nil keeps no record.
func WithFetchRecord(record func(FetchRecord)) Option {
	return func(o *options) {
		if record != nil {
			o.record = record
		}
	}
}

// hostOf is the host link names, lower case, or "" when it names none.
func hostOf(link string) string {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
