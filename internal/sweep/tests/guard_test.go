package sweep_test

// The address guard: unlike the Python Sweep, a fetch never connects to this machine or a
// local network. Refused addresses are turned away before anything is sent, so these tests
// reach no network.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// guarded is the Fetcher Rolecall runs with: every connection goes through the real guard.
var guarded sweep.Fetcher

// openAddress lets the guarded transport reach server at host:port, and nothing else
// that it would refuse: the one way a test gets through the guard.
func openAddress(address string, server *httptest.Server) sweep.Fetcher {
	to := server.Listener.Addr().String()
	return sweep.Fetcher{Wrap: func(guarded *http.Transport) http.RoundTripper {
		guardedDial := guarded.DialContext
		guarded.DialContext = func(ctx context.Context, network, dialled string) (net.Conn, error) {
			if dialled == address {
				return (&net.Dialer{}).DialContext(ctx, network, to)
			}
			return guardedDial(ctx, network, dialled)
		}
		return guarded
	}}
}

// openTestServer opens a local httptest server to the Sweep's fetches.
func openTestServer(server *httptest.Server) sweep.Fetcher {
	return openAddress(server.Listener.Addr().String(), server)
}

// countingServer counts the requests that reach it.
func countingServer(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, "local page")
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

func refused(t *testing.T, web sweep.Fetcher, raw string) {
	t.Helper()
	body, err := web.Fetch(t.Context(), raw, sweep.FetchOptions{Timeout: 5 * time.Second})
	fe := fetchErrorOf(t, err)
	if body != "" || fe.Kind != "local_address" || !strings.Contains(fe.Message, "not fetched: a local network address") {
		t.Errorf("%s: body %q, error %+v; want it refused", raw, body, fe)
	}
}

func TestFetchRefusesLocalAddresses(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"http://127.0.0.1:9/", "http://127.8.9.1:9/", "http://0.0.0.0:9/", "http://localhost:9/",
		"http://10.0.0.1/", "http://172.16.0.1/", "http://192.168.1.1/", "http://100.64.0.1/",
		"http://169.254.169.254/latest/meta-data/", "http://224.0.0.1/", "http://255.255.255.255/",
		"http://[::1]:9/", "http://[::]:9/", "http://[fe80::1]/", "http://[fd00::1]/", "http://[fc00::1]/",
		"http://[ff02::1]/", "http://[::ffff:127.0.0.1]:9/", "http://[::ffff:10.0.0.1]/",
		"http://[64:ff9b::7f00:1]/", "http://[2002:7f00:1::]/",
		"https://127.0.0.1:9/", "https://[::1]:9/",
	} {
		refused(t, guarded, raw)
	}
}

func TestFetchNeverReachesALocalServer(t *testing.T) {
	t.Parallel()
	server, hits := countingServer(t)
	refused(t, guarded, server.URL)
	// A name is judged by the address it resolves to.
	refused(t, guarded, strings.Replace(server.URL, "127.0.0.1", "localhost", 1))
	if n := hits.Load(); n != 0 {
		t.Errorf("the local server answered %d times", n)
	}
}

func TestFetchRefusesARedirectToALocalAddress(t *testing.T) {
	t.Parallel()
	local, hits := countingServer(t)
	for _, target := range []string{local.URL, strings.Replace(local.URL, "127.0.0.1", "localhost", 1), "http://[::1]:9/", "http://192.168.1.1/"} {
		outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/twice" {
				http.Redirect(w, r, "/start", http.StatusFound)
				return
			}
			http.Redirect(w, r, target, http.StatusFound)
		}))
		// board.invalid stands for a public host: only its dial is let through.
		web := openAddress("board.invalid:80", outside)
		refused(t, web, "http://board.invalid/start")
		refused(t, web, "http://board.invalid/twice")
		outside.Close()
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("a redirect reached the local server %d times", n)
	}
}

func TestGetReportsARefusedAddressAsAFailedSource(t *testing.T) {
	t.Parallel()
	server, _ := countingServer(t)
	body, err := guarded.Get(t.Context(), server.URL, time.Second)
	if body != "" || err == nil || !strings.Contains(err.Error(), "local network address") {
		t.Fatalf("body %q, err %v", body, err)
	}
	if got := guarded.GetQuiet(t.Context(), server.URL, time.Second); got != "" {
		t.Fatalf("quiet body = %q", got)
	}
}
