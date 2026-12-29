package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"net/http"
	"net/http/httptest"
	"net/url"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
	"opendomain/plugins/wasmplugin"
	"slices"
	"strings"
	"sync"
	"testing"
)

const fdDom = "sample.kz.ci"

var fdDefaults = []string{"ns1.example.net", "ns2.example.net", "ns3.example.net", "ns4.example.net"}

type fdFixture struct {
	fixtureMarker                                      string
	t                                                  *testing.T
	db                                                 *gorm.DB
	cfg                                                *config.Config
	p                                                  Plugin
	domain                                             *models.Domain
	snapshot                                           string
	existing                                           bool
	canonical                                          []wasmplugin.FreeDNSRecord
	ns                                                 []string
	stamp                                              string
	createCalls, setCalls                              int
	loseCreate, loseSet, refuseSet, badRead, nohostErr bool
	zone                                               *powerdns.Zone
	client                                             *powerdns.Client
	zoneCreates                                        int
}

func fdFixtureSetup(t *testing.T) *fdFixture {
	t.Helper()
	db, cfg, p := testBackend(t, "freedns")
	cfg.DNS = config.DNSConfig{DefaultNS1: fdDefaults[0], DefaultNS2: fdDefaults[1], DefaultNS3: fdDefaults[2], DefaultNS4: fdDefaults[3]}
	if e := db.AutoMigrate(&FreeDNSReceipt{}); e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{
		"CREATE TABLE domains (id INTEGER PRIMARY KEY, user_id INTEGER, root_domain_id INTEGER, full_domain TEXT, deleted_at DATETIME)",
		"CREATE TABLE dns_records (id INTEGER PRIMARY KEY, domain_id INTEGER, name TEXT, type TEXT, content TEXT, ttl INTEGER, priority INTEGER, is_active BOOLEAN, synced_to_powerdns BOOLEAN, sync_error TEXT, last_synced_at DATETIME, created_at DATETIME, updated_at DATETIME, deleted_at DATETIME)",
		"INSERT INTO domains(id,user_id,root_domain_id,full_domain) VALUES(17,42,7,'sample.kz.ci')",
	} {
		if e := db.Exec(q).Error; e != nil {
			t.Fatal(e)
		}
	}
	f := &fdFixture{t: t, db: db, cfg: cfg, p: p, stamp: "2026-02-03 04:05:06", domain: &models.Domain{ID: 17, UserID: 42, Subdomain: "sample", FullDomain: fdDom, RootDomainID: 7, RootDomain: &models.RootDomain{ID: 7, Domain: "kz.ci", Provider: p.Manifest.ID}}}
	old := upstreamRequest
	upstreamRequest = f.request
	t.Cleanup(func() { upstreamRequest = old })
	raw := json.RawMessage(`{"apex_ipv4":"1.1.1.1","apex_ipv6":"2606:4700:4700:0::1111","apex_txt":"key=sample"}`)
	snapshot, e := PrepareRegistrar(db, cfg, f.domain.RootDomain, 42, "sample", &models.RegistrarInput{Digest: p.Manifest.BackendDigest, Fields: raw}, "ORDER-1")
	if e != nil {
		t.Fatal(e)
	}
	f.snapshot = snapshot
	f.canonical = []wasmplugin.FreeDNSRecord{{Name: "@", Type: "A", Value: "1.1.1.1", TTL: 3600}, {Name: "@", Type: "AAAA", Value: "2606:4700:4700::1111", TTL: 3600}, {Name: "@", Type: "TXT", Value: "key=sample", TTL: 3600}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/zones/"+fdDom+".") {
			t.Error("unexpected PDNS operation:", r.Method, r.URL.Path)
			http.Error(w, "bad", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if f.zone == nil {
			http.Error(w, `{"error":"missing"}`, 404)
			return
		}
		json.NewEncoder(w).Encode(f.zone)
	}))
	t.Cleanup(server.Close)
	f.client = powerdns.NewClient(server.URL, "synthetic-pdns")
	return f
}
func (f *fdFixture) GetZone(name string) (*powerdns.Zone, error) { return f.client.GetZone(name) }
func (f *fdFixture) CreateClaimedZone(dom string, ns []string, sets []powerdns.RRset) error {
	f.zoneCreates++
	if f.zone != nil || dom != fdDom || f.createCalls != 1 || f.setCalls != 0 || !slices.Equal(ns, fdDefaults) {
		f.t.Fatal("unsafe zone bootstrap")
	}
	f.zone = &powerdns.Zone{Name: dom + ".", Kind: "Master", Account: "ld-claim-only", RRsets: sets}
	var a []powerdns.Record
	for _, n := range ns {
		a = append(a, powerdns.Record{Content: n + "."})
	}
	f.zone.RRsets = append(f.zone.RRsets, powerdns.RRset{Name: dom + ".", Type: "SOA", TTL: 3600, Records: []powerdns.Record{{Content: "ns1.example.net. hostmaster.example.net. 1 60 60 600 60"}}}, powerdns.RRset{Name: dom + ".", Type: "NS", TTL: 3600, Records: a})
	return nil
}
func (f *fdFixture) request(c context.Context, ep, method, auth, typ string, q url.Values, body []byte) (json.RawMessage, error) {
	t := f.t
	if ep != "https://dash.freedns.my/api.php" || auth != "Bearer registrar-only-key" || typ != "application/json" {
		t.Fatalf("wrong merchant scope")
	}
	action := q.Get("action")
	if (method == "GET" && (q.Get("domain") != fdDom || len(q) != 2 || body != nil)) || (method == "POST" && len(q) != 1) {
		t.Fatal("unexpected routing")
	}
	ns := slices.Clone(f.ns)
	if ns == nil {
		ns = []string{}
	}
	info := map[string]any{"name": fdDom, "zone": "kz.ci", "created_at": f.stamp, "status": "active", "delegated": len(ns) > 0, "nameservers": ns, "records": len(f.canonical)}
	switch method + " " + action {
	case "GET domain.nameservers":
		if !f.existing {
			if f.nohostErr {
				return json.RawMessage(`{"status":404,"body":null}`), nil
			}
			return json.RawMessage(`{"status":404,"body":{"ok":false,"error":"nohost"}}`), nil
		}
		return goodBody(map[string]any{"ok": true, "domain": fdDom, "domain_info": info, "state": map[string]any{"delegated": len(ns) > 0, "nameservers": ns, "zone_allows_nameservers": true, "zone_dns_frozen": false}})
	case "POST domain.create":
		var a struct {
			Name    string
			Records []wasmplugin.FreeDNSRecord
		}
		if e := json.Unmarshal(body, &a); e != nil || a.Name != fdDom || !slices.Equal(a.Records, f.canonical) {
			t.Fatal("checkout root records not forwarded exactly", string(body))
		}
		f.createCalls++
		if f.existing {
			t.Fatal("repeat create")
		}
		f.existing = true
		if f.loseCreate {
			return nil, errors.New("transport closed after apply")
		}
		return goodBody(map[string]any{"ok": true, "created": true, "domain_id": 97, "domain": info, "records": a.Records})
	case "GET records":
		if !f.existing {
			t.Fatal("unexpected record lookup")
		}
		got := slices.Clone(f.canonical)
		if f.badRead {
			got[0].Value = "1.0.0.1"
		}
		return goodBody(map[string]any{"ok": true, "domain": fdDom, "status": "active", "records": got})
	case "POST domain.nameservers":
		var a struct {
			Domain      string
			Nameservers []string
		}
		if json.Unmarshal(body, &a) != nil || a.Domain != fdDom || !f.existing || f.zone == nil || (f.fixtureMarker != "" && f.zone.Account != f.fixtureMarker || f.fixtureMarker == "" && f.zone.Account != "ld-claim-only") {
			t.Fatal("delegation before local authority")
		}
		f.setCalls++
		if !f.refuseSet {
			f.ns = slices.Clone(a.Nameservers)
		}
		if f.loseSet {
			return nil, errors.New("reply unavailable")
		}
		return goodBody(map[string]any{"ok": !f.refuseSet})
	default:
		t.Fatalf("uncontracted upstream operation %s %s", method, action)
	}
	return nil, nil
}
func (f *fdFixture) reg() error {
	return RegisterWithIntent(f.db, f.cfg, f.domain.RootDomain, 42, "sample", true, f.snapshot, fdDefaults, "ORDER-1")
}
func (f *fdFixture) finish() (bool, error) {
	return MaterializeFreeDNS(f.db, f.cfg, f.domain, fdDefaults, f, "ld-claim-only")
}
func TestFreeDNSCheckoutThroughRealWASMLifecycle(t *testing.T) {
	f := fdFixtureSetup(t)
	if f.createCalls != 0 || f.setCalls != 0 {
		t.Fatal("checkout wrote upstream")
	}
	for _, tc := range []struct {
		uid uint
		ref string
	}{{43, "ORDER-1"}, {42, "OTHER"}} {
		if e := RegisterWithIntent(f.db, f.cfg, f.domain.RootDomain, tc.uid, "sample", true, f.snapshot, fdDefaults, tc.ref); !errors.Is(e, ErrBackendInput) {
			t.Fatalf("wrong owner or order accepted: %v", e)
		}
	}
	if e := f.reg(); e != nil {
		t.Fatal(e)
	}
	if e := f.reg(); e != nil {
		t.Fatal(e)
	}
	if f.createCalls != 1 || f.setCalls != 0 {
		t.Fatal("create or NS timing")
	}
	f.loseSet = true // a lost acknowledgement may be recovered only via independent GET.
	if yes, e := f.finish(); !yes || e != nil {
		t.Fatal("cutover", yes, e)
	}
	if f.setCalls != 1 || f.zoneCreates != 1 || !slices.Equal(fdDefaults, f.ns) {
		t.Fatal("incomplete delegation")
	}
	var rec []models.DNSRecord
	if e := f.db.Where("domain_id=?", 17).Order("id").Find(&rec).Error; e != nil || len(rec) != 3 {
		t.Fatal(rec, e)
	}
	for i, r := range rec {
		if !r.SyncedToPowerDNS || r.Content != f.canonical[i].Value || r.Name != "@" {
			t.Fatal("local member view does not match")
		}
	}
	// User can edit or remove initial records later. No re-seeding on ordinary reconciliation.
	f.zone.RRsets[0].Records[0].Content = "1.0.0.1"
	f.db.Delete(&rec[0])
	if yes, e := f.finish(); yes || e != nil || f.zoneCreates != 1 || f.setCalls != 1 {
		t.Fatal("initial plan re-applied", yes, e)
	}
}
func TestFreeDNSMissingOrAmbiguousEvidenceDoesNotMutate(t *testing.T) {
	t.Run("foreign merchant name", func(t *testing.T) {
		f := fdFixtureSetup(t)
		f.existing = true
		if e := f.reg(); e == nil || f.createCalls != 0 || f.setCalls != 0 {
			t.Fatal(e)
		}
	})
	t.Run("blank 404", func(t *testing.T) {
		f := fdFixtureSetup(t)
		f.nohostErr = true
		if e := f.reg(); e == nil || f.createCalls != 0 {
			t.Fatal(e)
		}
	})
	t.Run("create ack lost", func(t *testing.T) {
		f := fdFixtureSetup(t)
		f.loseCreate = true
		if e := f.reg(); !errors.Is(e, ErrBackendUnknown) {
			t.Fatal(e)
		}
		if e := f.reg(); !errors.Is(e, ErrBackendUnknown) || f.createCalls != 1 {
			t.Fatal(e)
		}
		if _, e := f.finish(); e == nil || f.setCalls != 0 {
			t.Fatal(e)
		}
	})
	t.Run("initial readback mismatch", func(t *testing.T) {
		f := fdFixtureSetup(t)
		f.badRead = true
		if e := f.reg(); !errors.Is(e, ErrBackendUnknown) {
			t.Fatal(e)
		}
		if _, e := f.finish(); e == nil || f.zoneCreates != 0 || f.setCalls != 0 {
			t.Fatal(e)
		}
	})
	t.Run("foreign child zone", func(t *testing.T) {
		f := fdFixtureSetup(t)
		if e := f.reg(); e != nil {
			t.Fatal(e)
		}
		f.zone = &powerdns.Zone{Name: fdDom + ".", Kind: "Master", Account: "unrelated"}
		if _, e := f.finish(); e == nil || f.zoneCreates != 0 || f.setCalls != 0 {
			t.Fatal(e)
		}
	})
	t.Run("NS multiset refused", func(t *testing.T) {
		f := fdFixtureSetup(t)
		if e := f.reg(); e != nil {
			t.Fatal(e)
		}
		f.refuseSet = true
		for i := 0; i < 2; i++ {
			if _, e := f.finish(); e == nil {
				t.Fatal("false ready")
			}
		}
		if f.setCalls != 1 || f.createCalls != 1 {
			t.Fatalf("blind write retry %d/%d", f.createCalls, f.setCalls)
		}
	})
	t.Run("denied data and nameservers", func(t *testing.T) {
		f := fdFixtureSetup(t)
		for _, v := range []string{`{}`, `{"apex_txt":"alone"}`, `{"apex_ipv4":"192.0.2.1"}`, `{"apex_ipv4":"10.0.0.1"}`, `{"apex_ipv6":"2001:db8::7"}`, `{"apex_ipv6":"fd00::1"}`, `{"apex_ipv4":"bad"}`, `{"apex_ipv4":"192.0.2.1","token":"extra"}`, `{"apex_ipv4":"192.0.2.1","apex_ipv4":"192.0.2.2"}`, `{"apex_ipv6":"fe80::1%eth0"}`} {
			if _, e := PrepareRegistrar(f.db, f.cfg, f.domain.RootDomain, 42, "sample", &models.RegistrarInput{Digest: f.p.Manifest.BackendDigest, Fields: json.RawMessage(v)}, "ORDER-1"); e == nil {
				t.Fatal("invalid checked out", v)
			}
		}
		if e := RegisterWithIntent(f.db, f.cfg, f.domain.RootDomain, 42, "sample", true, f.snapshot, []string{"ns1.sample.kz.ci", "ns.valid.example"}, "ORDER-1"); e == nil || f.createCalls != 0 {
			t.Fatal("glue-dependent NS")
		}
	})
}

// Test-only process fixtures for the external HTTP-handler test package.
// Nothing here can change the production transport or supply a live credential.
func FreeDNSPortalFixtureForTest(t *testing.T) (string, func() (int, int)) {
	f := &fdFixture{t: t, stamp: "2026-02-03 04:05:06", canonical: []wasmplugin.FreeDNSRecord{{Name: "@", Type: "A", Value: "1.1.1.1", TTL: 3600}, {Name: "@", Type: "AAAA", Value: "2606:4700:4700::1111", TTL: 3600}, {Name: "@", Type: "TXT", Value: "key=sample", TTL: 3600}}}
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/zones/"+fdDom+"."):
			if f.zone == nil {
				w.WriteHeader(404)
				w.Write([]byte(`{"error":"zone not found"}`))
				return
			}
			json.NewEncoder(w).Encode(f.zone)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/zones"):
			var z powerdns.Zone
			if e := json.NewDecoder(r.Body).Decode(&z); e != nil || f.zone != nil || z.Name != fdDom+"." || len(z.Account) != 36 || len(z.RRsets) != 3 {
				t.Errorf("bad atomic PowerDNS create, marker=%q sets=%d", z.Account, len(z.RRsets))
				w.WriteHeader(400)
				return
			}
			var a []powerdns.Record
			for _, n := range z.Nameservers {
				a = append(a, powerdns.Record{Content: n})
			}
			z.RRsets = append(z.RRsets, powerdns.RRset{Name: z.Name, Type: "SOA", TTL: 3600, Records: []powerdns.Record{{Content: "ns1.example.net. hostmaster.example.net. 1 60 60 600 60"}}}, powerdns.RRset{Name: z.Name, Type: "NS", TTL: 3600, Records: a})
			f.zone = &z
			f.fixtureMarker = z.Account
			f.zoneCreates++
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(z)
		default:
			t.Errorf("unexpected PowerDNS request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	old := upstreamRequest
	upstreamRequest = func(c context.Context, ep, method, auth, typ string, q url.Values, body []byte) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		return f.request(c, ep, method, auth, typ, q, body)
	}
	t.Cleanup(func() { server.Close(); upstreamRequest = old })
	return server.URL, func() (int, int) { mu.Lock(); defer mu.Unlock(); return f.createCalls, f.setCalls }
}

func TestFreeDNSBadSiteDefaultsDoNotReachCheckout(t *testing.T) {
	f := fdFixtureSetup(t)
	f.cfg.DNS = config.DNSConfig{DefaultNS1: "ns1.sample.kz.ci", DefaultNS2: "ns2.example.net"}
	_, err := PrepareRegistrar(f.db, f.cfg, f.domain.RootDomain, 42, "sample", &models.RegistrarInput{Digest: f.p.Manifest.BackendDigest, Fields: json.RawMessage(`{"apex_ipv4":"1.1.1.1"}`)}, "ORDER-1")
	if !errors.Is(err, ErrNS) || f.createCalls != 0 || f.setCalls != 0 {
		t.Fatalf("invalid site defaults accepted: %v", err)
	}
}
