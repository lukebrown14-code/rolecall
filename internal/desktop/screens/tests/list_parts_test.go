package screens_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An htmx request is answered with the parts it swaps, and a page load with a list or a
// record, never both.
func TestListAnswersOnlyThePartsARequestSwaps(t *testing.T) {
	t.Parallel()
	s := startLists(t, testenv.ImportedFixture(t, fixture))
	const queue, record, page = `id="row-list"`, `id="record-body"`, `class="spine`
	const beside = `id="selects"` // the counts come with every answer about a list
	for _, tc := range []struct {
		name, address, target, trigger string
		want, not                      []string
	}{
		{"a list", "/leads", "", "", []string{page, queue, beside}, []string{record}},
		{"a record", "/leads?app=SWE%2Ffern", "", "", []string{page, record}, []string{queue, beside}},
		{"a refreshed list", "/applications", "rows", "rows", []string{queue, beside, `id="queue-foot"`, `id="columns"`, `#list-head"`, `#list-count"`}, []string{page, record}},
		{"a refreshed record", "/leads?app=SWE%2Ffern", "record-body", "record-body", []string{record}, []string{page, queue, beside}},
		{"a filter", "/leads?q=fern", "row-list", "list-form", []string{queue, beside}, []string{page, record}},
		{"a record that has gone", "/leads?app=SWE%2Fgone", "record-body", "record-body", []string{record}, []string{page, queue}},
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
