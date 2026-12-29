//go:build integration_fixture

package handler

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"opendomain/internal/config"
	"opendomain/internal/models"
	wire "opendomain/internal/paymentwire"
	"opendomain/internal/wasmstore"
	"opendomain/pkg/powerdns"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func localPaidFDNSAuthority(t *testing.T) (string, string, int) {
	t.Helper()
	bin, mod, schema := os.Getenv("TEST_PDNS_BINARY"), os.Getenv("TEST_PDNS_MODULE_DIR"), os.Getenv("TEST_PDNS_SQLITE_SCHEMA")
	if bin == "" || mod == "" || schema == "" {
		t.Fatal("disposable PowerDNS binary/module/schema required")
	}
	tmp := t.TempDir()
	db := filepath.Join(tmp, "dns.sqlite")
	if out, e := exec.Command("python3", "-c", "import sqlite3,sys; db=sqlite3.connect(sys.argv[1]); db.executescript(open(sys.argv[2]).read()); db.close()", db, schema).CombinedOutput(); e != nil {
		t.Fatalf("authority schema %v %s", e, out)
	}
	port := func() int {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	api, dns := port(), port()
	var secret [24]byte
	rand.Read(secret[:])
	key := hex.EncodeToString(secret[:])
	conf := fmt.Sprintf("launch=gsqlite3\ngsqlite3-database=%s\ngsqlite3-dnssec=yes\nmodule-dir=%s\nsocket-dir=%s\nlocal-address=127.0.0.1\nlocal-port=%d\nwebserver=yes\nwebserver-address=127.0.0.1\nwebserver-port=%d\napi=yes\napi-key=%s\nonly-notify=127.0.0.1/32\nsecurity-poll-suffix=\n", db, mod, tmp, dns, api, key)
	if e := os.WriteFile(filepath.Join(tmp, "pdns.conf"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(bin, "--control-console=yes", "--config-dir="+tmp, "--guardian=no", "--daemon=no", "--disable-syslog=yes")
	stdin, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	log, e := os.Create(filepath.Join(tmp, "authority.log"))
	if e != nil {
		t.Fatal(e)
	}
	cmd.Stdout = log
	cmd.Stderr = log
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		stdin.Close()
		cmd.Process.Kill()
		cmd.Wait()
		log.Close()
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(tmp, "authority.log"))
			t.Log(string(b))
		}
	})
	origin := fmt.Sprintf("http://127.0.0.1:%d", api)
	c := powerdns.NewClient(origin, key)
	for i := 0; i < 100; i++ {
		if c.Ping(t.Context()) == nil {
			return origin, key, dns
		}
		time.Sleep(60 * time.Millisecond)
	}
	t.Fatal("authority did not start")
	return "", "", 0
}

func TestPaidFreeDNSFullLifecycle(t *testing.T) {
	if os.Getenv("LEZI_PAID_FREEDNS_FIXTURE") != "1" {
		t.Skip("run disposable migration script")
	}
	if os.Getenv("PGHOST") != "127.0.0.1" || os.Getenv("PGUSER") != "fixture" || os.Getenv("PGDATABASE") != "postgres" {
		t.Fatal("isolated PG fixture only")
	}
	db, e := gorm.Open(postgres.Open("sslmode=disable"), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	pool, _ := db.DB()
	defer pool.Close()
	var marker string
	if e = db.Raw("select username from users where username='paid-fixture-marker'").Scan(&marker).Error; e != nil || marker != "paid-fixture-marker" {
		t.Fatal("isolated migration fixture marker", e)
	}
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("isolated-fixture", 3)
	cfg.FrontendURL = "https://portal.example.test"
	cfg.DNS = config.DNSConfig{DefaultNS1: "ns1.example.test", DefaultNS2: "ns2.example.test", DefaultNS3: "ns3.example.test", DefaultNS4: "ns4.example.test"}
	api, key, dns := localPaidFDNSAuthority(t)
	cfg.PowerDNS.APIURL = api
	cfg.PowerDNS.APIKey = key
	pdns := powerdns.NewClient(api, key)
	ns := cfg.DNS.DefaultNameservers()
	const dom = "paidbuyer.kz.ci"
	const stamp = "2026-02-03 04:05:06"
	chosen := []wasmplugin.FreeDNSRecord{{Name: "@", Type: "A", Value: "1.1.1.1", TTL: 3600}, {Name: "@", Type: "AAAA", Value: "2606:4700:4700::1111", TTL: 3600}, {Name: "@", Type: "TXT", Value: "key=sample", TTL: 3600}}
	const regKey = "fixture-only-registrar"
	merchantKey := strings.Repeat("fixture-payment-key#", 3)
	install := func(name string) (string, string) {
		raw, e := os.ReadFile("../../plugins/wasmplugin/examples/backend-adapter/" + name + ".ldplugin")
		if e != nil {
			t.Fatal(e)
		}
		_, _, e = wasmstore.Install(db, raw)
		rev, ok := e.(*wasmstore.ImportReview)
		if !ok {
			t.Fatal("review required", e)
		}
		id, digest, e := wasmstore.Install(db, raw, rev.Digest)
		if e != nil {
			t.Fatal(e)
		}
		return id, digest
	}
	fid, fdigest := install("freedns")
	pid, pdigest := install("payment")
	if e = plugins.Configure(db, cfg, fid, plugins.Settings{APIKey: regKey}); e != nil {
		t.Fatal(e)
	}
	if e = plugins.SetEnabled(db, cfg, fid, true); e != nil {
		t.Fatal(e)
	}
	price := 2.0
	root := models.RootDomain{Domain: "kz.ci", Provider: fid, Nameservers: `["old.example.test","old2.example.test"]`, PricePerYear: &price}
	if e = db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	if e = db.Model(&root).UpdateColumn("is_free", false).Error; e != nil {
		t.Fatal(e)
	}
	buyer := createTestUser(t, db, "combined-buyer@example.test", true)
	var mu sync.Mutex
	var creates, verifies, registrations, delegations int
	paid, exists := false, false
	confirmedNS := []string{}
	var original wire.Message
	payment := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		action := strings.TrimPrefix(r.URL.Path, "/v1/")
		var env wire.Envelope
		var m wire.Message
		raw, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "" || bytes.Contains(raw, []byte(merchantKey)) || wire.Decode(raw, &env) != nil || !env.Verify(merchantKey, action+".request") || env.Read(&m) != nil || m.Amount != 25 || m.Currency != "CNY" || m.Merchant != "cash-fixture" {
			http.Error(w, "invalid payment proof", 400)
			return
		}
		m.Transaction = "txn-combined"
		m.Status = "pending"
		switch action {
		case "create":
			creates++
			original = m
			m.Checkout = "https://api.example.net/checkout/" + m.Reference
		case "verify":
			verifies++
			if paid {
				m.Status = "paid"
			}
		default:
			http.Error(w, "unknown", 400)
			return
		}
		out, e := wire.Sign(merchantKey, action+".response", m)
		if e != nil {
			http.Error(w, "sign", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	defer payment.Close()
	free := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+regKey || r.URL.Path != "/api.php" {
			http.Error(w, "invalid registry scope", 403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		info := map[string]any{"name": dom, "zone": "kz.ci", "created_at": stamp, "status": "active", "delegated": len(confirmedNS) > 0, "nameservers": confirmedNS, "records": len(chosen)}
		emit := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.Method + " " + r.URL.Query().Get("action") {
		case "GET domain.nameservers":
			if r.URL.Query().Get("domain") != dom {
				http.Error(w, "bad domain", 400)
				return
			}
			if !exists {
				w.WriteHeader(404)
				emit(map[string]any{"ok": false, "error": "nohost"})
				return
			}
			emit(map[string]any{"ok": true, "domain": dom, "domain_info": info, "state": map[string]any{"delegated": len(confirmedNS) > 0, "nameservers": confirmedNS, "zone_allows_nameservers": true, "zone_dns_frozen": false}})
		case "POST domain.create":
			var req struct {
				Name    string
				Records []wasmplugin.FreeDNSRecord
			}
			if exists || !paid || json.NewDecoder(r.Body).Decode(&req) != nil || req.Name != dom || !slices.Equal(req.Records, chosen) {
				t.Error("unexpected register", req)
				http.Error(w, "invalid", 409)
				return
			}
			registrations++
			exists = true
			emit(map[string]any{"ok": true, "created": true, "domain_id": 97, "domain": info, "records": req.Records})
		case "GET records":
			emit(map[string]any{"ok": true, "domain": dom, "status": "active", "records": chosen})
		case "POST domain.nameservers":
			var req struct {
				Domain      string
				Nameservers []string
			}
			z, e := pdns.GetZone(dom)
			if !exists || e != nil || z.Account == "" || len(z.RRsets) < 5 || json.NewDecoder(r.Body).Decode(&req) != nil || req.Domain != dom || !slices.Equal(req.Nameservers, ns) {
				t.Error("unsafe delegation", e, req)
				http.Error(w, "unsafe", 409)
				return
			}
			for _, want := range chosen {
				value := want.Value
				if want.Type == "TXT" {
					value = strconv.Quote(value)
				}
				if !slices.ContainsFunc(z.RRsets, func(got powerdns.RRset) bool {
					return got.Name == dom+"." && got.Type == want.Type && got.TTL == want.TTL && len(got.Records) == 1 && got.Records[0].Content == value && !got.Records[0].Disabled
				}) {
					t.Error("authoritative record missing before delegation", want.Type)
					http.Error(w, "unsafe", 409)
					return
				}
			}
			delegations++
			confirmedNS = append([]string(nil), req.Nameservers...)
			emit(map[string]bool{"ok": true})
		default:
			http.Error(w, "unknown op", 400)
		}
	}))
	defer free.Close()
	transport := func(host string, s *httptest.Server) func(context.Context, string, string, string, string, url.Values, []byte) (json.RawMessage, error) {
		return func(c context.Context, endpoint, verb, auth, kind string, q url.Values, b []byte) (json.RawMessage, error) {
			u, e := url.Parse(endpoint)
			if e != nil || u.Scheme != "https" || u.Host != host {
				return nil, fmt.Errorf("unpinned fixture host")
			}
			r, e := http.NewRequestWithContext(c, verb, s.URL+u.Path+"?"+q.Encode(), bytes.NewReader(b))
			if e != nil {
				return nil, e
			}
			r.Header.Set("Content-Type", kind)
			if auth != "" {
				r.Header.Set("Authorization", auth)
			}
			reply, e := s.Client().Do(r)
			if e != nil {
				return nil, e
			}
			defer reply.Body.Close()
			raw, e := io.ReadAll(reply.Body)
			if e != nil {
				return nil, e
			}
			return json.Marshal(map[string]any{"status": reply.StatusCode, "body": json.RawMessage(raw)})
		}
	}
	old := *plugins.FixtureUpstreamTransport
	*plugins.FixtureUpstreamTransport = transport("dash.freedns.my", free)
	defer func() { *plugins.FixtureUpstreamTransport = old }()
	h := NewPaymentHandler(db, cfg)
	h.adapterTransport = transport("api.example.net", payment)
	g := gin.New()
	g.Use(withUser(buyer.ID))
	g.POST("/orders", NewOrderHandler(db, cfg).CreateOrder)
	g.POST("/methods", h.AdapterAdminSave)
	g.POST("/pay/:orderId", h.AdapterInitiate)
	g.GET("/pay/:orderId", h.AdapterMethods)
	g.POST("/callback/:id", h.AdapterCallback)
	code, body := doJSON(g, "POST", "/methods", gin.H{"plugin_id": pid, "digest": pdigest, "merchant": "cash-fixture", "title": "Fixture checkout", "rate_num": 25, "rate_den": 2, "currency": "CNY", "secret": merchantKey})
	if code != 201 {
		t.Fatal(code, body)
	}
	var m adapterMerchant
	if e = db.Where("plugin_id=?", pid).Take(&m).Error; e != nil {
		t.Fatal(e)
	}
	request := gin.H{"subdomain": "paidbuyer", "root_domain_id": root.ID, "years": 1, "registrar": gin.H{"digest": fdigest, "fields": gin.H{"apex_ipv4": "1.1.1.1", "apex_ipv6": "2606:4700:4700::1111", "apex_txt": "key=sample"}}}
	code, body = doJSON(g, "POST", "/orders", request)
	if code != 201 {
		t.Fatal(code, body)
	}
	var o models.Order
	if e = db.Where("full_domain=?", dom).Take(&o).Error; e != nil || o.RegistrarSnapshot == "" || strings.Contains(o.RegistrarSnapshot, "1.1.1.1") || o.InitialNameservers != "" {
		t.Fatal("checkout snapshot", e)
	}
	mu.Lock()
	if registrations != 0 || delegations != 0 {
		t.Fatal("premature provider mutation")
	}
	mu.Unlock()
	path := fmt.Sprintf("/pay/%d", o.ID)
	for i := 0; i < 2; i++ {
		code, body = doJSON(g, "POST", path, gin.H{"method_id": m.ID, "amount_minor": 25, "currency": "CNY"})
		if code != 200 {
			t.Fatal(code, body)
		}
	}
	mu.Lock()
	if creates != 1 || verifies != 0 || registrations != 0 || delegations != 0 {
		mu.Unlock()
		t.Fatal("start did more than freeze a single charge")
	}
	paid = true
	notice := original
	mu.Unlock()
	notice.Status = "paid"
	notice.Transaction = "txn-combined"
	fake, _ := wire.Sign(strings.Repeat("wrong-fixture-key#", 3), "callback", notice)
	badReq := httptest.NewRequest("POST", "/callback/"+pid, bytes.NewReader(fake))
	badReply := httptest.NewRecorder()
	g.ServeHTTP(badReply, badReq)
	if badReply.Code != 400 {
		t.Fatal("forged callback was not rejected", badReply.Code)
	}
	mu.Lock()
	if verifies != 0 || registrations != 0 || delegations != 0 {
		mu.Unlock()
		t.Fatal("forged callback changed payment or DNS")
	}
	mu.Unlock()
	callback, _ := wire.Sign(merchantKey, "callback", notice)
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest("POST", "/callback/"+pid, bytes.NewReader(callback))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 204 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var d models.Domain
	for i := 0; i < 120; i++ {
		db.Preload("RootDomain").Where("full_domain=?", dom).Find(&d)
		if d.ID != 0 && d.DNSSynced {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if d.ID == 0 || !d.DNSSynced {
		var a adapterAttempt
		db.Where("order_id=?", o.ID).Take(&a)
		t.Fatalf("not synced, domain %+v attempt %+v", d, a)
	}
	for _, q := range []struct {
		model  any
		filter string
		param  any
	}{{&models.Domain{}, "full_domain=?", dom}, {&models.Payment{}, "order_id=?", o.ID}, {&adapterReceipt{}, "order_id=?", o.ID}} {
		var n int64
		if e = db.Model(q.model).Where(q.filter, q.param).Count(&n).Error; e != nil || n != 1 {
			t.Fatal("duplicate/missing row", q.model, n, e)
		}
	}
	if e = db.Take(&o, o.ID).Error; e != nil || o.Status != "paid" || o.DomainID == nil || *o.DomainID != d.ID {
		t.Fatal("order state", e)
	}
	var receipt plugins.FreeDNSReceipt
	if e = db.Where("provider=? AND domain=?", fid, dom).Take(&receipt).Error; e != nil || !receipt.Provisioned || receipt.Phase != "ready" || receipt.SnapshotCipher != "" {
		t.Fatal("receipt", receipt, e)
	}
	var rows []models.DNSRecord
	if e = db.Where("domain_id=?", d.ID).Find(&rows).Error; e != nil || len(rows) != len(chosen) {
		t.Fatal("record rows", rows, e)
	}
	for _, r := range rows {
		if !r.SyncedToPowerDNS || !slices.ContainsFunc(chosen, func(c wasmplugin.FreeDNSRecord) bool {
			return c.Type == r.Type && c.Value == r.Content && c.TTL == r.TTL
		}) {
			t.Fatal("row mismatch", r)
		}
	}
	mu.Lock()
	if creates != 1 || verifies != 1 || registrations != 1 || delegations != 1 || !slices.Equal(ns, confirmedNS) {
		t.Fatalf("not exactly once: %d/%d/%d/%d", creates, verifies, registrations, delegations)
	}
	mu.Unlock()
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", strconv.Itoa(dns)))
	}}
	ips, e := resolver.LookupNetIP(t.Context(), "ip", dom+".")
	if e != nil {
		t.Fatal(e)
	}
	var addr []string
	for _, ip := range ips {
		addr = append(addr, ip.Unmap().String())
	}
	sort.Strings(addr)
	if !slices.Equal(addr, []string{"1.1.1.1", "2606:4700:4700::1111"}) {
		t.Fatal(addr)
	}
	txt, e := resolver.LookupTXT(t.Context(), dom+".")
	if e != nil || !slices.Equal(txt, []string{"key=sample"}) {
		t.Fatal(txt, e)
	}
	authorities, e := resolver.LookupNS(t.Context(), dom+".")
	if e != nil {
		t.Fatal(e)
	}
	var targets []string
	for _, x := range authorities {
		targets = append(targets, strings.TrimSuffix(x.Host, "."))
	}
	sort.Strings(targets)
	if !slices.Equal(targets, ns) {
		t.Fatal(targets)
	}
	code, body = doJSON(g, "GET", path, nil)
	if code != 200 || !strings.Contains(fmt.Sprint(body), "dns_synced:true") {
		t.Fatal("user status", code, body)
	}
	t.Log("PASS: real signed payment callback+independent WASM verify, one credit, one FreeDNS create, one delegation; PostgreSQL and real PowerDNS A/AAAA/TXT/4 NS authoritative listener agree")
}
