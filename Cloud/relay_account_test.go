package main

import (
	bolt "go.etcd.io/bbolt"
	"testing"
	"time"
)

func TestAccountRelayUsage(t *testing.T) {
	b, e := openBusiness(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer b.db.Close()
	g := gateway{biz: b, signing: random(32)}
	base, _ := time.Parse(time.RFC3339, routeDay()+"T01:00:00+08:00")
	hit := func(device string, sec int, n int64) {
		g.tallyRelay("u", device, n, n == 0, base.Add(time.Duration(sec)*time.Second))
	}
	hit("A", 0, 100)
	hit("B", 1, 200)
	hit("A", 3, 300)
	hit("B", 5, 400)
	hit("B", 6, 0)
	hit("C", 7, 0)
	g.flushRoute()
	hit("A", 26, 500)
	hit("A", 29, 600)
	hit("A", 48, 0)
	g.flushRoute()
	if e = b.db.View(func(tx *bolt.Tx) error {
		x, e := g.relayTotals(tx, "u")
		if e != nil {
			return e
		}
		if x.Bytes != 2100 || x.Micros != 8000000 || x.LastInput != base.Unix()+6 {
			t.Fatalf("bad totals %+v", x)
		}
		y, e := g.relayTotals(tx, "other")
		if y.Bytes != 0 || y.LastInput != 0 {
			t.Fatal("cross-account")
		}
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
