package sweep

// The one-Source check the Desktop app runs (ported from the Plugin's sweep script), through the same
// guarded transport as the Sweep. It writes nothing.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// checkTimeout bounds one Source check, so a slow board cannot hold a request open.
const checkTimeout = 20 * time.Second

// SourceCheck is what checking one Source found, formatted for Settings › Job boards.
type SourceCheck struct {
	Name   string `json:"name"` // the Source asked about
	OK     bool   `json:"ok"`
	Count  int    `json:"count"`
	Access string `json:"access"`
	Note   string `json:"note"`
}

// CheckSource fetches one Source of the registry and reports whether the Sweep can read
// it: an api Source's boards are collected, and a browser or manual Source's URL is
// fetched. It refuses local and private addresses through the guarded transport, is
// bounded by checkTimeout, and writes nothing. A name the registry does not hold is an
// error.
func (f Fetcher) CheckSource(ctx context.Context, s *store.Store, name string) (SourceCheck, error) {
	listing, err := ListSources(s)
	if err != nil {
		return SourceCheck{}, err
	}
	i := slices.IndexFunc(listing.Sources, func(src ListedSource) bool { return src.Name == name })
	if i < 0 {
		return SourceCheck{}, fmt.Errorf("no Source named %q", name)
	}
	src := listing.Sources[i]
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if src.Type == store.SourceAPI {
		return f.checkAPI(ctx, src)
	}
	return f.checkURL(ctx, src)
}

// checkAPI collects every board of an api Source, summing the postings it read. A board
// that fails, or leaves jobs out, is named in the note; the check still works when another board answers.
func (f Fetcher) checkAPI(ctx context.Context, src ListedSource) (SourceCheck, error) {
	get := func(url string) (string, error) { return f.Get(ctx, url, boardTimeout) }
	boardGet := func(url string) (string, error) { return f.GetBoard(ctx, url, boardTimeout) }
	quiet := func(url string) string { return f.GetQuiet(ctx, url, adTimeout) }
	platforms := Platforms(ctx, boardGet, get, quiet, func(string) bool { return false })
	i := slices.IndexFunc(platforms, func(p Platform) bool { return p.Name == src.Platform })
	if i < 0 {
		return SourceCheck{}, fmt.Errorf("%s: unknown platform %q", src.Name, src.Platform)
	}
	check := SourceCheck{Name: src.Name, Access: accessWorks}
	var failures []string
	for _, target := range src.Targets {
		got, err := platforms[i].Collect(target)
		short, err := incomplete(err)
		if short != nil {
			failures = append(failures, target+": "+short.Error())
		}
		if err != nil {
			check.Access = accessError
			var source *SourceError
			if errors.As(err, &source) {
				check.Access = source.Access
			}
			failures = append(failures, target+": "+err.Error())
			continue
		}
		check.OK = true
		check.Count += len(got)
	}
	if check.OK {
		check.Access = accessWorks
	}
	if len(failures) > 0 {
		check.Note = line(strings.Join(failures, "; "), MaxField)
	}
	return check, nil
}

// checkURL fetches a browser or manual Source's search page, reporting the access its
// response shows. A Source with no URL has nothing to fetch.
func (f Fetcher) checkURL(ctx context.Context, src ListedSource) (SourceCheck, error) {
	check := SourceCheck{Name: src.Name, Access: store.AccessUnknown}
	if src.URL == "" {
		check.Note = "nothing to fetch: it is searched by hand"
		return check, nil
	}
	if _, err := f.Fetch(ctx, src.URL, FetchOptions{Timeout: checkTimeout, HTMLOnly: true}); err != nil {
		var fetchErr *FetchError
		if errors.As(err, &fetchErr) {
			check.Access = accessOfFetch(fetchErr)
			check.Note = fetchErr.Message
		} else {
			check.Access = accessError
			check.Note = err.Error()
		}
		return check, nil
	}
	check.OK, check.Access = true, accessWorks
	return check, nil
}

// accessOfFetch is a fetch failure as the registry's access words: a status the access
// check names, else "error".
func accessOfFetch(e *FetchError) string {
	if e.Status == 0 {
		return accessError
	}
	return ClassifyAccess(e.Status, e.Body)
}
