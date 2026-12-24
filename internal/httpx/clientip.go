package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientIP returns the address a request came from, for rate limiting.
//
// trustedProxies is how many reverse proxies of our own sit in front of
// the server. Each appends the address it received the request from to
// X-Forwarded-For, so the client's address is that many entries from the
// right. Entries further left were written by the client and can say
// anything, so they are never used. With no proxies the header is ignored
// and the connection's own address is used.
//
// An IPv6 address is reduced to its /64, the block one subscriber is
// normally given, so one machine cannot look like billions of callers.
func ClientIP(r *http.Request, trustedProxies int) string {
	if trustedProxies > 0 {
		var hops []string
		for _, h := range r.Header.Values("X-Forwarded-For") {
			for _, part := range strings.Split(h, ",") {
				hops = append(hops, strings.TrimSpace(part))
			}
		}
		if len(hops) >= trustedProxies {
			if addr, err := netip.ParseAddr(hops[len(hops)-trustedProxies]); err == nil {
				return bucketOf(addr)
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return bucketOf(addr)
	}
	return host
}

func bucketOf(addr netip.Addr) string {
	addr = addr.Unmap()
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}
