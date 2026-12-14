package ui_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// TestMain pins the environment (internal/testenv) so every rendered frame is the same on
// every machine: a developer's NO_COLOR, TERM=linux or LC_ALL=C would otherwise make goldens
// and glyph assertions disagree, and config.toml resolves under each test's temp home.
// Tests that exercise one of those modes (TestAsciiFallsBackWhenTheLocaleIsNotUTF8) set
// the variable themselves.
//
// Every fetch is refused unless a test serves its own pages (serveWeb), so no test reaches
// the network by typing a URL into the Add form.
func TestMain(m *testing.M) {
	// testenv.Main exits the process, so there is nothing to restore.
	sweep.WrapTransportForTests(func(*http.Transport) http.RoundTripper { return noWeb{} })
	testenv.Main(m)
}

type noWeb struct{}

func (noWeb) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no network in tests")
}
