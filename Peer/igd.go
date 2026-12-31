package peer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const wan2 = "urn:schemas-upnp-org:service:WANIPConnection:2"

var errIGD = errors.New("unverified IGD lease")

// Only ask the already validated gateway, never multicast, trust a hostname,
// follow a redirect, or use an HTTP proxy for local control.
func discoverIGD(ctx context.Context, local netip.Addr, addr netip.AddrPort) (*igdGateway, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp4", &net.UDPAddr{IP: local.AsSlice()}, net.UDPAddrFromAddrPort(addr))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err = c.SetDeadline(time.Now().Add(95 * time.Millisecond)); err != nil {
		return nil, err
	}
	if _, err = fmt.Fprintf(c, "M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\nST: %s\r\n\r\n", addr, wan2); err != nil {
		return nil, err
	}
	var packet [4096]byte
	n, err := c.Read(packet[:])
	if err != nil {
		return nil, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(packet[:n])), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("ST") != wan2 {
		return nil, errIGD
	}
	return loadIGD(ctx, local, addr.Addr(), resp.Header.Get("Location"))
}

type igdGateway struct {
	client   http.Client
	control  string
	external netip.Addr
}

func pinnedURL(u *url.URL, router netip.Addr) bool {
	if u == nil || u.Scheme != "http" || u.Hostname() != router.String() || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if u.Port() == "" {
		return u.Host == router.String()
	}
	p, err := strconv.ParseUint(u.Port(), 10, 16)
	return err == nil && p > 0
}
func loadIGD(ctx context.Context, local, router netip.Addr, location string) (*igdGateway, error) {
	base, err := url.Parse(location)
	if err != nil || !pinnedURL(base, router) {
		return nil, errIGD
	}
	dial := net.Dialer{LocalAddr: &net.TCPAddr{IP: local.AsSlice()}}
	g := &igdGateway{client: http.Client{
		Transport:     &http.Transport{DialContext: dial.DialContext, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", base.String(), nil)
	if err != nil {
		return nil, err
	}
	var root struct {
		Base     string `xml:"URLBase"`
		Services []struct {
			Type    string `xml:"serviceType"`
			Control string `xml:"controlURL"`
		} `xml:"device>deviceList>device>deviceList>device>serviceList>service"`
	}
	if err = g.read(req, &root); err != nil {
		return nil, err
	}
	if root.Base != "" {
		base, err = url.Parse(root.Base)
		if err != nil || !pinnedURL(base, router) {
			return nil, errIGD
		}
	}
	for _, s := range root.Services {
		if s.Type != wan2 || s.Control == "" {
			continue
		}
		u, e := base.Parse(s.Control)
		if e != nil || !pinnedURL(u, router) {
			return nil, errIGD
		}
		g.control = u.String()
		r, e := g.action(ctx, "GetExternalIPAddress", "")
		if e != nil {
			return nil, e
		}
		ip, e := netip.ParseAddr(r.IP)
		if e != nil || !ip.Is4() || !publicMapping(ip) {
			return nil, errIGD
		}
		g.external = ip
		return g, nil
	}
	return nil, errIGD
}
func (g *igdGateway) read(req *http.Request, out any) error {
	res, e := g.client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errIGD
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if e != nil || len(b) > 65536 {
		return errIGD
	}
	return xml.Unmarshal(b, out)
}

type igdResult struct {
	XMLName  xml.Name
	IP       string `xml:"NewExternalIPAddress"`
	Port     uint16 `xml:"NewReservedPort"`
	Client   string `xml:"NewInternalClient"`
	Internal uint16 `xml:"NewInternalPort"`
	Token    string `xml:"NewPortMappingDescription"`
	Lifetime uint32 `xml:"NewLeaseDuration"`
}

func (g *igdGateway) action(ctx context.Context, name, args string) (igdResult, error) {
	var envelope struct {
		Body struct {
			Result igdResult `xml:",any"`
		} `xml:"Body"`
	}
	body := fmt.Sprintf(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%s xmlns:u="%s">%s</u:%s></s:Body></s:Envelope>`, name, wan2, args, name)
	req, e := http.NewRequestWithContext(ctx, "POST", g.control, strings.NewReader(body))
	if e != nil {
		return igdResult{}, e
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", strconv.Quote(wan2+"#"+name))
	if e = g.read(req, &envelope); e != nil {
		return igdResult{}, e
	}
	r := envelope.Body.Result
	if r.XMLName != (xml.Name{Space: wan2, Local: name + "Response"}) {
		return igdResult{}, errIGD
	}
	return r, nil
}
func (m mappingRequest) igdKey() string {
	port := m.remote.Port()
	if port == 0 {
		port = m.local.Port()
	}
	return fmt.Sprintf("<NewRemoteHost></NewRemoteHost><NewExternalPort>%d</NewExternalPort><NewProtocol>UDP</NewProtocol>", port)
}
func (m mappingRequest) igdToken() string { return fmt.Sprintf("Sharkode-%x", m.nonce) }
func (m mappingRequest) owned(ctx context.Context) (uint32, error) {
	r, e := m.igd.action(ctx, "GetSpecificPortMappingEntry", m.igdKey())
	if e != nil || r.Client != m.local.Addr().String() || r.Internal != m.local.Port() || r.Token != m.igdToken() {
		return 0, errIGD
	}
	return r.Lifetime, nil
}
func (m *mappingRequest) requestIGD(ctx context.Context) (netip.AddrPort, uint32, error) {
	action := "AddAnyPortMapping"
	if m.remote.IsValid() {
		if ttl, e := m.owned(ctx); e != nil || ttl == 0 || ttl > 120 {
			return m.remote, 0, errIGD
		}
		action = "AddPortMapping"
	}
	args := m.igdKey() + fmt.Sprintf("<NewInternalPort>%d</NewInternalPort><NewInternalClient>%s</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>%s</NewPortMappingDescription><NewLeaseDuration>%d</NewLeaseDuration>", m.local.Port(), m.local.Addr(), m.igdToken(), leaseSeconds)
	r, e := m.igd.action(ctx, action, args)
	if e != nil {
		return m.remote, 0, e
	}
	if !m.remote.IsValid() {
		if r.Port == 0 {
			return m.remote, 0, errIGD
		}
		m.remote = netip.AddrPortFrom(m.igd.external, r.Port)
	}
	ttl, e := m.owned(ctx)
	m.checked = time.Now()
	return m.remote, ttl, e
}
func (m mappingRequest) removeIGD() {
	if !m.remote.IsValid() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if _, e := m.owned(ctx); e == nil {
		_, _ = m.igd.action(ctx, "DeletePortMapping", m.igdKey())
	}
}
