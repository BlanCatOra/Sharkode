package peer

import (
	"fmt"
	"github.com/pion/rtcp"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"
)

type wireStats struct {
	origin                                      time.Time
	lastPacket, maxSilence, refreshCount        atomic.Int64
	nackCount, requestedPackets, cancelledNacks atomic.Int64
	captureFailed                               atomic.Bool
	packet, pair, ssrc, lastRefresh             atomic.Int64
}

func (p *Link) markTime(v *atomic.Int64) {
	if v.Load() == 0 {
		v.CompareAndSwap(0, time.Since(p.wire.origin).Microseconds()+1)
	}
}
func (p *Link) ago(v *atomic.Int64) int {
	n := v.Load()
	if n == 0 {
		return -1
	}
	return max(0, int((time.Since(p.wire.origin).Microseconds()+1-n)/1000))
}

// LastPacketAge uses receiver time, independent of decoder and UI scheduling.
// A static screen by itself is not evidence of a lost connection.
func (p *Link) LastPacketAge() int { return p.ago(&p.wire.lastPacket) }

// Local test counters only. No addresses, timestamps or frame identities.
func (p *Link) VideoDiagnostics() string {
	return fmt.Sprintf("rtpSilenceMaxMs=%d sequenceGaps=%d refreshSent=%d earlyNacks=%d requestedPackets=%d cancelledNacks=%d", p.wire.maxSilence.Load()/1000, p.planner.gaps.Load(), p.wire.refreshCount.Load(), p.wire.nackCount.Load(), p.wire.requestedPackets.Load(), p.wire.cancelledNacks.Load())
}
func (p *Link) FirstPacketAge() int { return p.ago(&p.wire.packet) }
func (p *Link) FirstPairAge() int   { return p.ago(&p.wire.pair) }
func (p *Link) RequestRefresh() bool {
	return p.requestRefreshFor(p.wire.ssrc.Load())
}

func (p *Link) requestRefreshFor(ssrc int64) bool {
	if ssrc == 0 {
		return false
	}
	now := time.Since(p.wire.origin).Microseconds() + 1
	last := p.wire.lastRefresh.Load()
	if (last != 0 && now-last < 250000) || !p.wire.lastRefresh.CompareAndSwap(last, now) {
		return false
	}
	if p.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(ssrc)}}) != nil {
		return false
	}
	p.wire.refreshCount.Add(1)
	return true
}

type addrSummary struct{ v4, v6, mapped4, global6 bool }

func summarize(sdp string) (a addrSummary) {
	for _, l := range strings.Split(sdp, "\n") {
		if line, ok := strings.CutPrefix(l, "a=candidate:"); ok {
			a.include(line)
		}
	}
	return
}

func (a *addrSummary) include(line string) {
	f := strings.Fields(line)
	if len(f) < 8 || !strings.EqualFold(f[2], "udp") {
		return
	}
	ip, e := netip.ParseAddr(f[4])
	if e != nil {
		return
	}
	ip = ip.Unmap()
	if ip.Is4() {
		a.v4 = true
		a.mapped4 = a.mapped4 || f[7] == "srflx" && publicMapping(ip)
	} else {
		a.v6 = true
		a.global6 = a.global6 || ip.As16()[0]&0xe0 == 0x20
	}
}

// Pion sends trickled addresses to the ICE transport without rewriting
// RemoteDescription. Include only candidates accepted for this generation.
func (p *Link) remoteSummary(sdp string) addrSummary {
	b := summarize(sdp)
	p.updates.Lock()
	defer p.updates.Unlock()
	if p.updates.applied > 0 {
		for line := range p.updates.seen {
			b.include(line)
		}
	}
	return b
}

// Use the current descriptions including late updates, never send actual addresses.
func (p *Link) FailureCategory() string {
	if p.wire.pair.Load() > 0 {
		return "channel"
	}
	l, r := p.pc.LocalDescription(), p.pc.RemoteDescription()
	if l == nil || r == nil {
		return "answer"
	}
	a, b := summarize(l.SDP), p.remoteSummary(r.SDP)
	switch {
	case !a.v4 && !a.v6 || !b.v4 && !b.v6:
		return "ice"
	case !(a.v4 && b.v4 || a.v6 && b.v6):
		return "family"
	case a.global6 && b.global6:
		return "dual6"
	case !a.mapped4 && !b.mapped4:
		return "noMap"
	case !a.mapped4:
		return "phoneMap"
	case !b.mapped4:
		return "hostMap"
	default:
		return "bothMap"
	}
}

// Reserved binary control record on a negotiated encrypted channel. It cannot
// be mistaken for a JSON RPC reply. No window metadata or error strings.
const captureFailure = "\x00sharkode-capture-failed-1"

func (p *Link) canReportCapture() bool {
	p.updates.Lock()
	defer p.updates.Unlock()
	return p.updates.enabled
}

func (p *Link) ReportCaptureFailure() {
	if p.canReportCapture() {
		_ = p.Send([]byte(captureFailure))
	}
}
func (p *Link) CaptureFailed() bool { return p.wire.captureFailed.Load() }
