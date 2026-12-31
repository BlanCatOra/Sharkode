package peer

import (
	"sync/atomic"
	"time"
)

// One RTCP reader writes the feedback history. The sender only reads until.
// Small ICE/data packets may pass on a tunnel that discards full SRTP packets.
// Two spaced refreshes trigger a temporary fragmentation change, not a
// resolution or bitrate change. Duplicate feedback must not pin the mode.
type datagramRecovery struct {
	last  time.Time
	hold  time.Duration
	until atomic.Pointer[time.Time]
}

func (d *datagramRecovery) feedback(now time.Time) {
	end := d.until.Load()
	if end != nil && now.Before(*end) {
		return
	}
	// If normal packets fail immediately after restoration, avoid a
	// repeating freeze every 15 seconds. Never carry this across links.
	if end != nil && now.Sub(*end) <= 2*time.Second {
		d.hold = min(4*d.hold, 5*time.Minute)
		d.constrain(now)
		return
	}
	delta := now.Sub(d.last)
	if delta < 180*time.Millisecond {
		return
	}
	if delta > 1500*time.Millisecond {
		d.last = now
		return
	}
	d.hold = 15 * time.Second
	d.constrain(now)
}

func (d *datagramRecovery) constrain(now time.Time) {
	end := now.Add(d.hold)
	d.until.Store(&end)
	d.last = time.Time{}
}

func (d *datagramRecovery) payloadSize(now time.Time) uint16 {
	if end := d.until.Load(); end != nil && now.Before(*end) {
		return 900
	}
	return 1140
}
