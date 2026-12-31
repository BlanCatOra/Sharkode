package peer

import (
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
)

// Only the RTCP reader mutates the history. Never use a single PLI, a
// handover or an idle desktop as evidence of sustained congestion.
type videoPressure struct {
	weak       atomic.Bool
	last       time.Time
	seq        uint32
	bad, clean int
}

func (p *Link) VideoCongested() bool { return p.vid.pressure.weak.Load() }

func (v *videoPressure) observe(now time.Time, local uint32, rr *rtcp.ReceiverReport) {
	for _, r := range rr.Reports {
		if r.SSRC != local || local == 0 {
			continue
		}
		delta := int32(r.LastSequenceNumber - v.seq)
		elapsed := now.Sub(v.last)
		if !v.last.IsZero() && (delta <= 0 || elapsed < 500*time.Millisecond) {
			continue
		}
		v.seq, v.last = r.LastSequenceNumber, now
		if elapsed > 2500*time.Millisecond || delta < 24 {
			v.bad, v.clean = 0, 0
			return
		}
		switch {
		case r.FractionLost >= 40 && delta >= 128:
			// A sustained packet sample with >15% loss should not need
			// another second of congestion. Keep normal recovery hysteresis.
			v.weak.Store(true)
			v.clean, v.bad = 0, 0
		case r.FractionLost >= 8: // loss >= 3.125%
			v.bad++
			v.clean = 0
			if v.bad >= 2 {
				v.weak.Store(true)
			}
		case r.FractionLost <= 2:
			v.clean++
			v.bad = 0
			if v.clean >= 8 {
				v.weak.Store(false)
			}
		default:
			v.bad, v.clean = 0, 0
		}
		return
	}
}
