// Package ipaddr turns an IP address into the unit that limits count.
package ipaddr

import "net/netip"

// Bucket returns the name limits count an address under: the address
// itself for IPv4, and its /64 for IPv6. A /64 is the block one subscriber
// is normally given, so counting single IPv6 addresses would let one
// machine look like billions of callers.
func Bucket(addr netip.Addr) string {
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}

// IdentifiesSomeone reports whether an address can stand for one caller on
// the internet. Private, loopback, link-local and unspecified addresses
// cannot: every user behind a misconfigured proxy would share one.
func IdentifiesSomeone(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsValid() && addr.IsGlobalUnicast() && !addr.IsPrivate()
}
