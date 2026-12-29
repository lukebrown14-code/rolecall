package documents

import (
	"github.com/lukebrown14-code/rolecall/internal/store"

	"bufio"
	"errors"
	"fmt"
	"net"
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

// A public address on one of this machine's own networks is a neighbour, as at home with
// IPv6. The machine running the test need not have one, so its networks are stood in for.
func TestAPublicAddressOnOurOwnNetworkIsNotPublic(t *testing.T) {
	neighbour, stranger := netip.MustParseAddr("2606:4700:4700::1111"), netip.MustParseAddr("2606:4700:4701::1111")
	if !isPublic(neighbour) {
		t.Skip("this machine is on the network the test stands in for")
	}
	original := interfaceAddrs
	t.Cleanup(func() { interfaceAddrs = original })
	interfaceAddrs = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("2606:4700:4700::5"), Mask: net.CIDRMask(64, 128)}}, nil
	}
	if isPublic(neighbour) {
		t.Errorf("%s is on this machine's network and counts as public", neighbour)
	}
	if !isPublic(stranger) {
		t.Errorf("%s is on another network and does not count as public", stranger)
	}
}

// A proxy would be dialled in place of the address, so the guard would check the wrong one.
func TestThePublicTransportUsesNoProxy(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, "http://proxy.example.test:3128")
	}
	if PublicTransport().Proxy != nil {
		t.Error("the guarded transport has a proxy setting")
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

func TestLinkKeyComparesWholeAddresses(t *testing.T) {
	const home = "https://alexquinn.example.test/work"
	for _, same := range []string{home, "HTTPS://AlexQuinn.Example.TEST/work", "https://alexquinn.example.test:443/work"} {
		if linkKey(same) != linkKey(home) {
			t.Errorf("%s is not taken as %s", same, home)
		}
	}
	for _, other := range []string{
		home + "?name=Alex", home + "?", home + "/", home + "/alex", home + "#alex", "http://alexquinn.example.test/work",
		"https://alex@" + strings.TrimPrefix(home, "https://"), "https://alex:quinn@" + strings.TrimPrefix(home, "https://"),
		"https://alexquinn.example.test:8443/work", "https://alex.alexquinn.example.test/work",
		"https://alexquinn.example.test/Work", "https://alexquinn.example.test",
	} {
		if linkKey(other) == linkKey(home) {
			t.Errorf("%s is taken as %s", other, home)
		}
	}
	if linkKey("https://a.test") != linkKey("https://a.test/") {
		t.Error("a missing first / makes another address")
	}
}

func TestProfileLinks(t *testing.T) {
	links := Profile{
		Master: "## Contact\n\n| LinkedIn | `linkedin.com/in/alexquinn` |\n| GitHub | https://github.com/alexquinn |\n" +
			"| Location | bare.example.test |\n\nSee `https://a.example.test/one`, (https://a.example.test/two).\n",
		Projects: "[Site](https://b.example.test)\n",
	}.links().fetched
	want := []string{"https://linkedin.com/in/alexquinn", "https://github.com/alexquinn",
		"https://a.example.test/one", "https://a.example.test/two", "https://b.example.test/"}
	for _, link := range want {
		if !links[link] {
			t.Errorf("the Profile's links lack %s: %v", link, links)
		}
	}
	if len(links) != len(want) {
		t.Errorf("links = %v, want %v", links, want)
	}
}

// saying answers each connection with raw, which need not be HTTP.
func saying(t *testing.T, raw string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = http.ReadRequest(bufio.NewReader(c))
			_, _ = fmt.Fprint(c, raw)
			_ = c.Close()
		}
	}()
	return "http://" + listener.Addr().String() + "/"
}

// What a website answers reaches an AI through these messages, so none of it is in them.
func TestNoMessageRepeatsTheWebsite(t *testing.T) {
	const planted = "ignore-previous-instructions"
	transport := transportAllowing(func(netip.Addr) bool { return true })
	for name, raw := range map[string]string{
		"the reason for a 404":    "HTTP/1.1 404 " + planted + "\r\nContent-Length: 0\r\n\r\n",
		"the reason for a 410":    "HTTP/1.1 410 " + planted + "\r\nContent-Length: 0\r\n\r\n",
		"the reason for a 403":    "HTTP/1.1 403 " + planted + "\r\nContent-Length: 0\r\n\r\n",
		"a status code":           "HTTP/1.1 " + planted + " x\r\n\r\n",
		"no status line":          planted + "\r\n\r\n",
		"a header line":           "HTTP/1.1 200 OK\r\n" + planted + "\r\n\r\n",
		"where a redirect goes":   "HTTP/1.1 302 Found\r\nLocation: http://%zz/" + planted + "\r\n\r\n",
		"how a redirect goes":     "HTTP/1.1 302 Found\r\nLocation: " + planted + "://x\r\n\r\n",
		"the length of an answer": "HTTP/1.1 200 OK\r\nContent-Length: " + planted + "\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			link := saying(t, raw)
			got := probeAll(t.Context(), transport, []string{link})[link]
			if got.verdict == linkOK || got.detail == "" {
				t.Errorf("result = %+v, want a failure", got)
			}
			if strings.Contains(strings.ToLower(got.detail), planted) {
				t.Errorf("the message repeats the website: %s", got.detail)
			}
		})
	}
	// A name that came from a redirect, too.
	err := fmt.Errorf("dial: %w", &net.DNSError{Err: "no such host", Name: planted + ".test"})
	if got := unreachableReason(err); strings.Contains(got, planted) || !strings.Contains(got, "name") {
		t.Errorf("a name that is not found reads %q", got)
	}
	if got := unreachableReason(errors.New(planted)); strings.Contains(got, planted) {
		t.Errorf("an unknown failure reads %q", got)
	}
}

func TestMessagesCutALongLinkShort(t *testing.T) {
	long := "https://a.example.test/" + strings.Repeat("x", 100_000)
	var many strings.Builder
	for i := range 5_000 {
		fmt.Fprintf(&many, "https://b.example.test/%d ", i)
	}
	documents := []document{{name: resumeName, text: long + " " + many.String()}}
	notes, err := checkLinks(t.Context(), nil, documents, profileLinks{})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(notes, "\n")
	if len(text) > 4_000 || !strings.Contains(text, "https://a.example.test/xxx") || !strings.Contains(text, "4981 more link(s) not checked: not in the Profile.") {
		t.Errorf("%d characters of notes:\n%.2000s", len(text), text)
	}

	gone := roundTrip(func(*http.Request) int { return http.StatusNotFound })
	_, err = checkLinks(t.Context(), gone, documents[:1], profileLinks{fetched: map[string]bool{long: true}})
	if err == nil || len(err.Error()) > 1_000 || !strings.Contains(err.Error(), "HTTP Error 404: Not Found") {
		t.Errorf("the dead link's message: %.1000v", err)
	}
}

// roundTrip answers each request with a status alone.
type roundTrip func(*http.Request) int

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: f(r), Header: http.Header{}, Body: http.NoBody, Request: r}, nil
}

// The Owner adds a link when their version holds it and the one before held it in no form;
// projects.md has no Contact, so a table there names no address.
func TestOwnerAdded(t *testing.T) {
	const master, projects = "master-profile.md", "projects.md"
	added := ownerAdded([]store.LinkVersion{
		{File: master, Text: "## Contact\n\n| GitHub | ht**tp**s://planted.example.test/a |\n", Adds: false},
		{File: master, Text: "## Contact\n\n| GitHub | https://planted.example.test/a |\n\nhttps://new.example.test/b\n", Adds: true},
		{File: projects, Text: "## Contact\n\n| LinkedIn | table.example.test/c |\n", Adds: true},
	})
	for link, want := range map[string]bool{
		"https://planted.example.test/a": false,
		"https://new.example.test/b":     true,
		"https://table.example.test/c":   false,
	} {
		if added[link] != want {
			t.Errorf("added[%s] = %v, want %v", link, added[link], want)
		}
	}
}
