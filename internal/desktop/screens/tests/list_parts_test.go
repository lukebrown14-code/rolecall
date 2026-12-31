package screens_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An htmx request is answered with the parts it swaps: choosing a row brings no queue, and
// refreshing the queue brings no record.
func TestListAnswersOnlyThePartsARequestSwaps(t *testing.T) {
	t.Parallel()
	s := startLists(t, testenv.ImportedFixture(t, fixture))
	const queue, record, page = `id="row-list"`, `id="record-body"`, `class="masthead`
	const beside = `id="selects"` // the counts and the chosen Application come with every answer
	for _, tc := range []struct {
		name, address, target, trigger string
		want, not                      []string
	}{
		{"a page load", "/leads?app=SWE%2Ffern", "", "", []string{page, queue, record, beside}, nil},
		{"a row", "/leads?app=SWE%2Ffern", "record", "row-SWE/fern", []string{record, beside, `id="queue-foot"`, `id="pane-name"`}, []string{page, queue}},
		{"a pipeline row", "/pipeline?app=SWE%2Ffern", "record", "row-SWE/fern", []string{record, beside, `id="pipeline-columns"`}, []string{page, queue}},
		{"a row that has gone", "/leads?app=SWE%2Fgone", "record", "row-SWE/gone", []string{record, queue, beside}, []string{page}},
		{"a refreshed queue", "/leads?app=SWE%2Ffern", "rows", "rows", []string{queue, beside}, []string{page, record}},
		{"a refreshed record", "/leads?app=SWE%2Ffern", "record-body", "record-body", []string{record, beside}, []string{page, queue}},
		{"a reading tab", "/leads?app=SWE%2Ffern&tab=notes", "record-body", "tab-notes", []string{record, queue, beside}, []string{page}},
		{"a filter", "/leads?q=fern", "row-list", "list-form", []string{record, queue, beside}, []string{page}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := s.send(http.MethodGet, tc.address, func(q *http.Request) {
				q.AddCookie(s.cookie)
				if tc.target != "" {
					q.Header.Set("HX-Request", "true")
					q.Header.Set("HX-Target", tc.target)
					q.Header.Set("HX-Trigger", tc.trigger)
				}
			})
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status %d, want 200", res.StatusCode)
			}
			got := body(t, res)
			says(t, got, tc.want...)
			for _, not := range tc.not {
				if strings.Contains(got, not) {
					t.Errorf("the answer holds %s, which the request does not swap", not)
				}
			}
		})
	}
}
