package ipaddr

import (
	"net/netip"
	"testing"
)

func TestBucket(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.7":                   "203.0.113.7",
		"::ffff:203.0.113.7":            "203.0.113.7",
		"2001:db8:1:2:aaaa:bbbb:cccc:1": "2001:db8:1:2::/64",
		"2001:db8:1:2::9":               "2001:db8:1:2::/64",
		"fe80::1%eth0":                  "fe80::/64",
	} {
		if got := Bucket(netip.MustParseAddr(in)); got != want {
			t.Errorf("Bucket(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestIdentifiesSomeone(t *testing.T) {
	for in, want := range map[string]bool{
		"203.0.113.7": true, "2001:db8::1": true, "::ffff:203.0.113.7": true,
		"10.1.2.3": false, "192.168.1.1": false, "172.16.0.1": false, "127.0.0.1": false, "::1": false,
		"169.254.1.1": false, "fe80::1": false, "fd00::1": false, "0.0.0.0": false, "::": false, "::ffff:10.0.0.1": false,
	} {
		if got := IdentifiesSomeone(netip.MustParseAddr(in)); got != want {
			t.Errorf("IdentifiesSomeone(%s) = %v, want %v", in, got, want)
		}
	}
}
