package peer

import (
	"bytes"
	"encoding/binary"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
)

// Real SRTP and RTCP, but intentionally omit one packet at the source so
// transport-level retransmission cannot hide the missing picture.
func TestQuietDesktopRecovery(t *testing.T) {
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
		t.Fatal("connect", e)
	}
	b := binary.BigEndian.AppendUint32(nil, 2601)
	b = append(b, 0x65)
	b = append(b, bytes.Repeat([]byte{0xb1}, 2600)...)
	verify := func() {
		t.Helper()
		packet, err := v.ReadVideo(500)
		if err != nil || len(packet) < 5 || !bytes.Equal(packet[5:], b) {
			t.Fatalf("missing or corrupted picture: %d %v", len(packet), err)
		}
	}
	var stamp uint32
	complete := func() {
		t.Helper()
		stamp += 3000
		if e := h.WriteVideo([]byte{7}, b, int64(stamp)); e != nil {
			t.Fatal(e)
		}
		verify()
	}
	complete()
	unit, err := annex([]byte{7}, b)
	if err != nil {
		t.Fatal(err)
	}
	pay := codecs.H264Payloader{DisableStapA: true}
	parts := pay.Payload(1140, unit)
	if len(parts) != 4 {
		t.Fatal("packet fixture", len(parts))
	}
	send := func(i int) {
		t.Helper()
		if e := h.vid.tx.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, Timestamp: stamp, SequenceNumber: h.vid.seq + uint16(i) + 1, Marker: i == len(parts)-1}, Payload: parts[i]}); e != nil {
			t.Fatal(e)
		}
	}
	quiet := func() {
		t.Helper()
		time.Sleep(310 * time.Millisecond)
		if h.TakeVideoRefresh() {
			t.Fatal("unexpected refresh for intact, recovered or idle desktop")
		}
	}
	stamp += 3000
	send(0)
	send(1)
	send(3)
	time.Sleep(10 * time.Millisecond)
	send(2)
	h.vid.seq += uint16(len(parts))
	verify()
	quiet()
	for _, dropped := range []int{2, 3} {
		stamp += 3000
		start := time.Now()
		for i := range parts {
			if i != dropped {
				send(i)
			}
		}
		h.vid.seq += uint16(len(parts))
		for !h.TakeVideoRefresh() {
			if time.Since(start) > 450*time.Millisecond {
				t.Fatalf("no refresh after missing packet %d on idle desktop", dropped)
			}
			time.Sleep(time.Millisecond * 3)
		}
		t.Logf("lost packet %d: feedback after %s", dropped, time.Since(start))
		complete()
		quiet()
	}
}

// Drop encrypted datagrams after the sender's retransmission cache, not
// before packetization. No later IDR is available to disguise lost media.
type lossNet struct {
	transport.Net
	dropAllVideo   atomic.Bool
	limitVideo     atomic.Int32
	remaining      atomic.Int32
	burst          int32
	first          bool
	dropped        atomic.Int32
	beforeFeedback time.Duration
	feedbackDelay  time.Duration
	feedbackSent   atomic.Bool
}
type lossConn struct {
	transport.UDPConn
	network *lossNet
}

func (l *lossNet) ListenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error) {
	c, e := l.Net.ListenUDP(network, addr)
	if e != nil {
		return nil, e
	}
	return &lossConn{c, l}, nil
}
func (c *lossConn) WriteTo(b []byte, dst net.Addr) (int, error) {
	if len(b) > 12 && b[0]>>6 == 2 && b[1]&127 >= 96 && (c.network.dropAllVideo.Load() || (c.network.limitVideo.Load() > 0 && len(b) > int(c.network.limitVideo.Load()))) {
		c.network.dropped.Add(1)
		return len(b), nil
	}
	if len(b) > 12 && b[0]>>6 == 2 && b[1]&127 >= 96 && c.network.remaining.Load() > 0 &&
		((!c.network.first && len(b) > 500) || c.network.first && binary.BigEndian.Uint16(b[2:4]) == 1) {
		if c.network.remaining.Add(-1) < c.network.burst {
			c.network.dropped.Add(1)
			return len(b), nil
		}
	}
	// A retransmission can arrive on another goroutine before the original
	// feedback write returns to update the NACK counters.
	delay := c.network.feedbackDelay
	feedback := delay != 0 && len(b) > 8 && b[0]>>6 == 2 && b[1] == 205
	if c.network.beforeFeedback > 0 && len(b) > 8 && b[0]>>6 == 2 && b[1] == 205 {
		time.Sleep(c.network.beforeFeedback)
		c.network.feedbackSent.Store(true)
	}
	n, err := c.UDPConn.WriteTo(b, dst)
	if feedback && err == nil {
		c.network.feedbackSent.Store(true)
		time.Sleep(delay)
	}
	return n, err
}

func TestRepairPacedPicture(t *testing.T) {
	repairPacedPicture(t, 1, "middle", 0)
}

func TestRepairCellularBurst(t *testing.T) {
	repairPacedPicture(t, 12, "cell", 44*time.Millisecond)
}

func TestRepairBurstPicture(t *testing.T) {
	repairPacedPicture(t, 12, "middle", 0)
}

func TestRepairTerminalPacket(t *testing.T) {
	repairPacedPicture(t, 1, "terminal", 0)
}

func TestRepairFirstIdentity(t *testing.T) {
	repairPacedPicture(t, 1, "first", 0)
}

func TestRepairBeforeFeedbackWriteReturns(t *testing.T) {
	repairPacedPicture(t, 1, "terminal", 25*time.Millisecond)
}

func repairPacedPicture(t *testing.T, burst int32, position string, feedbackDelay time.Duration) {
	base, e := stdnet.NewNet()
	if e != nil {
		t.Fatal(e)
	}
	n := &lossNet{Net: base, burst: burst, first: position == "first"}
	h, e := linkOnNetwork("", "", "auto", false, n)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	var v *Link
	feedback := &lossNet{Net: base, feedbackDelay: feedbackDelay}
	if position == "cell" {
		feedback.beforeFeedback = feedbackDelay
		feedback.feedbackDelay = 0
	}
	if feedbackDelay > 0 {
		v, e = linkOnNetwork("", "", "auto", false, feedback)
	} else {
		v, e = NewLink("", "")
	}
	if e != nil {
		t.Fatal(e)
	}
	defer v.Close()
	if e = v.EnableVideoReceiver(); e != nil {
		t.Fatal(e)
	}
	offer, e := v.Offer()
	if e != nil {
		t.Fatal(e)
	}
	answer, e := h.Answer(offer)
	if e != nil {
		t.Fatal(e)
	}
	if e = v.Accept(answer); e != nil || !v.Ready(5000) {
		t.Fatal(e)
	}
	sizes := []int{1500, 160000, 2200}
	if position == "terminal" {
		// Exactly three large FU-A fragments. The third is the final
		// marker and there will be no subsequent packet to expose the gap.
		sizes[1] = 3100
	}
	for i, size := range sizes {
		b := binary.BigEndian.AppendUint32(nil, uint32(size+1))
		kind := byte(0x65)
		if i == 2 {
			kind = 0x41
		}
		b = append(b, kind)
		b = append(b, bytes.Repeat([]byte{0xd2}, size)...)
		if n.first && i == 0 {
			n.remaining.Store(1)
		} else if !n.first && i == 1 {
			n.remaining.Store(2 + burst)
		}
		if e = h.WriteVideo([]byte{byte(i)}, b, int64(i+1)*3000); e != nil {
			t.Fatal(e)
		}
		out, err := v.ReadVideo(600)
		if n.remaining.Load() != 0 || (i > 0 && n.dropped.Load() != burst) {
			t.Fatal("unexpected drop count", n.dropped.Load())
		}
		if err != nil || len(out) < 5 || out[4] != byte(i) || !bytes.Equal(out[5:], b) {
			t.Fatalf("missing picture %d after %d lost UDP packets, size %d: %v, %s", i, burst, len(out), err, v.VideoDiagnostics())
		}
	}
	// The media read deadline, payload and exact request counts stay strict.
	// Only allow time for the asynchronous successful write to be accounted.
	if feedbackDelay > 0 && !feedback.feedbackSent.Load() {
		t.Fatal("feedback delay not exercised")
	}
	until := time.Now().Add(100 * time.Millisecond)
	for v.wire.requestedPackets.Load() == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if v.wire.nackCount.Load() != 1 || v.wire.requestedPackets.Load() != int64(burst) {
		t.Fatal("unexpected requests", v.VideoDiagnostics())
	}
	if h.TakeVideoRefresh() {
		t.Fatal("healthy retransmission required another keyframe")
	}
}

// Use a stopped one-hour timer while driving the reorder snapshot directly.
// This covers cancellation without depending on the scheduler hitting 2 ms.
func TestShortReorderCancelsRequest(t *testing.T) {
	p := &Link{done: make(chan struct{})}
	w := pictureWatch{link: p, nackSupported: true, gap: true, missing: []uint16{65535, 0, 1}, timer: time.NewTimer(time.Hour), due: time.Now().Add(time.Hour)}
	defer w.stop()
	o := videoPacketOrder{next: 0, pending: map[uint16]*rtp.Packet{1: {}, 2: {}}}
	w.observe(&o, true, nil)
	if len(w.missing) != 1 || w.missing[0] != 0 {
		t.Fatal(w.missing)
	}
	o.next = 3
	o.pending = nil
	w.observe(&o, false, nil)
	if p.wire.cancelledNacks.Load() != 1 || len(w.missing) > 0 || !w.due.IsZero() {
		t.Fatal("stale gap")
	}
	if refresh, sequences := w.expired(); refresh || len(sequences) > 0 {
		t.Fatal("feedback after reorder")
	}
}
