package netiputil

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ParseTrustedProxies parses a list of IP addresses or CIDR ranges into normalized netip.Prefix values.
// Single IPs are converted into host prefixes (/32 for IPv4, /128 for IPv6).
// Returns an error immediately if any non-empty entry is invalid (fail-fast configuration).
func ParseTrustedProxies(raw []string) ([]netip.Prefix, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	prefixes := make([]netip.Prefix, 0, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "/") {
			p, err := netip.ParsePrefix(trimmed)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", trimmed, err)
			}
			addr := p.Addr().Unmap()
			bits := p.Bits()
			// If an IPv4-mapped IPv6 CIDR (::ffff:a.b.c.d/104) was supplied, adjust prefix bits to IPv4 space.
			if p.Addr().Is4In6() && bits >= 96 {
				bits -= 96
			}
			prefixes = append(prefixes, netip.PrefixFrom(addr, bits).Masked())
			continue
		}
		addr, err := netip.ParseAddr(strings.Trim(trimmed, "[]"))
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy IP %q: %w", trimmed, err)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	if len(prefixes) == 0 {
		return nil, nil
	}
	return prefixes, nil
}

// ClientIP resolves the canonical client IP address for r without trusting spoofable forwarding headers.
//
// Security invariants:
//   - Direct peer IP is always extracted from r.RemoteAddr (supporting IPv4, IPv6 [::1]:port, and bare IPs).
//   - If trusted is empty OR the direct peer IP is NOT contained in any trusted prefix, X-Forwarded-For
//     is completely ignored and the direct peer IP is returned.
//   - If the direct peer IP IS trusted, X-Forwarded-For is walked right-to-left skipping trusted proxy hops,
//     returning the right-most untrusted valid IP (falling back to the direct peer IP if malformed or absent).
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	if r == nil {
		return "unknown"
	}

	directAddr, rawRemote, ok := parseRemoteAddr(r.RemoteAddr)
	if !ok {
		if rawRemote == "" {
			return "unknown"
		}
		return rawRemote
	}

	if len(trusted) == 0 || !isTrustedAddr(directAddr, trusted) {
		return directAddr.String()
	}

	xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if xff == "" {
		return directAddr.String()
	}

	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(parts[i])
		if candidate == "" {
			return directAddr.String()
		}
		addr, valid := parseHeaderIP(candidate)
		if !valid {
			return directAddr.String()
		}
		if !isTrustedAddr(addr, trusted) {
			return addr.String()
		}
	}

	return directAddr.String()
}

func isTrustedAddr(addr netip.Addr, trusted []netip.Prefix) bool {
	addr = addr.Unmap()
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func parseRemoteAddr(remoteAddr string) (netip.Addr, string, bool) {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return netip.Addr{}, "", false
	}
	if ap, err := netip.ParseAddrPort(trimmed); err == nil {
		return ap.Addr().Unmap(), trimmed, true
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		if addr, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
			return addr.Unmap(), trimmed, true
		}
	}
	if addr, err := netip.ParseAddr(strings.Trim(trimmed, "[]")); err == nil {
		return addr.Unmap(), trimmed, true
	}
	return netip.Addr{}, trimmed, false
}

func parseHeaderIP(raw string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return netip.Addr{}, false
	}
	if addr, err := netip.ParseAddr(strings.Trim(trimmed, "[]")); err == nil {
		return addr.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(trimmed); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}
