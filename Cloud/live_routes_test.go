package main

import (
	"testing"
	"time"
)

func TestViewerSample(t *testing.T) {
	var m liveRoutes
	m.record("a", "1", "relay")
	m.record("a", "1", "direct")
	m.record("a", "2", "direct")
	m.record("b", "2", "relay")
	m.record("c", "2", "invalid")
	m.viewers["stale"] = viewerSample{at: time.Now().Add(-17 * time.Second), user: "expired", route: "relay"}
	if v := m.snapshot(); v["direct"] != 1 || v["relay"] != 1 || len(m.viewers) != 3 {
		t.Fatal(v)
	}
}

func TestSeparatePictureReplies(t *testing.T) {
	var m liveRoutes
	started := time.Now()
	m.observeReply("a", "pc", "relay", 200, "open", started)
	if m.snapshot()["relay"] != 0 {
		t.Fatal("opening counted as delivery")
	}
	m.observeReply("a", "pc", "relay", 512, "still", started)
	m.observeReply("a", "pc", "relay", 1024, "pull", started)
	m.observe("b", "pc", "relay", 1000)
	rows := m.snapshot()["relays"].([]relayRow)
	if len(rows) != 2 || rows[0].Still != 512 || rows[0].Pull != 1024 || rows[0].Bytes != 0 || rows[1].Bytes != 1000 {
		t.Fatal(rows)
	}
	m.record("a", "pc", "direct")
	m.observeReply("a", "pc", "relay", 512, "still", started)
	if m.snapshot()["direct"] != 1 {
		t.Fatal("stale screenshot replaced direct")
	}
}

func TestLiveOwnerSeesEveryRelayDevice(t *testing.T) {
	var m liveRoutes
	for i := 0; i < 72; i++ {
		m.observe("same", time.Unix(int64(i), 0).String(), "relay", int64(i))
	}
	if got := m.snapshot(); got["relay"] != 1 || len(got["relays"].([]relayRow)) != 50 {
		t.Fatal("summary changed")
	}
	got := m.withProbes(nil, true)
	rows := got["relays"].([]relayRow)
	if got["relay"] != 1 || len(rows) != 72 || rows[0].Bytes != 71 || rows[71].Bytes != 0 {
		t.Fatal("incomplete account list")
	}
}
