package peer

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type fakeIGD struct {
	stolen, deleted, permanent atomic.Bool
	local                      netip.AddrPort
	token                      string
}

func (f *fakeIGD) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/desc" {
		fmt.Fprintf(w, "<root><device><deviceList><device><deviceList><device><serviceList><service><serviceType>%s</serviceType><controlURL>/control</controlURL></service></serviceList></device></deviceList></device></deviceList></device></root>", wan2)
		return
	}
	if r.URL.Path != "/control" || r.Method != "POST" {
		http.Error(w, "unexpected", 400)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	name := strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("SOAPAction"), "\""+wan2+"#"), "\"")
	result := ""
	switch name {
	case "GetExternalIPAddress":
		result = "<NewExternalIPAddress>192.0.2.27</NewExternalIPAddress>"
	case "AddAnyPortMapping", "AddPortMapping":
		if !strings.Contains(body, "<NewLeaseDuration>90</NewLeaseDuration>") || !strings.Contains(body, "<NewProtocol>UDP</NewProtocol>") || !strings.Contains(body, f.token) || f.stolen.Load() {
			http.Error(w, "invalid lease", 400)
			return
		}
		if name == "AddAnyPortMapping" {
			result = "<NewReservedPort>41855</NewReservedPort>"
		}
	case "GetSpecificPortMappingEntry":
		token := f.token
		if f.stolen.Load() {
			token = "other"
		}
		ttl := 90
		if f.permanent.Load() {
			ttl = 0
		}
		result = fmt.Sprintf("<NewInternalClient>%s</NewInternalClient><NewInternalPort>%d</NewInternalPort><NewPortMappingDescription>%s</NewPortMappingDescription><NewLeaseDuration>%d</NewLeaseDuration>", f.local.Addr(), f.local.Port(), token, ttl)
	case "DeletePortMapping":
		if strings.Contains(body, "<NewExternalPort>41855</NewExternalPort>") {
			f.deleted.Store(true)
		}
	default:
		http.Error(w, "unexpected", 400)
		return
	}
	fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%sResponse xmlns:u="%s">%s</u:%sResponse></s:Body></s:Envelope>`, name, wan2, result, name)
}
func fakeGateway(m *mappingRequest) (*fakeIGD, func(), error) {
	f := &fakeIGD{local: m.local, token: m.igdToken()}
	srv := httptest.NewServer(f)
	ip := netip.MustParseAddr("127.0.0.1")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var err error
	m.igd, err = loadIGD(ctx, ip, ip, srv.URL+"/desc")
	return f, srv.Close, err
}
func TestIGD(t *testing.T) {
	for _, mode := range []string{"renew", "stolen", "permanent", "mismatch", "close"} {
		t.Run(mode, func(t *testing.T) {
			m := mappingRequest{local: netip.MustParseAddrPort("192.168.0.2:42100"), nonce: [12]byte{7}}
			f, stop, e := fakeGateway(&m)
			defer stop()
			if e != nil {
				t.Fatal(e)
			}
			c, r := net.Pipe()
			defer r.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "renew" || mode == "stolen" {
				a, ttl, e := m.request(ctx, c)
				if e != nil || ttl != 90 || a.String() != "192.0.2.27:41855" {
					t.Fatal(a, ttl, e)
				}
				f.stolen.Store(mode == "stolen")
				_, _, e = m.request(ctx, c)
				if (e == nil) == f.stolen.Load() {
					t.Fatal("renewal", e)
				}
				m.remove(c)
				if f.deleted.Load() == f.stolen.Load() {
					t.Fatal("wrong ownership")
				}
				return
			}
			f.permanent.Store(mode == "permanent")
			s := portSession{ctx: ctx, cancel: cancel}
			verify := s.begin(m, c)
			if mode == "permanent" {
				if verify != nil {
					t.Fatal("permanent lease accepted")
				}
			} else {
				if verify == nil {
					t.Fatal("no lease")
				}
				closed := make(chan struct{})
				port := 41855
				if mode == "mismatch" {
					port++
				} else {
					close(closed)
				}
				verify(&net.UDPAddr{IP: net.ParseIP("192.0.2.27"), Port: port}, closed)
			}
			until := time.Now().Add(time.Second)
			for !f.deleted.Load() && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if !f.deleted.Load() {
				t.Fatal("missing removal")
			}
		})
	}
}
func TestIGDPolicy(t *testing.T) {
	ip := netip.MustParseAddr("192.168.1.1")
	for _, s := range []string{"http://localhost/a", "http://192.168.1.2/a", "http://user@192.168.1.1/", "https://192.168.1.1/", "http://192.168.1.1:0", "//192.168.1.1/"} {
		u, e := url.Parse(s)
		if e == nil && pinnedURL(u, ip) {
			t.Fatal(s)
		}
	}
	if unavailablePCP(context.Canceled) || unavailablePCP(errIGD) || unavailablePCP(nil) || !unavailablePCP(os.ErrDeadlineExceeded) || !unavailablePCP(syscall.ECONNREFUSED) {
		t.Fatal("wrong fallback")
	}
}

func TestIGDFallback(t *testing.T) {
	for _, mode := range []string{"silent", "initial", "denied", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			l, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			m := mappingRequest{local: netip.MustParseAddrPort("127.0.0.1:42000"), ssdp: l.LocalAddr().(*net.UDPAddr).AddrPort(), nonce: [12]byte{7}}
			f := &fakeIGD{local: m.local, token: m.igdToken()}
			srv := httptest.NewServer(f)
			defer srv.Close()
			observed := make(chan bool, 1)
			go func() {
				b := make([]byte, 2048)
				n, from, e := l.ReadFromUDP(b)
				if e != nil {
					observed <- false
					return
				}
				observed <- true
				if strings.Contains(string(b[:n]), "ST: "+wan2) {
					l.WriteToUDP([]byte("HTTP/1.1 200 OK\r\nST: "+wan2+"\r\nLOCATION: "+srv.URL+"/desc\r\n\r\n"), from)
				}
			}()
			c, r := net.Pipe()
			defer r.Close()
			go func() {
				b := make([]byte, 60)
				if _, e := io.ReadFull(r, b); e != nil {
					return
				}
				if mode == "denied" {
					r.Write([]byte{2, 129, 0, 2, 0, 0, 0, 0})
				}
				io.Copy(io.Discard, r)
			}()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				cancel()
			}
			s := portSession{initial: mode == "initial", ctx: ctx, cancel: cancel}
			verify := s.begin(m, c)
			if mode != "silent" {
				if verify != nil {
					t.Fatal("unexpected lease")
				}
				l.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
				if <-observed {
					t.Fatal("unexpected discovery")
				}
				return
			}
			if verify == nil || !<-observed {
				t.Fatal("fallback not verified")
			}
			verify(&net.UDPAddr{IP: net.ParseIP("192.0.2.27"), Port: 41855}, nil)
			cancel()
			for until := time.Now().Add(time.Second); !f.deleted.Load() && time.Now().Before(until); {
				time.Sleep(time.Millisecond)
			}
			if !f.deleted.Load() {
				t.Fatal("lease not released")
			}
		})
	}
}

func TestIGDRejectsUntrustedDescription(t *testing.T) {
	ip := netip.MustParseAddr("127.0.0.1")
	for _, mode := range []string{"redirect", "foreignBase", "foreignControl", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			var unexpected atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/desc" {
					unexpected.Store(true)
					http.Error(w, "unexpected", 400)
					return
				}
				switch mode {
				case "redirect":
					http.Redirect(w, r, "/wrong", http.StatusFound)
					return
				case "oversize":
					io.WriteString(w, strings.Repeat(" ", 65537))
					return
				}
				base, control := "", "/control"
				if mode == "foreignBase" {
					base = "<URLBase>http://localhost/</URLBase>"
				} else {
					control = "http://localhost/control"
				}
				fmt.Fprintf(w, "<root>%s<device><deviceList><device><deviceList><device><serviceList><service><serviceType>%s</serviceType><controlURL>%s</controlURL></service></serviceList></device></deviceList></device></deviceList></device></root>", base, wan2, control)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if _, err := loadIGD(ctx, ip, ip, srv.URL+"/desc"); err != errIGD || unexpected.Load() {
				t.Fatal(mode, err)
			}
		})
	}
}
