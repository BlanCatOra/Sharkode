package peer

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pion/transport/v5"
	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
)

const (
	tailnetDefaultHostname = "sharkode-android"
	tailnetRunningState    = "Running"
	tailnetPollInterval    = 400 * time.Millisecond
	tailnetPollTimeout     = 3 * time.Second
	tailnetLogoutTimeout   = 10 * time.Second
)

// tailnetOverlay is the packet path and address set of the embedded node.
// It is nil while the feature is off.
type tailnetOverlay interface {
	addresses() []netip.Addr
	listenUDP(network string, addr *net.UDPAddr) (transport.UDPConn, error)
}

var (
	tailnetOps     sync.Mutex // serializes StartTailnet / StopTailnet
	tailnetStateMu sync.RWMutex
	tailnetCurrent tailnetOverlay
)

func currentTailnet() tailnetOverlay {
	tailnetStateMu.RLock()
	defer tailnetStateMu.RUnlock()
	return tailnetCurrent
}

func setCurrentTailnet(overlay tailnetOverlay) {
	tailnetStateMu.Lock()
	tailnetCurrent = overlay
	tailnetStateMu.Unlock()
}

// tailnetStatus is the JSON exposed to the UI. It never contains the auth key.
type tailnetStatus struct {
	Enabled   bool     `json:"enabled"`
	State     string   `json:"state"`
	IP4       string   `json:"ip4,omitempty"`
	IP6       string   `json:"ip6,omitempty"`
	Hostname  string   `json:"hostname,omitempty"`
	DNSName   string   `json:"dnsName,omitempty"`
	Tailnet   string   `json:"tailnet,omitempty"`
	LoginURL  string   `json:"loginUrl,omitempty"`
	KeyExpiry string   `json:"keyExpiry,omitempty"`
	Expired   bool     `json:"expired,omitempty"`
	Health    []string `json:"health,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type tailnetNode struct {
	server     *tsnet.Server
	hostname   string
	controlURL string
	cancel     context.CancelFunc
	done       chan struct{}
	started    time.Time

	mu        sync.RWMutex
	state     string
	ip4       netip.Addr
	ip6       netip.Addr
	dnsName   string
	nodeHost  string
	tailnet   string
	loginURL  string
	keyExpiry string
	expired   bool
	health    []string
	errText   string
}

// StartTailnet joins the device to a tailnet with an embedded tsnet node.
// It returns as soon as the node has started; progress is reported by
// TailnetStatus. The auth key is only used for this start and is never stored.
func StartTailnet(dir, hostname, controlURL, authKey string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("tailnet: storage directory is required")
	}
	tailnetOps.Lock()
	defer tailnetOps.Unlock()
	if err := stopTailnetLocked(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	host := tailnetHostname(hostname)
	control := strings.TrimSpace(controlURL)
	server := &tsnet.Server{
		Dir:        dir,
		Hostname:   host,
		ControlURL: control,
		AuthKey:    strings.TrimSpace(authKey),
		UserLogf:   func(string, ...any) {},
		Logf:       func(string, ...any) {},
	}
	if err := server.Start(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	node := &tailnetNode{
		server:     server,
		hostname:   host,
		controlURL: control,
		cancel:     cancel,
		done:       make(chan struct{}),
		started:    time.Now(),
		state:      "Starting",
	}
	setCurrentTailnet(node)
	go node.poll(ctx)
	return nil
}

// StopTailnet disconnects the embedded node and releases its sockets.
func StopTailnet() error {
	tailnetOps.Lock()
	defer tailnetOps.Unlock()
	return stopTailnetLocked()
}

// LogoutTailnet logs the node out on the control server before stopping it.
// Callers that want a clean re-login should also remove the state directory.
func LogoutTailnet() error {
	tailnetOps.Lock()
	defer tailnetOps.Unlock()
	node, _ := currentTailnet().(*tailnetNode)
	if node == nil {
		return nil
	}
	var logoutErr error
	client, err := node.server.LocalClient()
	if err != nil {
		logoutErr = err
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), tailnetLogoutTimeout)
		logoutErr = client.Logout(ctx)
		cancel()
	}
	if stopErr := stopTailnetLocked(); logoutErr == nil {
		logoutErr = stopErr
	}
	return logoutErr
}

func stopTailnetLocked() error {
	node, _ := currentTailnet().(*tailnetNode)
	if node == nil {
		return nil
	}
	setCurrentTailnet(nil)
	node.cancel()
	err := node.server.Close()
	<-node.done
	return err
}

// TailnetStatus reports the embedded node state as JSON for the UI.
func TailnetStatus() string {
	status := tailnetStatus{State: "Off"}
	if node, ok := currentTailnet().(*tailnetNode); ok && node != nil {
		status.Enabled = true
		node.mu.RLock()
		status.State = node.state
		if node.ip4.IsValid() {
			status.IP4 = node.ip4.String()
		}
		if node.ip6.IsValid() {
			status.IP6 = node.ip6.String()
		}
		status.DNSName = node.dnsName
		status.Tailnet = node.tailnet
		status.LoginURL = node.loginURL
		status.KeyExpiry = node.keyExpiry
		status.Expired = node.expired
		status.Health = append([]string(nil), node.health...)
		status.Error = node.errText
		host := node.nodeHost
		if host == "" {
			host = node.hostname
		}
		status.Hostname = host
		node.mu.RUnlock()
		if status.State == "" {
			status.State = "Starting"
		}
	}
	data, _ := json.Marshal(status)
	return string(data)
}

func (n *tailnetNode) poll(ctx context.Context) {
	defer close(n.done)
	client, err := n.server.LocalClient()
	if err != nil {
		n.fail(ctx, err)
		return
	}
	ticker := time.NewTicker(tailnetPollInterval)
	defer ticker.Stop()
	for {
		n.refresh(ctx, client)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (n *tailnetNode) refresh(ctx context.Context, client *local.Client) {
	probe, cancel := context.WithTimeout(ctx, tailnetPollTimeout)
	defer cancel()
	status, err := client.StatusWithoutPeers(probe)
	if err != nil {
		n.fail(ctx, err)
		return
	}
	n.apply(status)
}

func (n *tailnetNode) fail(ctx context.Context, err error) {
	if ctx.Err() != nil || err == nil {
		return
	}
	n.mu.Lock()
	n.errText = err.Error()
	n.mu.Unlock()
}

func (n *tailnetNode) apply(status *ipnstate.Status) {
	if status == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.state = status.BackendState
	n.loginURL = status.AuthURL
	n.ip4, n.ip6 = netip.Addr{}, netip.Addr{}
	n.dnsName = ""
	n.nodeHost = ""
	n.tailnet = ""
	n.keyExpiry = ""
	n.expired = false
	for _, ip := range status.TailscaleIPs {
		ip = ip.Unmap()
		if ip.Is4() && !n.ip4.IsValid() {
			n.ip4 = ip
		}
		if ip.Is6() && !n.ip6.IsValid() {
			n.ip6 = ip
		}
	}
	if status.Self != nil {
		n.dnsName = strings.TrimSuffix(status.Self.DNSName, ".")
		n.nodeHost = status.Self.HostName
		n.expired = status.Self.Expired
		if status.Self.KeyExpiry != nil {
			n.keyExpiry = status.Self.KeyExpiry.UTC().Format(time.RFC3339)
		}
	}
	if status.CurrentTailnet != nil {
		n.tailnet = status.CurrentTailnet.Name
	}
	n.health = append(n.health[:0], status.Health...)
	n.errText = ""
}

func (n *tailnetNode) addresses() []netip.Addr {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.state != tailnetRunningState {
		return nil
	}
	var out []netip.Addr
	if n.ip4.IsValid() {
		out = append(out, n.ip4)
	}
	if n.ip6.IsValid() {
		out = append(out, n.ip6)
	}
	return out
}

// tailnetHostname normalizes a device name to a DNS label tsnet can register.
func tailnetHostname(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var name strings.Builder
	dash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			name.WriteRune(r)
			dash = false
		} else if !dash && name.Len() > 0 {
			name.WriteByte('-')
			dash = true
		}
	}
	host := strings.Trim(name.String(), "-")
	if len(host) > 63 {
		host = strings.TrimRight(host[:63], "-")
	}
	if host == "" {
		return tailnetDefaultHostname
	}
	return host
}
