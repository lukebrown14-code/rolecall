package build

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestOnlyPublicAddressesArePublic(t *testing.T) {
	for _, address := range []string{
		"127.0.0.1", "127.8.8.8", "0.0.0.0", "0.1.2.3", "10.0.0.1", "172.16.5.4", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "198.18.0.1", "192.0.2.1", "224.0.0.1", "240.0.0.1",
		"255.255.255.255", "::", "::1", "fe80::1", "fc00::1", "fd00:ec2::254", "fec0::1", "ff02::1",
		"64:ff9b::7f00:1", "2002:7f00:1::", "2001::1", "2001:db8::1", "100::1",
	} {
		if isPublic(netip.MustParseAddr(address)) {
			t.Errorf("%s counts as public", address)
		}
	}
	for _, address := range []string{"93.184.215.14", "8.8.8.8", "2606:4700:4700::1111"} {
		if !isPublic(netip.MustParseAddr(address)) {
			t.Errorf("%s does not count as public", address)
		}
	}
}

// The check is on the address dialled, so a name that resolves to this machine and an
// IPv4 address written as IPv6 are refused too. No request reaches the server.
func TestAGuardedFetchNeverReachesThisMachine(t *testing.T) {
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer server.Close()
	port := server.URL[strings.LastIndex(server.URL, ":"):]

	links := []string{server.URL, "http://localhost" + port, "http://[::ffff:127.0.0.1]" + port, "http://0.0.0.0" + port}
	for link, result := range probeAll(t.Context(), nil, links) {
		if result.verdict != linkLocal {
			t.Errorf("%s: verdict %d (%s), want local", link, result.verdict, result.detail)
		}
	}
	if reached {
		t.Error("a request reached the server")
	}
}

// A redirect is checked like the first address. The first server stands for a public one.
func TestARedirectToALocalAddressIsRefused(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.2:9/secret", http.StatusFound)
	}))
	defer server.Close()
	only := netip.MustParseAddr("127.0.0.1")
	transport := transportAllowing(func(a netip.Addr) bool { return a == only })

	got := probeAll(t.Context(), transport, []string{server.URL})[server.URL]
	if got.verdict != linkLocal {
		t.Errorf("verdict %d (%s), want local", got.verdict, got.detail)
	}
}

func TestProbeVerdicts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != linkAgent {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		switch r.URL.Path {
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/blocked":
			w.WriteHeader(http.StatusForbidden)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/moved":
			http.Redirect(w, r, "/empty", http.StatusMovedPermanently)
		}
	}))
	defer server.Close()
	want := map[string]verdict{
		"/empty": linkOK, "/moved": linkOK, "/gone": linkDead, "/blocked": linkUnverified, "/loop": linkUnverified,
	}
	var links []string
	for path := range want {
		links = append(links, server.URL+path)
	}
	results := probeAll(t.Context(), http.DefaultTransport, append(links, "https://", "https://a.test/100%"))
	for path, verdict := range want {
		if got := results[server.URL+path]; got.verdict != verdict {
			t.Errorf("%s: verdict %d (%s), want %d", path, got.verdict, got.detail, verdict)
		}
	}
	if got := results["https://"]; got.verdict != linkUnreachable {
		t.Errorf("no host: %+v", got)
	}
	if got := results["https://a.test/100%"]; got.verdict != linkUnverified {
		t.Errorf("an address Go cannot parse: %+v", got)
	}
}

// From the Plugin's urlcheck tests.
func TestURLsInTrimsMarkdownPunctuation(t *testing.T) {
	text := "See [site](https://a.test/p) and https://b.test/x_(y). Also https://c.test/z, ok. https://c.test/z"
	want := []string{"https://a.test/p", "https://b.test/x_(y)", "https://c.test/z"}
	if got := urlsIn(text); !slices.Equal(got, want) {
		t.Errorf("urlsIn = %q, want %q", got, want)
	}
}
