// Package wasmhost provides application-side brokers for approved plugin capabilities.
package wasmhost

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"opendomain/internal/netguard"
	"opendomain/plugins/wasmplugin"
)

const (
	maxURL      = 2048
	maxPath     = 1024
	maxQuery    = 1024
	maxBody     = 12 << 10
	maxResult   = 16 << 10
	httpTimeout = 2 * time.Second
)

// Do not put external bodies, headers, hostnames, queries or transport errors in
// logs or guest errors. The server-side caller owns identity and authorization.
var errHTTP = errors.New("plugin HTTP request unavailable")

// No queue of waiting goroutines. Per-invocation limits are additionally enforced by the ABI.
var outboundSlots = make(chan struct{}, 8)

// Get and Write retain the original unauthenticated entry points.
func Get(ctx context.Context, approved []string, raw json.RawMessage) (json.RawMessage, error) {
	return Request(ctx, wasmplugin.Permissions{Network: approved}, http.MethodGet, raw, "")
}
func Write(ctx context.Context, permissions wasmplugin.Permissions, verb string, raw json.RawMessage) (json.RawMessage, error) {
	if verb == http.MethodGet {
		return nil, errHTTP
	}
	return Request(ctx, permissions, verb, raw, "")
}

// Request receives only sanitized request parameters and an optional
// Authorization value from the approved invocation. Browser and application
// credentials are never forwarded. Destination rules are checked again here.
func Request(ctx context.Context, permissions wasmplugin.Permissions, verb string, raw json.RawMessage, authorization string) (json.RawMessage, error) {
	d := net.Dialer{Timeout: 750 * time.Millisecond}
	return (httpPolicy{lookup: net.DefaultResolver.LookupNetIP, dial: d.DialContext}).request(ctx, permissions, verb, raw, authorization)
}

func (p httpPolicy) request(ctx context.Context, permissions wasmplugin.Permissions, verb string, raw json.RawMessage, authorization string) (json.RawMessage, error) {
	if authorization != "" && (!permissions.Authorization || !wasmplugin.ValidAuthorization(authorization)) {
		return nil, errHTTP
	}
	// The receiver is a value copy for this single RoundTrip.
	p.authorization = authorization
	if verb == http.MethodGet {
		return p.get(ctx, permissions.Network, raw)
	}
	return p.write(ctx, permissions, verb, raw)
}

func (p httpPolicy) write(parent context.Context, permissions wasmplugin.Permissions, verb string, raw json.RawMessage) (json.RawMessage, error) {
	resource, body, ok := permissions.ValidateHTTPWrite(verb, raw)
	if !ok {
		return nil, errHTTP
	}
	parsed, err := url.Parse(resource)
	if err != nil {
		return nil, errHTTP
	}
	r, _ := json.Marshal(map[string]string{"url": resource})
	u, ok := requestedURL(r, []string{parsed.Host})
	if !ok {
		return nil, errHTTP
	}
	return p.send(parent, u, verb, body)
}

type httpPolicy struct {
	authorization string
	freeDNSNoHost bool // typed backend lookup only; do not return provider error text
	lookup        func(context.Context, string, string) ([]netip.Addr, error)
	dial          func(context.Context, string, string) (net.Conn, error)
	interfaces    func() ([]net.Addr, error) // nil in production: OS interface addresses
	roots         *x509.CertPool             // nil in production: OS trust store; no client certificate
}

func requestedURL(raw []byte, approved []string) (*url.URL, bool) {
	if len(raw) == 0 || len(raw) > 4096 || !utf8.Valid(raw) || len(approved) == 0 || len(approved) > 8 {
		return nil, false
	}
	// Token reads enforce one case-sensitive string field, including rejecting duplicates.
	d := json.NewDecoder(bytes.NewReader(raw))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		return nil, false
	}
	t, e = d.Token()
	if e != nil || t != "url" {
		return nil, false
	}
	t, e = d.Token()
	s, ok := t.(string)
	if e != nil || !ok || len(s) > maxURL || !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "#\\") {
		return nil, false
	}
	t, e = d.Token()
	if e != nil || t != json.Delim('}') {
		return nil, false
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, false
	}
	for _, b := range []byte(s) {
		if b < 0x21 || b > 0x7e {
			return nil, false
		}
	}
	u, e := url.ParseRequestURI(s)
	if e != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Host != u.Hostname() ||
		u.ForceQuery || u.String() != s || len(u.EscapedPath()) > maxPath || len(u.RawQuery) > maxQuery ||
		!validHost(u.Host) || !slices.Contains(approved, u.Host) {
		return nil, false
	}
	// Avoid route normalization differences between Go and upstream servers.
	rawPath := strings.ToLower(u.EscapedPath())
	if !safeURLText(u.Path) || strings.ContainsAny(u.Path, "?#") || strings.Contains(u.Path, "//") ||
		strings.Contains(rawPath, "%2f") || strings.Contains(rawPath, "%25") {
		return nil, false
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return nil, false
		}
	}
	if strings.Count(u.RawQuery, "&") >= 32 {
		return nil, false
	}
	query, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return nil, false
	}
	for k, vs := range query {
		if k == "" || !safeURLText(k) {
			return nil, false
		}
		for _, v := range vs {
			if !safeURLText(v) {
				return nil, false
			}
		}
	}
	return u, true
}

func safeURLText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, '\\') &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func validHost(s string) bool {
	if len(s) < 3 || len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	labels := strings.Split(s, ".")
	tld := labels[len(labels)-1]
	if len(tld) < 2 || slices.Contains([]string{"localhost", "localdomain", "local", "internal", "intranet", "private", "lan", "home", "corp", "test", "invalid", "example", "onion", "alt", "arpa"}, tld) {
		return false
	}
	for _, label := range labels {
		if label == "metadata" || label == "instance-data" || label == "instance-metadata" || label == "localhost" {
			return false
		}
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	// An ASCII TLD or A-label, never a numeric IP or legacy numeric encoding.
	if !strings.HasPrefix(tld, "xn--") {
		for _, c := range tld {
			if c < 'a' || c > 'z' {
				return false
			}
		}
	}
	return true
}

// netguard covers private/link-local/CGNAT addresses. Plugin egress also denies
// documentation, benchmark, transition, special-use and infrastructure targets.
// For IPv6, default-deny outside global unicast 2000::/3 (e.g. NAT64 and mapped
// forwarding formats). IPv4-mapped answers are evaluated as their real IPv4.
var special = func() []netip.Prefix {
	var all []netip.Prefix
	for _, s := range []string{
		"192.0.0.0/24", "192.0.2.0/24", "192.31.196.0/24", "192.52.193.0/24", "192.88.99.0/24", "192.175.48.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "168.63.129.16/32",
		"2001::/23", "2001:db8::/32", "2002::/16", "2620:4f:8000::/48", "3fff::/20",
	} {
		all = append(all, netip.MustParsePrefix(s))
	}
	return all
}()
var globalV6 = netip.MustParsePrefix("2000::/3")

func publicIP(addr netip.Addr) bool {
	ip := addr.Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || netguard.BlockedIP(net.IP(ip.AsSlice())) || ip.Is6() && !globalV6.Contains(ip) {
		return false
	}
	for _, p := range special {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// A publicly numbered NIC on this host is still not an external service.
func (p httpPolicy) external(ips []netip.Addr) bool {
	list := p.interfaces
	if list == nil {
		list = net.InterfaceAddrs
	}
	addresses, err := list()
	if err != nil {
		return false
	}
	for _, address := range addresses {
		var raw net.IP
		switch a := address.(type) {
		case *net.IPNet:
			raw = a.IP
		case *net.IPAddr:
			raw = a.IP
		default:
			return false
		}
		local, ok := netip.AddrFromSlice(raw)
		if !ok {
			return false
		}
		for _, ip := range ips {
			if ip.Unmap() == local.Unmap() {
				return false
			}
		}
	}
	return true
}

func (p httpPolicy) get(parent context.Context, allow []string, raw []byte) (json.RawMessage, error) {
	u, ok := requestedURL(raw, allow)
	if !ok {
		return nil, errHTTP
	}
	return p.send(parent, u, http.MethodGet, nil)
}
func (p httpPolicy) send(parent context.Context, u *url.URL, verb string, payload []byte) (json.RawMessage, error) {
	return p.sendBound(parent, u, verb, payload, "", "application/json")
}

// BackendRequest is only for a trusted business handler. The WASM guest cannot
// supply URL, credentials, headers, verb, identity, or readback expectations.
// Addition to the exact endpoint for GET is encoded by the host, never concatenated.
func BackendRequest(ctx context.Context, endpoint, verb, auth, contentType string, query url.Values, payload []byte) (json.RawMessage, error) {
	u, e := url.Parse(endpoint)
	if e != nil || u.RawQuery != "" || u.Fragment != "" || len(payload) > 32768 {
		return nil, errHTTP
	}
	// FreeDNS v1 routes its two state-changing actions with a fixed, public
	// query selector. Neither arbitrary POST query parameters nor credentials belong here.
	allowedPostSelector := len(query) == 1 && len(query["action"]) == 1 && (query.Get("action") == "domain.create" || query.Get("action") == "domain.nameservers")
	if verb != "GET" && verb != "POST" || verb == "GET" && len(payload) > 0 || verb == "POST" && len(query) > 0 && !allowedPostSelector {
		return nil, errHTTP
	}
	if contentType != "application/json" && contentType != "application/x-www-form-urlencoded" {
		return nil, errHTTP
	}
	if len(auth) > 8192 || strings.ContainsAny(auth, "\r\n") || (auth != "" && !(strings.HasPrefix(auth, "Bearer ") || strings.HasPrefix(auth, "Basic "))) {
		return nil, errHTTP
	}
	u.RawQuery = query.Encode()
	raw, _ := json.Marshal(map[string]string{"url": u.String()})
	u, ok := requestedURL(raw, []string{u.Host})
	if !ok {
		return nil, errHTTP
	}
	d := net.Dialer{Timeout: 750 * time.Millisecond}
	return (httpPolicy{lookup: net.DefaultResolver.LookupNetIP, dial: d.DialContext, freeDNSNoHost: verb == "GET" && len(query) == 2 && query.Get("action") == "domain.nameservers" && query.Get("domain") != ""}).sendBound(ctx, u, verb, payload, auth, contentType)
}
func (p httpPolicy) sendBound(parent context.Context, u *url.URL, verb string, payload []byte, auth, contentType string) (json.RawMessage, error) {

	if parent == nil || parent.Err() != nil {
		return nil, errHTTP
	}
	select {
	case outboundSlots <- struct{}{}:
		defer func() { <-outboundSlots }()
	default:
		return nil, errHTTP
	}
	ctx, cancel := context.WithTimeout(parent, httpTimeout)
	defer cancel()
	// Absolute lookup avoids resolver search-list expansion. Refuse the entire
	// answer if even one IP is unsafe. No DNS resolution takes place during dial.
	ips, err := p.lookup(ctx, "ip", u.Host+".")
	if err != nil || len(ips) == 0 || len(ips) > 16 || ctx.Err() != nil {
		return nil, errHTTP
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, errHTTP
		}
	}
	if !p.external(ips) || ctx.Err() != nil {
		return nil, errHTTP
	}
	tr := &http.Transport{
		Proxy: nil, DisableKeepAlives: true, DisableCompression: true,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Host, RootCAs: p.roots},
		TLSHandshakeTimeout: time.Second, ResponseHeaderTimeout: time.Second,
		MaxResponseHeaderBytes: 8 << 10, MaxConnsPerHost: 1,
		DialContext: func(_ context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != net.JoinHostPort(u.Host, "443") {
				return nil, errHTTP
			}
			for _, ip := range ips[:min(len(ips), 4)] {
				if ctx.Err() != nil {
					break
				}
				// Use the invocation context, not Transport's detached dial context.
				c, e := p.dial(ctx, "tcp", net.JoinHostPort(ip.Unmap().String(), "443"))
				if e == nil {
					return c, nil
				}
			}
			return nil, errHTTP
		},
	}
	defer tr.CloseIdleConnections()
	var in io.Reader
	if payload != nil {
		in = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, verb, u.String(), in)
	if err != nil {
		return nil, errHTTP
	}
	if payload != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if p.authorization != "" {
		req.Header.Set("Authorization", p.authorization)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "LeziDomains-PluginHost/1")
	// A single RoundTrip, not Client.Do: absolutely no redirects, cookies, auth
	// retry, user-configured proxies, or implicit copying of upstream headers.
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return nil, errHTTP
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 && resp.StatusCode < 400 || resp.StatusCode > 599 {
		return nil, errHTTP
	}
	body := json.RawMessage("null")
	if (resp.StatusCode < 300 && resp.StatusCode != 204 && resp.StatusCode != 205) || (resp.StatusCode == 404 && p.freeDNSNoHost) {
		ce := resp.Header.Values("Content-Encoding")
		if resp.ContentLength > maxBody || len(resp.Header.Values("Content-Type")) != 1 || (len(ce) != 0 && (len(ce) != 1 || !strings.EqualFold(ce[0], "identity"))) {
			return nil, errHTTP
		}
		mt, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if e != nil || !(mt == "application/json" || strings.HasPrefix(mt, "application/") && strings.HasSuffix(mt, "+json")) {
			return nil, errHTTP
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if e != nil || len(b) > maxBody || !strictBodyJSON(b) {
			return nil, errHTTP
		}
		if resp.StatusCode == 404 {
			var r struct {
				OK    *bool  `json:"ok"`
				Error string `json:"error"`
			}
			if json.Unmarshal(b, &r) == nil && r.OK != nil && !*r.OK && r.Error == "nohost" {
				body = json.RawMessage(`{"ok":false,"error":"nohost"}`)
			}
		} else {
			body = b
		}
	}
	reply, err := json.Marshal(struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}{resp.StatusCode, body})
	if err != nil || ctx.Err() != nil || len(reply) > maxResult {
		return nil, errHTTP
	}
	return reply, nil
}

// Bound nesting and token count, forbid duplicate keys and trailing values;
// preserve the upstream JSON bytes/number precision (never float64 decode).
func strictBodyJSON(b []byte) bool {
	if len(b) == 0 || !utf8.Valid(b) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	nodes := 0
	var next func(int) bool
	next = func(depth int) bool {
		nodes++
		if depth > 16 || nodes > 2048 {
			return false
		}
		t, e := d.Token()
		if e != nil {
			return false
		}
		switch t {
		case json.Delim('{'):
			seen := map[string]bool{}
			for d.More() {
				x, e := d.Token()
				key, ok := x.(string)
				if e != nil || !ok || seen[key] || len(key) > 256 || !next(depth+1) {
					return false
				}
				seen[key] = true
			}
			t, e = d.Token()
			return e == nil && t == json.Delim('}')
		case json.Delim('['):
			for d.More() {
				if !next(depth + 1) {
					return false
				}
			}
			t, e = d.Token()
			return e == nil && t == json.Delim(']')
		default:
			_, delim := t.(json.Delim)
			return !delim
		}
	}
	if !next(0) {
		return false
	}
	_, e := d.Token()
	return e == io.EOF
}
