package peer

import (
	"testing"
	"time"
)

func TestRouteMemory(t *testing.T) {
	now := time.Now()
	var h pathHistory
	k := pathKey{7}
	h.record(k, 4, now)
	if h.lookup(k, now) != 4 || h.lookup(pathKey{8}, now) != 0 || h.lookup(k, now.Add(5*time.Minute)) != 0 {
		t.Fatal("memory scope")
	}
	h.record(k, 6, now)
	if h.lookup(k, now) != 6 {
		t.Fatal("family change")
	}
	r := routeNet{primary: "stun:" + primaryDNS, preference: "auto"}
	r.hint.value.Store(&pathHint{family: 4})
	if r.InitialRank("10.0.1.4", "192.168.2.9") != 0 || r.InitialRank("10.0.1.4", "198.51.100.11") != 2 || r.InitialRank("2001:db8::1", "2001:db8::2") != 1 || r.InitialRank("fd00::1", "2001:db8::2") != 0 {
		t.Fatal("address ranking")
	}
	r.preference = "tailscale"
	if r.InitialRank("10.0.1.4", "198.51.100.11") != 0 {
		t.Fatal("manual selection")
	}
}

func TestPreferInitial(t *testing.T) {
	r := routeNet{preference: "auto", primary: "stun:" + primaryDNS}
	for _, tc := range []struct {
		current, other float64
		rank, next     int
		want           bool
	}{
		{.087, .030, 2, 0, true}, {.040, .037, 2, 0, false}, {.055, .054, 0, 1, true}, {.020, .080, 0, 2, false}, {.060, 0, 1, 2, false}, {.300, .267, 0, 0, false},
	} {
		if r.PreferInitial(tc.current, tc.other, tc.rank, tc.next) != tc.want {
			t.Fatal(tc)
		}
	}
	for _, r.preference = range []string{"native", "tailscale"} {
		if r.PreferInitial(.100, .020, 0, 0) {
			t.Fatal("manual preference overridden")
		}
	}
}
