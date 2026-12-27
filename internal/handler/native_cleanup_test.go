package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"opendomain/internal/models"
)

func TestFailedRegistrarCleanupRetainsDomainAndRecords(t *testing.T) {
	r, db, cfg := pluginTest(t)
	if err := db.AutoMigrate(&models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	owner := createTestUser(t, db, "owner@unit.test", true)
	var pass atomic.Bool
	var ns, zoneDeletes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == "GET" && req.URL.Path == "/api/partner/v1/domains":
			fmt.Fprint(w, `{"success":true,"items":[{"fqdn":"demo.unit.test","id":7,"status":"approved"}]}`)
		case req.Method == "POST" && req.URL.Path == "/api/partner/v1/nameservers":
			ns.Add(1)
			if !pass.Load() {
				http.Error(w, "sensitive-marker", 503)
				return
			}
			fmt.Fprint(w, `{"success":true}`)
		case req.Method == "DELETE" && strings.Contains(req.URL.Path, "/zones/demo.unit.test."):
			zoneDeletes.Add(1)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", req.Method, req.URL)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg.Noxc.BaseURL = srv.URL
	cfg.PowerDNS.APIURL = srv.URL
	root := models.RootDomain{Domain: "unit.test", Provider: "noxc"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{UserID: owner.ID, RootDomainID: root.ID, Subdomain: "demo", FullDomain: "demo.unit.test", Status: "active"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	rec := models.DNSRecord{DomainID: d.ID, Name: "@", Type: "A", Content: "192.0.2.1", TTL: 60, IsActive: true}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatal(err)
	}
	h := NewDomainHandler(db, cfg)
	r.DELETE("/portal/:id", withUser(owner.ID), h.DeleteDomain)
	path := fmt.Sprintf("/portal/%d", d.ID)
	code, body := doJSON(r, "DELETE", path, nil)
	if code != 502 || body["code"] != models.DNSCleanupUnconfirmed || strings.Contains(fmt.Sprint(body), "sensitive-marker") {
		t.Fatalf("unexpected %d %+v", code, body)
	}
	var retained models.Domain
	if err := db.First(&retained, d.ID).Error; err != nil || retained.DNSSynced || retained.DNSSyncError == nil || *retained.DNSSyncError != models.DNSCleanupUnconfirmed {
		t.Fatalf("lost reconciliation marker: %+v %v", retained, err)
	}
	if err := db.First(&rec, rec.ID).Error; err != nil || zoneDeletes.Load() != 0 {
		t.Fatalf("destroyed evidence: %v", err)
	}
	if _, err := h.deleteDomainExclusive(d.ID, nil, false); !errors.Is(err, errDomainCleanupUnconfirmed) || ns.Load() != 1 {
		t.Fatalf("automatic release replayed: %v", err)
	}
	markDomainDNSSyncFailed(db, d.ID, errors.New("unrelated record failure"))
	// An ambiguous registrar release invalidates new delegation writes until
	// ownership is established. Neither the guard nor record failure erases it.
	r.PUT("/portal/:id/nameservers", withUser(owner.ID), h.ModifyNameservers)
	if code, body := doJSON(r, "PUT", path+"/nameservers", gin.H{"nameservers": []string{"a.other.test", "b.other.test"}}); code != 502 || body["code"] != models.DNSCleanupUnconfirmed || ns.Load() != 1 {
		t.Fatalf("touched ambiguous registration: %d %v", code, body)
	}
	pass.Store(true)
	if code, body = doJSON(r, "DELETE", path, nil); code != 200 || zoneDeletes.Load() != 1 || ns.Load() != 2 {
		t.Fatalf("explicit retry: %d %+v", code, body)
	}
	if err := db.First(&retained, d.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("wanted deleted: %v", err)
	}
}

func TestPluginNameserversDistinguishParentAndChild(t *testing.T) {
	r, db, cfg := pluginTest(t)
	if err := db.AutoMigrate(&models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	installExamples(t, r)
	owner := createTestUser(t, db, "owner@ns.test", true)
	var failParent, failChild, cancelChild atomic.Bool
	childStarted := make(chan struct{})
	failParent.Store(true)
	failChild.Store(true)
	var applied, childHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case "GET":
			fmt.Fprint(w, `{"name":"site.test.","api_rectify":true}`)
		case "PATCH":
			if failParent.Load() {
				http.Error(w, "sensitive-marker", 503)
				return
			}
			applied.Add(1)
			w.WriteHeader(204)
		case "DELETE":
			childHits.Add(1)
			if cancelChild.Load() {
				close(childStarted)
				<-req.Context().Done()
				return
			}
			if failChild.Load() {
				http.Error(w, "sensitive-marker", 503)
				return
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", req.Method, req.URL)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg.PowerDNS.APIURL = srv.URL
	root := models.RootDomain{Domain: "site.test", Provider: "local"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{UserID: owner.ID, RootDomainID: root.ID, Subdomain: "demo", FullDomain: "demo.site.test", Status: "active"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	ns := []string{"a.ns.test", "b.ns.test"}
	for _, tc := range []struct {
		url  string
		body gin.H
	}{{"config", gin.H{"nameservers": ns}}, {"enabled", gin.H{"enabled": true}}} {
		if code, body := doJSON(r, "PUT", "/admin/plugins/team-ns/"+tc.url, tc.body, "Test-Role", "admin"); code != 204 {
			t.Fatalf("setup %d %v", code, body)
		}
	}
	h := NewDomainHandler(db, cfg)
	r.PUT("/portal/:id/nameservers", withUser(owner.ID), h.ModifyNameservers)
	path := fmt.Sprintf("/portal/%d/nameservers", d.ID)
	put := func(want int, problem string) {
		t.Helper()
		code, body := doJSON(r, "PUT", path, gin.H{"plugin_id": "team-ns", "nameservers": ns})
		if code != want || (problem != "" && body["code"] != problem) || strings.Contains(fmt.Sprint(body), "sensitive-marker") {
			t.Fatalf("got %d %v", code, body)
		}
	}
	read := func() models.Domain {
		t.Helper()
		var got models.Domain
		if err := db.First(&got, d.ID).Error; err != nil {
			t.Fatal(err)
		}
		return got
	}
	put(502, models.DNSDelegationUnconfirmed)
	if got := read(); !got.UseDefaultNameservers || got.Nameservers != "" || got.DNSSyncError == nil || *got.DNSSyncError != models.DNSDelegationUnconfirmed || childHits.Load() != 0 {
		t.Fatalf("premature update: %+v", got)
	}
	failParent.Store(false)
	put(502, models.DNSChildSyncPending)
	if err := recomputeDomainDNSSync(db, d.ID, false); err != nil {
		t.Fatal(err)
	} // unrelated successful RR sync
	if got := read(); got.UseDefaultNameservers || got.Nameservers != `["a.ns.test","b.ns.test"]` || got.DNSSynced || got.DNSSyncError == nil || *got.DNSSyncError != models.DNSChildSyncPending || applied.Load() < 1 || childHits.Load() != 1 {
		t.Fatalf("lost partial result: %+v", got)
	}
	// The partner-facing endpoint must not turn that same partial result into
	// HTTP 200, leak provider responses, or hand the name to another partner.
	const pid = "fixture"
	if err := db.Model(&d).Update("partner_id", pid).Error; err != nil {
		t.Fatal(err)
	}
	partner := NewPartnerAPIHandler(db, cfg, h)
	pg := r.Group("/partner", func(c *gin.Context) {
		c.Set("partner_key", &models.PartnerAPIKey{PartnerID: pid})
		c.Set("partner_service_user", owner)
		c.Next()
	})
	pg.POST("/nameservers", partner.SetNameservers)
	pg.GET("/nameservers", partner.GetNameservers)
	code, body := doJSON(r, "POST", "/partner/nameservers", gin.H{"fqdn": d.FullDomain, "nameservers": ns})
	if code != 502 || body["code"] != models.DNSChildSyncPending || body["success"] != false || strings.Contains(fmt.Sprint(body), "sensitive-marker") {
		t.Fatalf("partner partial %d %v", code, body)
	}
	code, body = doJSON(r, "GET", "/partner/nameservers?fqdn="+d.FullDomain, nil)
	if code != 200 || body["dns_reconciliation"] != models.DNSChildSyncPending || body["delegated"] != true {
		t.Fatalf("partner readback %d %v", code, body)
	}
	// The client disconnects after the parent accepted the new NS, during
	// child cleanup. Losing the request must not roll back the local evidence.
	if err := db.Model(&d).Updates(map[string]any{"dns_sync_error": nil, "use_default_nameservers": true, "nameservers": ""}).Error; err != nil {
		t.Fatal(err)
	}
	cancelChild.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "PUT", path, strings.NewReader(`{"plugin_id":"team-ns","nameservers":["a.ns.test","b.ns.test"]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { r.ServeHTTP(rec, req); close(done) }()
	select {
	case <-childStarted:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("did not reach child cleanup")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("request cancellation did not interrupt the provider")
	}
	if got := read(); rec.Code != 502 || got.ReconciliationCode() != models.DNSChildSyncPending || got.UseDefaultNameservers || got.Nameservers != `["a.ns.test","b.ns.test"]` {
		t.Fatalf("lost outcome after disconnect: %d %+v", rec.Code, got)
	}
	cancelChild.Store(false)
	failChild.Store(false)
	put(200, "")
	if got := read(); got.DNSSyncError != nil || !got.DNSSynced {
		t.Fatalf("failed to reconcile: %+v", got)
	}
}

func TestReconciliationReadbackOnlyExposesStableCodes(t *testing.T) {
	r, db, _ := pluginTest(t)
	if err := db.AutoMigrate(&models.DomainScanSummary{}); err != nil {
		t.Fatal(err)
	}
	owner := createTestUser(t, db, "owner@read.test", true)
	root := models.RootDomain{Domain: "read.test", Provider: "local"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{UserID: owner.ID, RootDomainID: root.ID, Subdomain: "one", FullDomain: "one.read.test", Status: "active"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	r.GET("/user/domains", withUser(owner.ID), NewDomainHandler(db, testConfig()).ListMyDomains)
	for _, state := range []string{models.DNSChildSyncPending, models.DNSDelegationUnconfirmed, models.DNSCleanupUnconfirmed, "untrusted-runtime-message"} {
		if err := db.Model(&d).Update("dns_sync_error", state).Error; err != nil {
			t.Fatal(err)
		}
		code, body := doJSON(r, "GET", "/user/domains", nil)
		if code != 200 {
			t.Fatalf("%d %v", code, body)
		}
		row := body["domains"].([]any)[0].(map[string]any)
		if state == "untrusted-runtime-message" {
			if row["dns_reconciliation"] != nil || strings.Contains(fmt.Sprint(body), state) {
				t.Fatal("raw provider error exposed")
			}
		} else if row["dns_reconciliation"] != state {
			t.Fatalf("missing state %s", state)
		}
	}
}
