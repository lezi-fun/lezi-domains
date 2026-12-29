package plugins_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"net"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"opendomain/internal/config"
	"opendomain/internal/handler"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Run with scripts/test_freedns_checkout.sh so the real registrar dispatches use
// durable independent connections and transactions against disposable PostgreSQL.
func TestFreeDNSPortalCheckoutPostgres(t *testing.T) {
	if os.Getenv("LEZI_FREEDNS_DISPOSABLE_PG") != "1" {
		t.Skip("use scripts/test_freedns_checkout.sh")
	}
	port, e := strconv.Atoi(os.Getenv("PGPORT"))
	if e != nil || port <= 0 || os.Getenv("PGHOST") != "127.0.0.1" || os.Getenv("PGDATABASE") != "fd_fixture" || os.Getenv("PGUSER") != "fd_fixture" {
		t.Fatal("requires disposable loopback fixture")
	}
	db, e := gorm.Open(postgres.Open(fmt.Sprintf("host=127.0.0.1 port=%d user=fd_fixture dbname=fd_fixture sslmode=disable", port)), &gorm.Config{Logger: logger.Discard})
	if e != nil {
		t.Fatal(e)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { pool.Close() })
	api, calls := plugins.FreeDNSPortalFixtureForTest(t)
	cfg := &config.Config{PluginEncryptionKey: "synthetic-registration-test-encryption-key"}
	cfg.PowerDNS.APIURL = api
	cfg.PowerDNS.APIKey = "synthetic"
	cfg.DNS = config.DNSConfig{DefaultNS1: "ns1.example.net", DefaultNS2: "ns2.example.net", DefaultNS3: "ns3.example.net", DefaultNS4: "ns4.example.net"}
	b, e := os.ReadFile("wasmplugin/examples/backend-adapter/freedns.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	h := sha256.Sum256(b)
	digest := hex.EncodeToString(h[:])
	id, _, e := wasmstore.Install(db, b, digest)
	if e != nil {
		t.Fatal(e)
	}
	if e = plugins.Configure(db, cfg, id, plugins.Settings{APIKey: "registrar-only-key"}); e != nil {
		t.Fatal(e)
	}
	if e = plugins.SetEnabled(db, cfg, id, true); e != nil {
		t.Fatal(e)
	}
	u := models.User{Username: "portal-fixture", Email: "sample@example.net", PasswordHash: "unusable-synthetic", Status: "active", UserLevel: "normal", DomainQuota: 5, EmailVerified: true}
	root := models.RootDomain{Domain: "kz.ci", Provider: id, Nameservers: `["ns1.example.net","ns2.example.net","ns3.example.net","ns4.example.net"]`, UseDefaultNameservers: true, IsFree: true, IsActive: true, MinUserLevel: "normal", MinLength: 3, MaxLength: 63}
	if e = db.Create(&u).Error; e != nil {
		t.Fatal(e)
	}
	if e = db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_id", u.ID); c.Next() })
	domains := handler.NewDomainHandler(db, cfg)
	r.POST("/api/domains", domains.RegisterDomain)
	post := func(fields map[string]string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"root_domain_id": root.ID, "subdomain": "sample", "registrar": map[string]any{"digest": digest, "fields": fields}})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/domains", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)
		return rec
	}
	rec := post(map[string]string{"apex_txt": "alone"})
	if rec.Code != 400 {
		t.Fatalf("invalid checkout %d %s", rec.Code, rec.Body.String())
	}
	if creates, ns := calls(); creates != 0 || ns != 0 {
		t.Fatal("invalid order triggered write")
	}
	if os.Getenv("FEOK_FREEDNS_CHECKOUT_BROWSER") == "1" {
		next, err := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
		if err != nil || next.Scheme != "http" || next.User != nil || !net.ParseIP(next.Hostname()).IsLoopback() {
			t.Fatal("loopback Next preview required")
		}
		r.GET("/api/public/root-domains", domains.ListRootDomains)
		r.GET("/api/public/site-config", func(c *gin.Context) { c.JSON(200, gin.H{"site_name": "Fixture", "payment_configured": true}) })
		r.GET("/api/user/profile", func(c *gin.Context) {
			c.JSON(200, gin.H{"id": u.ID, "username": u.Username, "email_verified": true, "domain_quota": 5})
		})
		r.POST("/api/orders/calculate", handler.NewOrderHandler(db, cfg).CalculatePrice)
		r.GET("/api/domains", domains.ListMyDomains)
		proxy := httputil.NewSingleHostReverseProxy(next)
		r.NoRoute(func(c *gin.Context) {
			if strings.HasPrefix(c.Request.URL.Path, "/api/") {
				c.JSON(404, gin.H{})
				return
			}
			proxy.ServeHTTP(c.Writer, c.Request)
		})
		server := httptest.NewServer(r)
		defer server.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "node", "../web/scripts/smoke-freedns-record-checkout-live.cjs", server.URL, fmt.Sprint(root.ID), digest).CombinedOutput()
		if err != nil {
			t.Fatalf("browser checkout: %v\n%s", err, out)
		}
		t.Log(string(out))
	} else {
		rec = post(map[string]string{"apex_ipv4": "1.1.1.1", "apex_ipv6": "2606:4700:4700::1111", "apex_txt": "key=sample"})
		if rec.Code != 200 {
			t.Fatalf("valid checkout %d %s", rec.Code, rec.Body.String())
		}
	}
	var d models.Domain
	deadline := time.Now().Add(10 * time.Second)
	for {
		if e = db.Where("full_domain=? AND user_id=?", "sample.kz.ci", u.ID).First(&d).Error; e != nil {
			t.Fatal(e)
		}
		if d.DNSSynced {
			break
		}
		if time.Now().After(deadline) {
			var receipt plugins.FreeDNSReceipt
			db.Find(&receipt)
			t.Fatalf("DNS incomplete, receipt=%s/provisioned:%t dns=%v", receipt.Phase, receipt.Provisioned, d.DNSSyncError)
		}
		time.Sleep(35 * time.Millisecond)
	}
	if creates, ns := calls(); creates != 1 || ns != 1 {
		t.Fatal("not one create, one cutover", creates, ns)
	}
	var count int64
	if e = db.Model(&models.DNSRecord{}).Where("domain_id=? AND name='@' AND synced_to_powerdns=true", d.ID).Count(&count).Error; e != nil || count != 3 {
		t.Fatal("member record count", count, e)
	}
}
