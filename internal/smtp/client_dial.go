package smtp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"
)

// ErrDestinationBlocked reports that an outbound SMTP destination resolved to
// a non-public IP address (loopback, RFC 1918 private, link-local, metadata,
// CGNAT, or special-purpose IPv6) while AllowPrivate is false.
var ErrDestinationBlocked = errors.New("destination address is not public")

var ipv6GlobalUnicast = netip.MustParsePrefix("2000::/3")

// prohibitedPrefixes blocks special-purpose ranges that pass netip's
// IsGlobalUnicast check (RFC 6890 / IANA special-purpose registries).
var prohibitedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // shared address space (CGNAT)
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved / broadcast
	netip.MustParsePrefix("2001::/23"),       // IETF protocol assignments (Teredo, ORCHID, benchmarking)
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("3fff::/20"),       // documentation (RFC 9637)
	netip.MustParsePrefix("2002::/16"),       // 6to4 (can embed private IPv4)
}

// isPublicIP reports whether ip is a globally routable public unicast IP.
// Zoned IPv6 addresses, IPv4-mapped private addresses, NAT64/translation
// prefixes, loopback, RFC 1918, link-local, and cloud metadata ranges are
// all rejected.
func isPublicIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() ||
		!ip.IsGlobalUnicast() {
		return false
	}
	// Restrict IPv6 to IANA global unicast (2000::/3). This rejects NAT64
	// (64:ff9b::/96, 64:ff9b:1::/48), IPv4-compatible (::/96),
	// IPv4-translated (::ffff:0:0:0/96), discard (100::/64), and deprecated
	// site-local (fec0::/10) in one check.
	if ip.Is6() && !ipv6GlobalUnicast.Contains(ip) {
		return false
	}
	for _, prefix := range prohibitedPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func defaultLookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// dialPublic resolves address, verifies every resolved IP is public, and
// dials the validated IP literal directly so DNS cannot rebind between check
// and connect.
func (c *Client) dialPublic(base func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("malformed destination address: %w", err)
		}
		addrs, err := c.resolvePublic(ctx, host)
		if err != nil {
			return nil, err
		}
		var errs []error
		for i, ip := range addrs {
			attemptCtx, cancel := perAddressContext(ctx, len(addrs)-i)
			conn, dialErr := base(attemptCtx, network, net.JoinHostPort(ip.String(), port))
			cancel()
			if dialErr == nil {
				return conn, nil
			}
			errs = append(errs, dialErr)
		}
		return nil, errors.Join(errs...)
	}
}

// minPerAddressDial is the least time one address gets, as in net.Dialer.
const minPerAddressDial = 2 * time.Second

// perAddressContext gives each remaining address an equal share of what is
// left of ctx's deadline, so one address that drops packets cannot use up the
// whole budget before a healthy one is tried (net.Dialer does the same when it
// is given a hostname; dialing validated literals one by one must keep that).
func perAddressContext(ctx context.Context, remaining int) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok || remaining <= 1 {
		return context.WithCancel(ctx)
	}
	share := time.Until(deadline) / time.Duration(remaining)
	if share < minPerAddressDial {
		share = minPerAddressDial
	}
	return context.WithTimeout(ctx, share)
}

func (c *Client) resolvePublic(ctx context.Context, host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		if !isPublicIP(literal) {
			return nil, ErrDestinationBlocked
		}
		return []netip.Addr{literal.Unmap()}, nil
	}
	lookup := c.lookupIP
	if lookup == nil {
		lookup = defaultLookupIP
	}
	addrs, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errors.New("destination host has no IP addresses")
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, addr := range addrs {
		if !isPublicIP(addr) {
			return nil, ErrDestinationBlocked
		}
		out = append(out, addr.Unmap())
	}
	return out, nil
}
