package middleware

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

func ParseTrustedProxies(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}

	parts := strings.Split(raw, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		s := strings.TrimSpace(part)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", s, err)
			}
			prefixes = append(prefixes, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy IP %q: %w", s, err)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

func isTrustedIP(addr netip.Addr, trustedProxies []netip.Prefix) bool {
	for _, prefix := range trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// for now using client ip for rate limiting
// after auth i'll use userid for ratelimiting
func getClientIP(r *http.Request) string {
	return clientIP(r, nil)
}

func clientIP(r *http.Request, trustedProxies []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}

	remoteAddr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	remoteAddr = remoteAddr.Unmap()

	if !isTrustedIP(remoteAddr, trustedProxies) {
		return remoteAddr.String()
	}

	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		var leftmostValid string
		for i := len(parts) - 1; i >= 0; i-- {
			addr, parseErr := netip.ParseAddr(strings.TrimSpace(parts[i]))
			if parseErr != nil {
				break
			}
			addr = addr.Unmap()
			leftmostValid = addr.String()
			if !isTrustedIP(addr, trustedProxies) {
				return leftmostValid
			}
		}
		if leftmostValid != "" {
			return leftmostValid
		}
	}

	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		if addr, parseErr := netip.ParseAddr(strings.TrimSpace(xri)); parseErr == nil {
			return addr.Unmap().String()
		}
	}

	return remoteAddr.String()
}
