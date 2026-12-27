package wasmhost

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const host = "api.example.com"
const ip = "93.184.216.34"

var approved = []string{host}

func request(s string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"url": s})
	return b
}

func TestURLContract(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		for _, s := range []string{"https://api.example.com", "https://api.example.com/v1/dns", "https://api.example.com/v1/records?zone=a.example.net&size=4", "https://api.example.com/v1/%E6%B5%8B%E8%AF%95?kind=A%20record", "https://xn--bcher-kva.de/v1"} {
			if _, ok := requestedURL(request(s), []string{host, "xn--bcher-kva.de"}); !ok {
				t.Errorf("valid URL denied: %s", s)
			}
		}
	})
	for name, raw := range map[string]json.RawMessage{
		"no permission": request("https://sub.api.example.com/x"), "suffix mismatch": request("https://notapi.example.com/"),
		"bad scheme": request("http://api.example.com/"), "scheme case": request("HTTPS://api.example.com/"),
		"port": request("https://api.example.com:8443/"), "noncanonical port": request("https://api.example.com:443/"), "empty port": request("https://api.example.com:/"),
		"upper host": request("https://API.example.com/"), "trailing dot": request("https://api.example.com./"),
		"userinfo": request("https://user@api.example.com/"), "empty userinfo": request("https://@api.example.com/"),
		"fragment": request("https://api.example.com/#"), "fragment value": request("https://api.example.com/#a"),
		"relative": request("//api.example.com/x"), "opaque": request("https:api.example.com/"), "slash": request("https://api.example.com/a\\b"),
		"multiple slash": request("https://api.example.com///b"), "space": request("https://api.example.com/a b"),
		"path traversal": request("https://api.example.com/a/../b"), "encoded segment": request("https://api.example.com/%2e%2e/b"),
		"encoded slash": request("https://api.example.com/a%2fb"), "nested encoding": request("https://api.example.com/%252F"),
		"encoded control": request("https://api.example.com/x?name=%0A"), "query syntax": request("https://api.example.com/x?x=%ff"),
		"query escape": request("https://api.example.com/x?q=%0z"), "empty query": request("https://api.example.com/?"),
		"too many params": request("https://api.example.com/?" + strings.Repeat("k=z&", 33)),
		"too long path":   request("https://api.example.com/" + strings.Repeat("x", 1024)), "too long query": request("https://api.example.com/?q=" + strings.Repeat("x", 1024)),
		"too long":   request("https://api.example.com/" + strings.Repeat("x", 2048)),
		"bare field": json.RawMessage(`"https://api.example.com/"`), "unknown field": json.RawMessage(`{"url":"https://api.example.com","headers":{}}`),
		"custom method": json.RawMessage(`{"url":"https://api.example.com","method":"POST"}`), "wrong case": json.RawMessage(`{"URL":"https://api.example.com"}`),
		"duplicate": json.RawMessage(`{"url":"https://api.example.com","url":"https://api.example.com"}`), "trailing value": json.RawMessage(`{"url":"https://api.example.com"}true`),
		"raw size": json.RawMessage(strings.Repeat(" ", 4097)), "bad string": json.RawMessage(`{"url":42}`),
	} {
		t.Run(name, func(t *testing.T) {
			// Exercise the exported entry point; invalid inputs must never need DNS.
			out, err := Get(context.Background(), approved, raw)
			if out != nil || !errors.Is(err, errHTTP) {
				t.Fatalf("got %s, %v", out, err)
			}
		})
	}
	for _, h := range []string{"localhost", "localdomain", "metadata.google.internal", "metadata.example.com", "instance-data.example.net", "localhost.example.org", "foo.local", "foo.localdomain", "host.lan", "home.arpa", "foo.onion", "_svc.sample.com", "api..example.com", "foo-.example.com", "-foo.example.com", "*.example.com", "api.example.com.", "1.2.3.4", "127.1", "2130706433", "0x7f.0x00.0x00.0x01", "0177.0.0.1", "[::1]", "[2001:4860:4860::8888]", "foo." + strings.Repeat("a", 64)} {
		// Explicitly test even when an administrator copied a prohibited address.
		if _, ok := requestedURL(request("https://"+h+"/"), []string{h}); ok {
			t.Errorf("unsupported host %q allowed", h)
		}
	}
	for _, bad := range [][]string{nil, {"*.example.com"}, {strings.ToUpper(host)}, make([]string, 9)} {
		if _, ok := requestedURL(request("https://"+host), bad); ok {
			t.Error("invalid allowlist authorized")
		}
	}
}

func TestDNSAnswerPolicy(t *testing.T) {
	for _, s := range []string{"0.0.0.1", "127.0.0.1", "10.0.0.1", "172.18.1.2", "192.168.2.1", "169.254.169.254", "100.64.0.2", "168.63.129.16", "192.0.0.1", "192.0.2.1", "192.88.99.1", "198.18.1.1", "198.51.100.2", "203.0.113.2", "239.1.2.3", "240.0.1.1", "255.255.255.255", "::", "::1", "fd12::1", "fe80::1%eth0", "ff02::1", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "64:ff9b:1::1", "2001::1", "2001:db8::1", "2002:a00:1::1", "3fff::1", "4000::1", "2606:4700::1%eth0"} {
		if publicIP(netip.MustParseAddr(s)) {
			t.Errorf("special address allowed: %s", s)
		}
	}
	if publicIP(netip.Addr{}) {
		t.Fatal("invalid address accepted")
	}
	for _, s := range []string{ip, "::ffff:93.184.216.34", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(s)) {
			t.Errorf("public address denied: %s", s)
		}
	}
	for name, ips := range map[string][]netip.Addr{
		"none": nil, "mixed": {netip.MustParseAddr(ip), netip.MustParseAddr("10.0.0.1")}, "invalid": {netip.Addr{}},
		"too many": make([]netip.Addr, 17), "local": {netip.MustParseAddr("127.0.0.1")},
	} {
		t.Run(name, func(t *testing.T) {
			p := httpPolicy{
				lookup: func(context.Context, string, string) ([]netip.Addr, error) { return ips, nil },
				dial: func(context.Context, string, string) (net.Conn, error) {
					t.Error("attempted socket for denied answer")
					return nil, errHTTP
				},
			}
			if got, err := p.get(context.Background(), approved, request("https://"+host)); got != nil || !errors.Is(err, errHTTP) {
				t.Fatal(got, err)
			}
		})
	}
}

func TestLocalAndUnknownInterfacesFailClosed(t *testing.T) {
	for _, ifaceError := range []bool{false, true} {
		p := httpPolicy{
			lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(ip)}, nil
			},
			interfaces: func() ([]net.Addr, error) {
				if ifaceError {
					return nil, errors.New("private enumeration marker")
				}
				return []net.Addr{&net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(32, 32)}}, nil
			},
			dial: func(context.Context, string, string) (net.Conn, error) {
				t.Error("should not open a socket")
				return nil, errHTTP
			},
		}
		if out, e := p.get(context.Background(), approved, request("https://"+host)); out != nil || e != errHTTP {
			t.Fatal(out, e)
		}
	}
}

// The resolver returns a synthetic address. Only the test dialer maps that
// validated literal to a loopback httptest.Server. No test routes external traffic.
func localPolicy(t *testing.T, fn http.HandlerFunc) (httpPolicy, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	s := httptest.NewUnstartedServer(fn)
	s.Config.ErrorLog = log.New(io.Discard, "", 0) // certificate mismatch is an expected case
	s.StartTLS()
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	var lookups, dials atomic.Int32
	p := httpPolicy{
		lookup: func(ctx context.Context, network, name string) ([]netip.Addr, error) {
			lookups.Add(1)
			if network != "ip" || !strings.HasSuffix(name, ".") {
				t.Errorf("nonabsolute lookup: %q %q", network, name)
			}
			return []netip.Addr{netip.MustParseAddr(ip)}, nil
		},
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dials.Add(1)
			if network != "tcp" || addr != net.JoinHostPort(ip, "443") {
				t.Errorf("not pinned: %q %q", network, addr)
				return nil, errHTTP
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", s.Listener.Addr().String())
		}, roots: roots, interfaces: func() ([]net.Addr, error) { return []net.Addr{&net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}}, nil },
	}
	return p, &lookups, &dials
}
func TestPinnedTLSContract(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	p, lookups, dials := localPolicy(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Host != host || r.TLS.ServerName != host || r.URL.RawQuery != "q=dns" || r.Header.Get("Accept") != "application/json" || r.ContentLength != 0 {
			t.Error("original HTTPS origin or GET contract not retained")
		}
		for _, k := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Referer", "Accept-Encoding", "X-Forwarded-For"} {
			if r.Header.Get(k) != "" {
				t.Errorf("%s must not be forwarded", k)
			}
		}
		w.Header().Set("Set-Cookie", "opaque=not-guest-data")
		w.Header().Set("X-Private", "not-guest-data")
		w.Header().Set("Content-Encoding", "identity")
		w.Header().Set("Content-Type", "application/dns+json; charset=UTF-8")
		_, _ = io.WriteString(w, `{ "ns" : ["ns.example.com"],"serial":9007199254740993 }`)
	})
	for range 2 {
		out, err := p.get(context.Background(), approved, request("https://"+host+"/v1/records?q=dns"))
		if err != nil || string(out) != `{"status":200,"body":{"ns":["ns.example.com"],"serial":9007199254740993}}` {
			t.Fatal(string(out), err)
		}
	}
	if lookups.Load() != 2 || dials.Load() != 2 {
		t.Fatalf("unexpected lookups/dials %d/%d", lookups.Load(), dials.Load())
	}
	// A second DNS query within the same invocation would now produce a different
	// answer. A successful response with one lookup verifies pinned transport.
	resolve := p.lookup
	var n atomic.Int32
	p.lookup = func(ctx context.Context, net, name string) ([]netip.Addr, error) {
		if name != host+"." {
			t.Error("wrong absolute hostname")
		}
		if n.Add(1) > 1 {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return resolve(ctx, net, name)
	}
	if _, err := p.get(context.Background(), approved, request("https://"+host+"/v1/records?q=dns")); err != nil || n.Load() != 1 {
		t.Fatal("unexpected re-resolution", err, n.Load())
	}
}
func TestTLSRequiresOriginalHostname(t *testing.T) {
	p, _, dials := localPolicy(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unverified peer received request") })
	wrong := "other.example.org"
	if b, e := p.get(context.Background(), []string{wrong}, request("https://"+wrong)); b != nil || !errors.Is(e, errHTTP) || dials.Load() != 1 {
		t.Fatal(b, e, dials.Load())
	}
}
func TestHTTPResponseBoundaries(t *testing.T) {
	var hits atomic.Int32
	p, _, _ := localPolicy(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/redirect":
			w.Header().Set("Location", "https://"+host+"/follow")
			w.WriteHeader(302)
		case "/follow":
			t.Error("followed redirect")
		case "/204":
			w.WriteHeader(204)
		case "/404":
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"private":"not-guest-data"}`)
		case "/error":
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(503)
			_, _ = io.WriteString(w, "not-guest-data")
		case "/encoded":
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = io.WriteString(w, `{}`)
		case "/type":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `{}`)
		case "/multiple-types":
			w.Header().Add("Content-Type", "text/html")
			_, _ = io.WriteString(w, `{}`)
		case "/headers":
			w.Header().Set("Oversized", strings.Repeat("a", 20<<10))
			_, _ = io.WriteString(w, `{}`)
		case "/empty":
			w.WriteHeader(200)
		case "/invalid":
			_, _ = io.WriteString(w, `{} false`)
		case "/dupes":
			_, _ = io.WriteString(w, `{"a":{"x":1,"x":2}}`)
		case "/depth":
			_, _ = io.WriteString(w, strings.Repeat("[", 18)+strings.Repeat("]", 18))
		case "/budget":
			_, _ = io.WriteString(w, "["+strings.Repeat("0,", 2048)+"0]")
		case "/large":
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, `"`+strings.Repeat("a", maxBody)+`"`)
		case "/output-cap":
			_, _ = io.WriteString(w, `"`+strings.Repeat("<", 3000)+`"`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
	})
	for _, s := range []string{"redirect", "encoded", "type", "multiple-types", "headers", "empty", "invalid", "dupes", "depth", "budget", "large", "output-cap"} {
		t.Run(s, func(t *testing.T) {
			before := hits.Load()
			got, e := p.get(context.Background(), approved, request("https://"+host+"/"+s))
			if got != nil || !errors.Is(e, errHTTP) || hits.Load() != before+1 {
				t.Fatalf("expected one request and generic failure: %s %v", got, e)
			}
		})
	}
	for path, status := range map[string]string{"204": "204", "404": "404", "error": "503"} {
		got, e := p.get(context.Background(), approved, request("https://"+host+"/"+path))
		if string(got) != `{"status":`+status+`,"body":null}` || e != nil {
			t.Fatalf("%s %s %v", path, got, e)
		}
	}
}
func TestDeadlineAndCapacity(t *testing.T) {
	t.Run("caller cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if out, e := Get(ctx, approved, request("https://"+host)); out != nil || !errors.Is(e, errHTTP) {
			t.Fatal(out, e)
		}
	})
	t.Run("DNS deadline and error redaction", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer cancel()
		p := httpPolicy{lookup: func(c context.Context, _, _ string) ([]netip.Addr, error) {
			<-c.Done()
			return nil, errors.New("private source marker, not a guest error")
		}}
		if out, e := p.get(ctx, approved, request("https://"+host)); out != nil || e != errHTTP {
			t.Fatal(out, e)
		}
	})
	t.Run("budget and bounded concurrent calls", func(t *testing.T) {
		started := make(chan struct{}, cap(outboundSlots))
		finished := make(chan struct{}, cap(outboundSlots))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		p := httpPolicy{lookup: func(c context.Context, _, _ string) ([]netip.Addr, error) {
			end, ok := c.Deadline()
			if !ok || time.Until(end) > httpTimeout {
				t.Error("missing broker deadline")
			}
			started <- struct{}{}
			<-c.Done()
			return nil, c.Err()
		}}
		for range cap(outboundSlots) {
			go func() { _, _ = p.get(ctx, approved, request("https://"+host)); finished <- struct{}{} }()
		}
		for range cap(outboundSlots) {
			<-started
		}
		p2 := httpPolicy{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			t.Error("over-capacity call started DNS")
			return nil, errHTTP
		}}
		if out, e := p2.get(ctx, approved, request("https://"+host)); out != nil || e != errHTTP {
			t.Fatal(out, e)
		}
		cancel()
		for range cap(outboundSlots) {
			<-finished
		}
		if len(outboundSlots) != 0 {
			t.Error("capacity did not recover")
		}
	})
}
