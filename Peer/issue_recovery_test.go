package peer

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/pion/ice/v4"
)

func TestConfirmedBackupRestoresProbeBudget(t *testing.T) {
	p := newPathPlanner()
	m := &pathSample{attempts: 3}
	p.paths[2] = m
	now := time.Now()
	m.observe(samplePath(2, 1, 30), false, now)
	for i := 2; i <= 5; i++ {
		now = now.Add(time.Second)
		path := samplePath(2, i, 30)
		if len(p.probes(now, 1, []ice.CandidatePath{path}, true, false)) != 1 || m.attempts != 0 {
			t.Fatal("healthy probe consumed budget")
		}
		m.observe(path, false, now)
	}
	now = now.Add(time.Second)
	paths := []ice.CandidatePath{{ID: 2}}
	for i := 0; i < 4; i++ {
		got := p.probes(now.Add(time.Duration(i)*time.Second), 1, paths, true, false)
		if (len(got) == 1) != (i < 3) {
			t.Fatalf("retry %d: %v", i, got)
		}
	}
}
func TestInputResyncWithoutReplay(t *testing.T) {
	p := &fakeInput{acks: []string{`{"id":"old"}`, `{"id":"b"}`, `{"id":"b"}`, `{"id":"c","reason":"blocked"}`}}
	l := inputLane{link: p}
	for _, id := range []string{"a", "b"} {
		if _, err := l.send([]byte(`{"id":"` + id + `","gesture":{"padWheel":{}}}`)); err != nil {
			t.Fatal(err)
		}
	}
	got, e := l.send([]byte(`{"id":"C","gesture":{"click":{}}}`))
	if e != nil || got.(map[string]string)["reason"] != "blocked" || len(l.pending) != 0 || p.sent != 3 {
		t.Fatal(got, e, p.sent)
	}
	for i := 0; i < 12; i++ {
		if _, e := l.send([]byte(`{"id":"timeout","gesture":{"click":{}}}`)); e == nil || len(l.pending) != 0 {
			t.Fatal("unconfirmed action retained")
		}
	}
}
func TestRejectedAnswerPreservesUpdates(t *testing.T) {
	a, e := NewViewerLink("", "", "auto", false)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	a.EnableTrickle()
	offer, e := a.Offer()
	if e != nil {
		t.Fatal(e)
	}
	b, e := NewAnswerLink("", offer)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	ans, e := b.Answer(offer)
	if e != nil {
		t.Fatal(e)
	}
	if a.Accept("not an SDP") == nil {
		t.Fatal("invalid answer accepted")
	}
	if e = a.Accept(ans); e != nil {
		t.Fatal(e)
	}
	a.updates.Lock()
	defer a.updates.Unlock()
	if !a.updates.enabled {
		t.Fatal("updates disabled")
	}
}
func TestOpeningCooldownPreservesBudget(t *testing.T) {
	_, v, _ := openingPair(t)
	now := time.Now()
	v.openingDeadline(now)
	v.wire.lastRefresh.Store(time.Since(v.wire.origin).Microseconds() + 1)
	delay := v.openingDeadline(now.Add(1200 * time.Millisecond))
	if v.vid.openingChecks.Load() != 0 || delay <= 0 || delay > 260*time.Millisecond {
		t.Fatal(v.vid.openingChecks.Load(), delay)
	}
	v.wire.lastRefresh.Store(0)
	v.openingDeadline(now.Add(1500 * time.Millisecond))
	if v.vid.openingChecks.Load() != 1 || v.wire.refreshCount.Load() != 1 {
		t.Fatal("retry lost")
	}
}

func TestMappingSlotAndDialFailureRetry(t *testing.T) {
	SetMappingAllowed(true)
	defer SetMappingAllowed(false)
	a, b := newPortSession(false), newPortSession(false)
	defer a.cancel()
	defer b.cancel()
	if !a.reserve() {
		t.Fatal("reserve")
	}
	defer a.release()
	calls := 0
	try := func() {
		b.startMapping(netip.MustParseAddrPort("192.168.1.20:54321"), netip.MustParseAddr("192.168.1.1"), func(string, *net.UDPAddr, *net.UDPAddr) (*net.UDPConn, error) {
			calls++
			return nil, net.ErrClosed
		})
	}
	try()
	if calls != 0 {
		t.Fatal("overlapping lease")
	}
	a.release()
	try()
	try()
	if calls != 2 {
		t.Fatal("transient failure blocked retry", calls)
	}
	SetMappingAllowed(false)
	try()
	if calls != 2 {
		t.Fatal("revoked grant reused")
	}
}

func TestDroppedCompleteFrameRetriesUntilIDR(t *testing.T) {
	h, v, _ := openingPair(t)
	write := func(kind byte, ts int64) {
		b := binary.BigEndian.AppendUint32(nil, 601)
		b = append(b, kind)
		b = append(b, bytes.Repeat([]byte{0xb1}, 600)...)
		if e := h.WriteVideo([]byte{7}, b, ts); e != nil {
			t.Fatal(e)
		}
	}
	v.wire.lastRefresh.Store(time.Since(v.wire.origin).Microseconds() + 1)
	write(0x41, 3000)
	for i := 1; i <= 2; i++ {
		end := time.Now().Add(1700 * time.Millisecond)
		for !h.TakeVideoRefresh() {
			if time.Now().After(end) {
				t.Fatal("lost refresh", i, v.VideoDiagnostics())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	write(0x65, 6000)
	if packet, e := v.ReadVideo(700); e != nil || len(packet) <= 5 {
		t.Fatal("no keyframe", e)
	}
	time.Sleep(1100 * time.Millisecond)
	if h.TakeVideoRefresh() {
		t.Fatal("feedback still active after recovery")
	}
}
