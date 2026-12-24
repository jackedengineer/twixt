package httpx

import (
	"net/http"
	"testing"
)

func TestClientIP(t *testing.T) {
	for _, c := range []struct {
		name, remote string
		forwarded    []string
		proxies      int
		want         string
	}{
		{"no proxy: the connection", "203.0.113.7:4000", nil, 0, "203.0.113.7"},
		{"no proxy: a forged header is ignored", "203.0.113.7:4000", []string{"198.51.100.1"}, 0, "203.0.113.7"},
		{"one proxy: the entry it appended", "10.0.0.2:4000", []string{"198.51.100.1"}, 1, "198.51.100.1"},
		{"one proxy: entries the client wrote are ignored", "10.0.0.2:4000", []string{"1.1.1.1, 198.51.100.1"}, 1, "198.51.100.1"},
		{"two proxies: two from the right", "10.0.0.2:4000", []string{"1.1.1.1, 198.51.100.1", "10.0.0.9"}, 2, "198.51.100.1"},
		{"fewer entries than proxies: the connection", "10.0.0.2:4000", []string{"198.51.100.1"}, 2, "10.0.0.2"},
		{"an entry that is not an address: the connection", "10.0.0.2:4000", []string{"unknown"}, 1, "10.0.0.2"},
		{"IPv6 is reduced to its /64", "[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:4000", nil, 0, "2001:db8:1:2::/64"},
		{"IPv4 written as IPv6 is IPv4", "[::ffff:203.0.113.7]:4000", nil, 0, "203.0.113.7"},
	} {
		r, _ := http.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.remote
		for _, f := range c.forwarded {
			r.Header.Add("X-Forwarded-For", f)
		}
		if got := ClientIP(r, c.proxies); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
