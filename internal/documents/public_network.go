package documents

// A guard for fetching web addresses that a job ad or an AI chose. It depends on nothing
// else here, so the Sweep's fetcher can use it too.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"syscall"
)

// ErrNotPublic is a connection refused because the address is this machine or one on a
// local network.
var ErrNotPublic = errors.New("not a public address")

var (
	// publicIPv6 is the IPv6 block public hosts are numbered from.
	publicIPv6 = netip.MustParsePrefix("2000::/3")
	// reservedRanges are the blocks that pass the standard library's global unicast test
	// and are still not a public host: shared and documentation ranges, and the IPv6
	// forms that carry an IPv4 address inside them.
	reservedRanges = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
	}
)

// PublicTransport is an HTTP transport that connects only to public addresses. The
// address is checked as each connection is dialled, after the name is resolved, so a
// redirect or a name that resolves to a local address is refused with ErrNotPublic. It
// uses no proxy: a proxy would resolve the name out of the check's sight.
func PublicTransport() *http.Transport { return transportAllowing(isPublic) }

func transportAllowing(allow func(netip.Addr) bool) *http.Transport {
	dialer := &net.Dialer{
		ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
			to, err := netip.ParseAddrPort(address)
			if err != nil || !allow(to.Addr().Unmap()) {
				return ErrNotPublic
			}
			return nil
		},
	}
	return &http.Transport{DialContext: dialer.DialContext, ForceAttemptHTTP2: true, DisableKeepAlives: true}
}

// isPublic reports that addr is a host on the public internet. A public address inside
// one of this machine's own networks is local too, as IPv6 home networks are numbered.
func isPublic(addr netip.Addr) bool {
	if addr.Zone() != "" || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	if addr.Is6() && !publicIPv6.Contains(addr) {
		return false
	}
	holds := func(p netip.Prefix) bool { return p.Contains(addr) }
	return !slices.ContainsFunc(reservedRanges, holds) && !slices.ContainsFunc(localNetworks(), holds)
}

// interfaceAddrs is replaced by a test, which cannot choose the machine's own networks.
var interfaceAddrs = net.InterfaceAddrs

// localNetworks are the networks this machine's interfaces are on.
func localNetworks() []netip.Prefix {
	addrs, err := interfaceAddrs()
	if err != nil {
		return nil
	}
	var networks []netip.Prefix
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Bits() > 0 {
			networks = append(networks, p.Masked())
		}
	}
	return networks
}

// hostRecordKey is the context key WithHostRecord sets.
type hostRecordKey struct{}

// WithHostRecord is ctx with record told the host of each request a RecordHosts
// transport sends under it, redirects included, before it is sent.
func WithHostRecord(ctx context.Context, record func(host string)) context.Context {
	return context.WithValue(ctx, hostRecordKey{}, record)
}

// RecordHosts is next, telling each request's host to the record its context carries.
func RecordHosts(next http.RoundTripper) http.RoundTripper { return hostRecorder{next} }

type hostRecorder struct{ next http.RoundTripper }

func (h hostRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	if record, ok := r.Context().Value(hostRecordKey{}).(func(string)); ok && record != nil {
		record(strings.ToLower(r.URL.Hostname()))
	}
	return h.next.RoundTrip(r)
}
