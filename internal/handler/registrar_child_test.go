package handler

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"opendomain/internal/models"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

func TestPortalRegistrarChildConflictNoImportOrForeignWrite(t *testing.T) {
	r, db, cfg := pluginTest(t)
	if e := db.AutoMigrate(&models.DNSRecord{}); e != nil {
		t.Fatal(e)
	}
	bytes, e := os.ReadFile("../../plugins/wasmplugin/examples/backend-adapter/registrar.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	p, e := wasmplugin.ParsePackage(bytes)
	if e != nil {
		t.Fatal(e)
	}
	if e := plugins.BindBackend(db, p.Manifest, fmt.Sprintf("%x", sha256.Sum256(bytes))); e != nil {
		t.Fatal(e)
	}
	cfg.DNS.DefaultNS1 = "a.example.net"
	cfg.DNS.DefaultNS2 = "b.example.net"
	var disallowed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" || q.URL.Query().Get("rrsets") != "false" {
			disallowed.Add(1)
		}
		io.WriteString(w, `{"name":"alpha.example.net.","account":"foreign-private"}`)
	}))
	defer srv.Close()
	cfg.PowerDNS.APIURL = srv.URL
	u := createTestUser(t, db, "member@unit.test", true)
	root := &models.RootDomain{Provider: p.Manifest.ID, Domain: "example.net", Nameservers: `["old1.example.net","old2.example.net"]`, UseDefaultNameservers: true}
	if e = db.Create(root).Error; e != nil {
		t.Fatal(e)
	}
	dom := &models.Domain{UserID: u.ID, RootDomainID: root.ID, Subdomain: "alpha", FullDomain: "alpha.example.net", Status: "active", RegisteredAt: time.Now().UTC(), ExpiresAt: time.Now().Add(24 * time.Hour)}
	if e = db.Create(dom).Error; e != nil {
		t.Fatal(e)
	}
	dns := NewDNSHandler(db, cfg)
	domains := NewDomainHandler(db, cfg)
	r.POST("/sync/:domainId", withUser(u.ID), dns.SyncFromPowerDNS)
	r.GET("/zone/:id", withUser(u.ID), domains.GetDomainDNSSEC)
	r.DELETE("/zone/:id", withUser(u.ID), domains.DeleteDomain)
	for _, op := range [][2]string{{"POST", "/sync/"}, {"GET", "/zone/"}, {"DELETE", "/zone/"}} {
		c, b := doJSON(r, op[0], fmt.Sprintf("%s%d", op[1], dom.ID), nil)
		if c < 400 || strings.Contains(fmt.Sprint(b), "foreign-private") {
			t.Fatal(c, b)
		}
	}
	var n int64
	if e = db.Model(&models.DNSRecord{}).Count(&n).Error; e != nil || n != 0 || disallowed.Load() != 0 {
		t.Fatal(n, e, disallowed.Load())
	}
	var retained models.Domain
	if e = db.First(&retained, dom.ID).Error; e != nil || retained.ReconciliationCode() != models.DNSCleanupUnconfirmed || retained.DNSSynced {
		t.Fatal("cleanup evidence lost", e, retained)
	}
}
