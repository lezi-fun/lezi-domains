package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/dns/dnsmessage"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

// No requests to public DNS, a registrant, a registrar, or a live authority.
type extFixturePDNS struct {
	mu                       sync.Mutex
	zones                    map[string]powerdns.Zone
	writes, creates, patches int
	dropPatch                bool
}

func (p *extFixturePDNS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Header.Get("X-API-Key") != "fixture" {
		w.WriteHeader(403)
		return
	}
	const prefix = "/api/v1/servers/localhost/zones"
	path := r.URL.Path
	if !strings.HasPrefix(path, prefix) {
		w.WriteHeader(404)
		return
	}
	zone := strings.TrimPrefix(path, prefix+"/")
	switch r.Method {
	case "POST":
		if path != prefix {
			w.WriteHeader(400)
			return
		}
		var z powerdns.Zone
		if json.NewDecoder(r.Body).Decode(&z) != nil || z.Account == "" || len(z.Nameservers) < 2 {
			w.WriteHeader(400)
			return
		}
		if _, ok := p.zones[z.Name]; ok {
			w.WriteHeader(409)
			return
		}
		ns := powerdns.RRset{Name: z.Name, Type: "NS", TTL: 3600}
		for _, n := range z.Nameservers {
			ns.Records = append(ns.Records, powerdns.Record{Content: n})
		}
		z.RRsets = []powerdns.RRset{ns}
		p.zones[z.Name] = z
		p.writes++
		p.creates++
		w.WriteHeader(201)
	case "GET":
		z, ok := p.zones[zone]
		if !ok {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(z)
	case "PATCH":
		z, ok := p.zones[zone]
		if !ok {
			w.WriteHeader(404)
			return
		}
		var change struct {
			RRsets []powerdns.RRset `json:"rrsets"`
		}
		if json.NewDecoder(r.Body).Decode(&change) != nil {
			w.WriteHeader(400)
			return
		}
		p.writes++
		p.patches++
		if !p.dropPatch {
			for _, s := range change.RRsets {
				var keep []powerdns.RRset
				for _, old := range z.RRsets {
					if old.Name != s.Name || old.Type != s.Type {
						keep = append(keep, old)
					}
				}
				if s.ChangeType == "REPLACE" {
					keep = append(keep, s)
				}
				z.RRsets = keep
			}
			p.zones[zone] = z
		}
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}
func extTestAnswer(n string, t dnsmessage.Type, b dnsmessage.ResourceBody) dnsmessage.Resource {
	return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(n + "."), Type: t, Class: dnsmessage.ClassINET, TTL: 240}, Body: b}
}

type extRoundTrip func(*http.Request) (*http.Response, error)

func (f extRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestExternalWireAndValidation(t *testing.T) {
	for _, s := range []string{"com", "co.uk", "127.0.0.1", "localhost", "https://foo.com", "x.internal", "child.sample.net", "user.github.io", "abc.com/path", "user@abc.net", "example.net", "-bad.net"} {
		if _, ok := extName(s); ok {
			t.Errorf("invalid zone allowed: %s", s)
		}
	}
	for _, s := range []string{"research-demo.co.uk", " DOMAIN-FIXTURE.NET. "} {
		if _, ok := extName(s); !ok {
			t.Errorf("valid rejected: %s", s)
		}
	}
	text := "quote \" or slash \\ and byte " + string([]byte{255})
	if v, ok := extChars(extQuote(text) + ` "abc"`); !ok || len(v) != 2 || v[0] != text {
		t.Fatalf("TXT segments: %q %v", v, ok)
	}
	// Exercise the actual HTTPS wire encoder/decoder without DNS/network access.
	client := &http.Client{Transport: extRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://cloudflare-dns.com/dns-query" || r.Method != "POST" {
			t.Fatal("unexpected target")
		}
		b, _ := io.ReadAll(r.Body)
		var q dnsmessage.Message
		if e := q.Unpack(b); e != nil {
			t.Fatal(e)
		}
		q.Response = true
		q.Answers = []dnsmessage.Resource{extTestAnswer("test-owner.net", dnsmessage.TypeA, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}})}
		out, _ := q.Pack()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/dns-message"}}, Body: io.NopCloser(bytes.NewReader(out)), Request: r}, nil
	})}
	a, e := extWireLookup(client)(context.Background(), "test-owner.net", dnsmessage.TypeA)
	if e != nil || len(a) != 1 || !extMatches(a[0], "test-owner.net", dnsmessage.TypeA) {
		t.Fatal(a, e)
	}
	calls := 0
	var mu sync.Mutex
	p, e := extDiscover(context.Background(), func(ctx context.Context, n string, typ dnsmessage.Type) ([]dnsmessage.Resource, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		if strings.HasPrefix(n, "ld-check-") && typ == dnsmessage.TypeA || n == "www.test-owner.net" && typ == dnsmessage.TypeA {
			return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 2}})}, nil
		}
		if n == "test-owner.net" && typ == dnsmessage.TypeTXT {
			return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.TXTResource{TXT: []string{"a", "b"}})}, nil
		}
		// One malformed value must not silently turn a CAA RRset into a partial policy.
		if n == "test-owner.net" && typ == extCAA {
			return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.UnknownResource{Type: typ, Data: []byte{0, 5, 'i', 's', 's', 'u', 'e', 'a'}}), extTestAnswer(n, typ, &dnsmessage.UnknownResource{Type: typ, Data: []byte{0, 20, 'x'}})}, nil
		}
		if n == "mail.test-owner.net" && typ == dnsmessage.TypeAAAA {
			return []dnsmessage.Resource{extTestAnswer("target.test-owner.net", typ, &dnsmessage.AAAAResource{})}, nil
		}
		return nil, nil
	}, "test-owner.net")
	if e != nil || calls > 32 || len(p.Records) != 1 || p.Records[0].Values[0] != `"a" "b"` || len(p.Warnings) == 0 {
		t.Fatal(p, calls, e)
	}
}
func TestExternalOnboardingAndRRsetHTTP(t *testing.T) {
	db := newTestDB(t)
	if e := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.ExternalDomain{}, &models.ExternalDomainClaim{}, &models.SystemSetting{}); e != nil {
		t.Fatal(e)
	}
	u := createTestUser(t, db, "ext1@example.org", true)
	other := createTestUser(t, db, "ext2@example.org", true)
	cfg := testConfig()
	cfg.DNS.DefaultNS1 = "ns1.edge.net"
	cfg.DNS.DefaultNS2 = "ns2.edge.net"
	pd := &extFixturePDNS{zones: map[string]powerdns.Zone{}}
	ts := httptest.NewServer(pd)
	defer ts.Close()
	cfg.PowerDNS.APIURL = ts.URL
	cfg.PowerDNS.APIKey = "fixture"
	h := NewExternalDomainHandler(db, cfg)
	r := gin.New()
	g := r.Group("/api", func(c *gin.Context) { n, _ := strconv.Atoi(c.GetHeader("X-Test-UID")); c.Set("user_id", uint(n)) })
	h.Register(g)
	tok := ""
	var lock sync.Mutex
	h.lookup = func(ctx context.Context, n string, typ dnsmessage.Type) ([]dnsmessage.Resource, error) {
		lock.Lock()
		defer lock.Unlock()
		if strings.HasPrefix(n, "_lezi-verify.") && typ == dnsmessage.TypeTXT && tok != "" {
			return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.TXTResource{TXT: []string{tok}})}, nil
		}
		if n == "domain-fixture.net" && typ == dnsmessage.TypeA {
			return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 34}})}, nil
		}
		if n == "domain-fixture.net" && typ == extDS {
			return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.UnknownResource{Type: typ, Data: []byte{1}})}, nil
		}
		return nil, nil
	}
	call := func(user uint, method, path string, b any, want int) map[string]any {
		t.Helper()
		code, body := doJSON(r, method, "/api/external-domains"+path, b, "X-Test-UID", fmt.Sprint(user))
		if code != want {
			t.Fatalf("%s %s user %d: found %d %v, expected %d", method, path, user, code, body, want)
		}
		return body
	}
	start := gin.H{"name": "domain-fixture.net"}
	call(u.ID, "POST", "/claims", start, 403)
	s := models.SystemSetting{SettingKey: extSetting, SettingValue: "true"}
	if e := db.Create(&s).Error; e != nil {
		t.Fatal(e)
	}
	root := models.RootDomain{Domain: "platform-fixture.net"}
	if e := db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	call(u.ID, "POST", "/claims", gin.H{"name": root.Domain}, 409)
	call(u.ID, "POST", "/claims", gin.H{"name": "co.uk"}, 400)
	q := call(u.ID, "POST", "/claims", start, 201)
	id := uint(q["id"].(float64))
	path := fmt.Sprintf("/claims/%d", id)
	call(other.ID, "POST", path+"/preview", nil, 404)
	call(u.ID, "POST", path+"/preview", nil, 409)
	call(u.ID, "POST", path+"/preview", nil, 429)
	if pd.writes != 0 {
		t.Fatal("wrote before proof")
	}
	reset := func() {
		t.Helper()
		if e := db.Model(&models.ExternalDomainClaim{}).Where("id=?", id).Updates(map[string]any{"next_check": time.Now().Add(-time.Minute), "next_confirm": time.Now().Add(-time.Minute)}).Error; e != nil {
			t.Fatal(e)
		}
	}
	reset()
	tok = q["txt_value"].(string)
	prev := call(u.ID, "POST", path+"/preview", nil, 200)
	if prev["ds"] != "present" || pd.writes != 0 {
		t.Fatal("preview state", prev)
	}
	recs := prev["records"].([]any)
	if len(recs) != 1 {
		t.Fatal(recs)
	}
	body := gin.H{"revision": prev["revision"], "selected": []string{recs[0].(map[string]any)["revision"].(string)}, "confirm_name": "domain-fixture.net"}
	expiredProof := tok
	tok = "mismatch"
	call(u.ID, "POST", path+"/confirm", body, 409)
	if pd.writes != 0 {
		t.Fatal("wrote after proof removed")
	}
	tok = expiredProof
	reset()
	// Simulate accepted PATCH with missing data on read-back: preserve pending ownership,
	// never report success, never create a second zone on retry.
	pd.dropPatch = true
	call(u.ID, "POST", path+"/confirm", body, 502)
	var z models.ExternalDomain
	db.Where("user_id=?", u.ID).First(&z)
	if z.State != "preparing" || pd.creates != 1 {
		t.Fatalf("failed import: %+v %d", z, pd.creates)
	}
	call(other.ID, "GET", fmt.Sprintf("/%d/records", z.ID), nil, 404)
	pd.dropPatch = false
	reset()
	prev = call(u.ID, "POST", path+"/preview", nil, 200)
	body["revision"] = prev["revision"]
	v := call(u.ID, "POST", path+"/confirm", body, 200)
	if v["delegation_changed"] != false || pd.creates != 1 {
		t.Fatal(v, pd.creates)
	}
	var count int64
	db.Model(&models.Domain{}).Count(&count)
	if count != 0 {
		t.Fatalf("registered external zone as paid domain")
	}
	setPath := fmt.Sprintf("/%d/records", z.ID)
	// Guidance must use the zone itself, not possibly changed deployment defaults.
	cfg.DNS.DefaultNS1 = "changed-fixture.net"
	projection := call(u.ID, "GET", setPath, nil, 200)
	if projection["nameservers"].([]any)[0] != "ns1.edge.net" {
		t.Fatal("unverified guidance", projection)
	}
	records := projection["records"].([]any)
	if len(records) != 1 {
		t.Fatal(records)
	}
	// Admin turning off onboarding must not remove existing users' control.
	db.Model(&s).Update("setting_value", "false")
	call(other.ID, "POST", "/claims", gin.H{"name": "new-domain.net"}, 403)
	set := gin.H{"name": "www", "type": "A", "ttl": 300, "values": []string{"192.0.2.4"}}
	call(other.ID, "POST", setPath, set, 404)
	call(u.ID, "POST", setPath, set, 204)
	call(u.ID, "POST", setPath, set, 409)
	records = call(u.ID, "GET", setPath, nil, 200)["records"].([]any)
	for _, x := range records {
		k := x.(map[string]any)
		if k["name"] == "www" {
			set["revision"] = k["revision"]
		}
	}
	set["values"] = []string{"192.0.2.5"}
	call(u.ID, "PUT", setPath, set, 204)
	call(u.ID, "PUT", setPath, set, 409)
	call(u.ID, "DELETE", setPath, set, 409)
	call(u.ID, "POST", setPath, gin.H{"name": "www", "type": "CNAME", "ttl": 300, "values": []string{"other.net."}}, 409)
	call(u.ID, "POST", setPath, gin.H{"name": "@", "type": "NS", "ttl": 300, "values": []string{"ns3.provider.net."}}, 422)
	for _, x := range call(u.ID, "GET", setPath, nil, 200)["records"].([]any) {
		k := x.(map[string]any)
		if k["name"] == "www" {
			set["revision"] = k["revision"]
		}
	}
	call(u.ID, "DELETE", setPath, set, 204)
	zz := pd.zones["domain-fixture.net."]
	zz.Account = "another-owner"
	pd.zones[zz.Name] = zz
	before := pd.writes
	call(u.ID, "POST", setPath, set, 409)
	if pd.writes != before {
		t.Fatal("overwrote unowned zone")
	}
}

// The API key and workspace routes share a handler. Canceling one request
// must stop that request's provider work, not cancel or mutate the shared client.
func TestExternalProviderCancellationIsPerRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"fixture.example.net.","account":"test"}`)
	}))
	defer srv.Close()
	base := &ExternalDomainHandler{pdns: powerdns.NewClient(srv.URL, "test")}
	parent, stop := context.WithCancel(context.Background())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/external-domains/1/records", nil).WithContext(parent)
	scoped, done := base.forRequest(c)
	defer done()
	if _, limited := c.Request.Context().Deadline(); !limited {
		t.Fatal("missing operation deadline")
	}
	stop()
	if _, err := scoped.pdns.GetZoneInfo("fixture.example.net"); !errors.Is(err, context.Canceled) || hits.Load() != 0 {
		t.Fatalf("canceled request reached provider or returned the wrong outcome: %v, hits=%d", err, hits.Load())
	}
	if _, err := base.pdns.GetZoneInfo("fixture.example.net"); err != nil || hits.Load() != 1 {
		t.Fatalf("another request's provider handle was mutated: %v, hits=%d", err, hits.Load())
	}
}
