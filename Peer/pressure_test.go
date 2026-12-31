package peer

import (
	"github.com/pion/rtcp"
	"testing"
	"time"
)

func TestVideoPressure(t *testing.T) {
	p := new(Link)
	now := time.Now()
	seq := uint32(100)
	tick := func(ssrc, packets uint32, loss uint8, want bool) {
		now = now.Add(time.Second)
		seq += packets
		p.vid.pressure.observe(now, 42, &rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{SSRC: ssrc, LastSequenceNumber: seq, FractionLost: loss}}})
		if p.VideoCongested() != want {
			t.Fatalf("seq %d loss %d want %v", seq, loss, want)
		}
	}
	tick(42, 100, 0, false)
	tick(42, 100, 9, false)
	tick(42, 100, 0, false)
	tick(42, 1, 255, false)
	tick(42, 1, 255, false)
	tick(75, 100, 90, false)
	tick(42, 100, 8, false)
	tick(42, 0, 8, false)
	tick(42, 100, 8, true)
	for range 7 {
		tick(42, 100, 1, true)
	}
	tick(42, 5, 0, true)
	for range 7 {
		tick(42, 100, 0, true)
	}
	tick(42, 100, 0, false)
}
func TestVideoPressureAcrossPeers(t *testing.T) {
	v, e := NewLink("", "")
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	h, e := NewLink("", "")
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	if e = v.EnableVideoReceiver(); e != nil {
		t.Fatal(e)
	}
	o, e := v.Offer()
	if e != nil {
		t.Fatal(e)
	}
	a, e := h.Answer(o)
	if e != nil {
		t.Fatal(e)
	}
	if e = v.Accept(a); e != nil || !v.Ready(5000) {
		t.Fatal(e)
	}
	senders := h.pc.GetSenders()
	if len(senders) != 1 {
		t.Fatalf("senders: %d", len(senders))
	}
	ssrc := uint32(senders[0].GetParameters().Encodings[0].SSRC)
	for seq := uint32(1000000); seq <= 1000200; seq += 100 {
		if seq > 1000000 {
			time.Sleep(620 * time.Millisecond)
		}
		if err := v.pc.WriteRTCP([]rtcp.Packet{&rtcp.ReceiverReport{SSRC: 123, Reports: []rtcp.ReceptionReport{{SSRC: ssrc, LastSequenceNumber: seq, FractionLost: 12}}}}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(time.Second)
	for !h.VideoCongested() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !h.VideoCongested() {
		t.Fatal("sender missed RTCP loss reports")
	}
	if err := h.WriteVideo([]byte{7}, []byte{0, 0, 0, 3, 0x65, 1, 0x80}, 3000); err != nil {
		t.Fatal(err)
	}
}

func TestSevereVideoLoss(t *testing.T) {
	p := new(Link)
	now := time.Now()
	for i, seq := range []uint32{100, 200, 400} {
		p.vid.pressure.observe(now.Add(time.Duration(i)*time.Second), 42, &rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{SSRC: 42, LastSequenceNumber: seq, FractionLost: 44}}})
		if p.VideoCongested() != (i == 2) {
			t.Fatal(i)
		}
	}
}
