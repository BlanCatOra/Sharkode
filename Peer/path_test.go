package peer

import (
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/transport/v5"
)

func samplePath(id uint64, n, ms int) ice.CandidatePath {
	return ice.CandidatePath{ID: id, Valid: true, Responses: uint64(n), Age: time.Second, RTT: time.Duration(ms) * time.Millisecond}
}
func TestPolicyStability(t *testing.T) {
	p := newPathPlanner()
	start := time.Now()
	for i := 1; i <= 18; i++ {
		current := 1
		fast, slow := 32, 30
		if i == 4 {
			fast = 800
		}
		if i >= 7 {
			fast = 90
		}
		if i >= 10 {
			current = 2
			fast = 3
		}
		paths := []ice.CandidatePath{samplePath(1, i, fast), samplePath(2, i, slow)}
		got, _ := p.plan(start.Add(time.Duration(i)*time.Second), uint64(current), paths)
		if i == 8 {
			if got != 2 {
				t.Fatal("sustained high RTT did not switch")
			}
		} else if got != 0 {
			t.Fatalf("unnecessary migration at second %d", i)
		}
	}
}
func TestPolicyVideo(t *testing.T) {
	p := newPathPlanner()
	start := time.Now()
	for i := 1; i <= 10; i++ {
		if i <= 2 || i > 6 {
			p.frames.Add(20)
			p.bytes.Add(50000)
		}
		if i == 3 || i == 9 || i == 10 {
			p.gaps.Add(3)
		}
		paths := []ice.CandidatePath{samplePath(1, i, 29), samplePath(2, i, 34)}
		got, _ := p.plan(start.Add(time.Duration(i)*time.Second), 1, paths)
		if i < 10 && got != 0 {
			t.Fatalf("switched on silence or isolated loss at %d", i)
		}
		if i == 10 && (got != 2 || p.paths[1].avoidUntil.IsZero()) {
			t.Fatal("failed to route around repeated gaps")
		}
	}
}
func TestPolicyProbeLimits(t *testing.T) {
	p := newPathPlanner()
	start := time.Now()
	paths := []ice.CandidatePath{samplePath(1, 1, 70)}
	for i := 2; i <= 20; i++ {
		paths = append(paths, ice.CandidatePath{ID: uint64(i)})
	}
	if _, probes := p.PlanICE(1, paths); len(probes) > 0 {
		t.Fatal("legacy peer probed")
	}
	counts := map[uint64]int{}
	for i := 1; i <= 85; i++ {
		paths[0] = samplePath(1, i, 70)
		now := start.Add(time.Duration(i) * time.Second)
		got, probes := p.plan(now, 1, paths)
		if got != 0 || len(probes) > 3 {
			t.Fatal("unverified peer nominated or probe budget exceeded")
		}
		for _, id := range probes {
			counts[id]++
		}
		if _, extra := p.plan(now.Add(100*time.Millisecond), 1, paths); len(extra) > 0 {
			t.Fatal("probe burst")
		}
	}
	for i := 2; i <= 20; i++ {
		if counts[uint64(i)] != 3 {
			t.Fatalf("unfair or unlimited probes %v", counts)
		}
	}
}
func TestPolicyNoStaleFailover(t *testing.T) {
	p := newPathPlanner()
	start := time.Now()
	for i := 1; i <= 8; i++ {
		paths := []ice.CandidatePath{samplePath(1, i, 3), samplePath(2, i, 9)}
		if i > 3 {
			paths[0].Age = 4 * time.Second
			paths[1].Age = 5 * time.Second
			if i >= 7 {
				paths[1].Age = time.Second
			}
		}
		got, _ := p.plan(start.Add(time.Duration(i)*time.Second), 1, paths)
		if i == 8 && got != 2 || i < 8 && got != 0 {
			t.Fatalf("incorrect failover %d at %d", got, i)
		}
	}
}
func TestMeshInterfaces(t *testing.T) {
	base := pathLab{ifs: []*transport.Interface{
		labInterface("en0", "100.66.1.1"),
		labInterface("utun2", "100.66.1.2"),
		labInterface("utun3", "100.66.1.3", "fd7a:115c:a1e0::1", "fe80::1", "100.100.100.100", "fd7a:115c:a1e0::53"),
		labInterface("tailscale0", "100.66.1.4", "192.168.0.1"),
		labInterface("llw0", "192.168.0.1"),
		labInterface("awdl0", "192.168.0.2"),
		labInterface("tun0", "10.0.0.1"),
	}}
	n, err := networkForLink(base, "", newPathPlanner())
	if err != nil || len(n.interfaces) != 4 || len(n.overlay) != 3 {
		t.Fatalf("bad network selection %v %v", n, err)
	}
	for _, ip := range []string{"100.66.1.3", "fd7a:115c:a1e0::1", "100.66.1.4"} {
		if !n.overlay[netip.MustParseAddr(ip)] {
			t.Fatal(ip)
		}
	}
	n, err = networkForLink(base, "en", newPathPlanner())
	if err != nil || len(n.interfaces) != 1 || len(n.overlay) != 0 {
		t.Fatal("explicit binding ignored")
	}
	for _, ip := range []string{"192.168.10.10", "203.0.113.8", "100.100.100.100", "fd7a:115c:a1e0::53"} {
		if _, err = (meshSocket{}).WriteTo(nil, &net.UDPAddr{IP: net.ParseIP(ip)}); !errors.Is(err, errNonMeshDestination) {
			t.Fatal("unexpected probe", ip)
		}
	}
}

func TestProbeProvenBackupFirst(t *testing.T) {
	p := newPathPlanner()
	start := time.Now()
	paths := []ice.CandidatePath{samplePath(1, 1, 4)}
	for i := 2; i <= 25; i++ {
		paths = append(paths, ice.CandidatePath{ID: uint64(i)})
	}
	paths = append(paths, samplePath(26, 1, 21))
	p.plan(start, 1, paths)
	paths[0].Age = 2 * time.Second
	_, probes := p.plan(start.Add(time.Second), 1, paths)
	if len(probes) != 3 || probes[0] != 26 {
		t.Fatalf("did not prioritize previously successful pair %v", probes)
	}
}

func TestManualRanking(t *testing.T) {
	for _, test := range []struct {
		name      string
		preferred int
		failed    bool
		want      uint64
	}{
		{"hold slow preferred", 1, false, 0},
		{"prefer even if slower", 2, false, 2},
		{"recover despite preference", 1, true, 2},
		{"auto", 0, false, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newPathPlanner()
			start := time.Now()
			var got uint64
			for i := 1; i <= 5; i++ {
				paths := []ice.CandidatePath{samplePath(1, i, 80), samplePath(2, i, 5)}
				if test.preferred > 0 {
					paths[test.preferred-1].Preferred = true
				}
				if test.preferred == 2 {
					paths[0].RTT, paths[1].RTT = paths[1].RTT, paths[0].RTT
				}
				if test.failed && i >= 4 {
					paths[0].Age = 4 * time.Second
				}
				got, _ = p.plan(start.Add(time.Duration(i)*time.Second), 1, paths)
				if got != 0 {
					break
				}
			}
			if got != test.want {
				t.Fatalf("got %d want %d", got, test.want)
			}
		})
	}
}

func TestCellularContext(t *testing.T) {
	for _, x := range []struct {
		name, prefix string
		want         bool
	}{
		{"pdp_ip11", "pdp_ip1", false}, {"pdp_ip11", "pdp_ip11", true}, {"pdp_ip1", "pdp_ip1", true},
		{"pdp_ip11", "pdp_ip", true}, {"en0", "pdp_ip", false}, {"en2", "en", true}, {"utun0", "", true},
	} {
		if matchesInterface(x.name, x.prefix) != x.want {
			t.Fatal(x)
		}
	}
}

func TestNetworkChangeChecks(t *testing.T) {
	// No migration on a single missing acknowledgement, duplicate OS
	// notifications, or an old backup. Healthy replies cancel the burst.
	for _, mode := range []string{"current-ok", "backup-stale", "backup-ok"} {
		t.Run(mode, func(t *testing.T) {
			p := newPathPlanner()
			link := &Link{planner: p, done: make(chan struct{})}
			wakes := 0
			p.BindPathWake(func() { wakes++ })
			link.NetworkChanged()
			if wakes != 0 {
				t.Fatal("legacy")
			}
			p.enabled.Store(true)
			link.NetworkChanged()
			link.NetworkChanged()
			if wakes != 1 {
				t.Fatal("notification burst", wakes)
			}
			t0 := p.RecheckSince()
			for i := -4; i <= 2; i++ {
				at := t0.Add(time.Duration(i) * time.Second)
				main, alt := samplePath(1, 5+i, 4), samplePath(2, 5+i, 20)
				if i >= 0 {
					at = t0.Add(time.Duration(i) * 270 * time.Millisecond)
					main.Age = at.Sub(t0) + time.Millisecond*500
					alt.Age = at.Sub(t0) + time.Millisecond*50
					if i > 0 && mode != "backup-stale" {
						alt.Age = at.Sub(t0) - time.Millisecond*40
					}
					if i > 0 && mode == "current-ok" {
						main.Age = at.Sub(t0) - time.Millisecond*100
					}
				}
				to, checks := p.plan(at, 1, []ice.CandidatePath{main, alt})
				if i == 0 && len(checks) != 1 {
					t.Fatal("backup not checked")
				}
				if (to == 2) != (i == 2 && mode == "backup-ok") {
					t.Fatalf("unexpected nomination %d on %d", to, i)
				}
			}
			close(link.done)
			p.change.Store(nil)
			link.NetworkChanged()
			if wakes != 1 {
				t.Fatal("closed route woken")
			}
		})
	}
}

func TestNetworkChangeReopensSpentProbe(t *testing.T) {
	p := newPathPlanner()
	now := time.Now()
	paths := []ice.CandidatePath{samplePath(1, 3, 20), {ID: 2}}
	p.paths[2] = &pathSample{attempts: 3}
	p.plan(now, 1, paths)
	change := now.Add(time.Second)
	p.change.Store(&change)
	_, checks := p.plan(change, 1, paths)
	if len(checks) != 1 || checks[0] != 2 {
		t.Fatal(checks)
	}
	_, checks = p.plan(change.Add(2*time.Second), 1, paths)
	if len(checks) != 0 {
		t.Fatal("unbounded probes", checks)
	}
}
