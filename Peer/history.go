package peer

import (
	"crypto/sha256"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// In-memory hints never restore a socket, IP, ICE credentials or authorization.
type pathKey [32]byte
type pathHint struct {
	key    pathKey
	family int
	until  time.Time
}
type pathHistory struct {
	sync.Mutex
	entries [16]pathHint
	next    int
}

var recentPaths pathHistory

func (h *pathHistory) record(k pathKey, f int, now time.Time) {
	if f == 0 {
		return
	}
	h.Lock()
	defer h.Unlock()
	i := h.next
	for j, v := range h.entries {
		if v.key == k && v.family != 0 {
			i = j
			break
		}
	}
	h.entries[i] = pathHint{k, f, now.Add(5 * time.Minute)}
	if i == h.next {
		h.next = (i + 1) % len(h.entries)
	}
}
func (h *pathHistory) lookup(k pathKey, now time.Time) int {
	h.Lock()
	defer h.Unlock()
	for _, v := range h.entries {
		if v.key == k && now.Before(v.until) {
			return v.family
		}
	}
	return 0
}

type routeHint struct{ value atomic.Pointer[pathHint] }

func (r *routeNet) family(local, remote string) int {
	a, e := netip.ParseAddr(local)
	b, err := netip.ParseAddr(remote)
	if e != nil || err != nil || r.overlay[a.Unmap()] || a.Is4() != b.Is4() {
		return 0
	}
	if a.Is6() && a.As16()[0]&0xe0 == 0x20 && b.As16()[0]&0xe0 == 0x20 {
		return 6
	}
	if a.Is4() && b.IsGlobalUnicast() && !b.IsPrivate() && !overlayAddress(b) {
		return 4
	}
	return 0
}

// Set before applying the remote answer. Same device on a different
// network gets a separate hint, even across two Wi-Fi networks.
func (p *Link) SetRouteScope(scope string) {
	r := p.network
	if r == nil || scope == "" || r.primary == "" || r.preference != "auto" {
		return
	}
	var parts []string
	for _, i := range r.interfaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			parts = append(parts, i.Name+"="+a.String())
		}
	}
	if len(parts) == 0 {
		return
	}
	sort.Strings(parts)
	key := sha256.Sum256([]byte(scope + "\x00" + strings.Join(parts, "\x00")))
	r.hint.value.Store(&pathHint{key: key, family: recentPaths.lookup(key, time.Now())})
}
func (p *Link) rememberPath() {
	r := p.network
	if r == nil {
		return
	}
	v := r.hint.value.Load()
	if v == nil {
		return
	}
	t := p.pc.SCTP()
	if t == nil {
		return
	}
	pair, e := t.Transport().ICETransport().GetSelectedCandidatePair()
	if e == nil && pair != nil {
		recentPaths.record(v.key, r.family(pair.Local.Address, pair.Remote.Address), time.Now())
	}
}
func (r *routeNet) InitialRank(local, remote string) int {
	if r.preference != "auto" || r.primary == "" {
		return 0
	}
	f := r.family(local, remote)
	if f == 0 {
		return 0
	}
	if v := r.hint.value.Load(); v != nil && v.family == f {
		return 2
	}
	if f == 6 {
		return 1
	}
	return 0
}

// RTT is in seconds. With a single sample, ignore small differences unless
// history already supports the alternative. Never extend nomination time.
func (r *routeNet) PreferInitial(current, candidate float64, rank, next int) bool {
	if r.preference != "auto" || r.primary == "" || candidate <= 0 || current < candidate {
		return false
	}
	return next > rank || current-candidate >= max(.010, current*.20)
}
