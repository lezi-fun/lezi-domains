package handler

// Optional release smoke: the production Next app, a real Go HTTP server and
// wazero, a temporary SQLite DB and only a loopback fake PowerDNS server.
// See web/scripts/smoke-wasm-live.cjs. Never feed this fixture production URLs.
import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
)

func TestWasmPluginBrowserE2E(t *testing.T) {
	if os.Getenv("FEOK_WASM_BROWSER_E2E") != "1" {
		t.Skip("set FEOK_WASM_BROWSER_E2E=1 to run with local Next and Playwright")
	}
	parsed, err := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || !net.ParseIP(parsed.Hostname()).IsLoopback() {
		t.Fatal("FEOK_PREVIEW_ORIGIN must be a loopback HTTP origin")
	}
	db := newTestDB(t)
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("fixture-", 6)
	if err := db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.PersonalRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}, &models.RootDomain{}, &models.Domain{}, &models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	alice := createTestUser(t, db, "ui@example.test", true)
	root := models.RootDomain{Domain: "site.test", Provider: "local"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{RootDomainID: root.ID, FullDomain: "demo.site.test", Subdomain: "demo", UserID: alice.ID, Status: "active", UseDefaultNameservers: true}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	var changes, reads atomic.Int32
	pdns := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		switch r.Method {
		case http.MethodGet:
			fmt.Fprint(w, `{"name":"site.test.","api_rectify":true}`)
		case http.MethodPatch:
			var v struct {
				RRSets []struct{ Type, ChangeType string }
			}
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Error(err)
			}
			for _, rr := range v.RRSets {
				if rr.Type == "NS" && rr.ChangeType == "REPLACE" {
					changes.Add(1)
				}
			}
			w.WriteHeader(204)
		case http.MethodDelete:
			if changes.Load() != 1 {
				t.Error("child cleanup before delegation")
			}
			w.WriteHeader(204)
		default:
			w.WriteHeader(400)
			t.Errorf("unexpected fake-provider operation: %s", r.Method)
		}
	}))
	defer pdns.Close()
	cfg.PowerDNS.APIURL = pdns.URL
	router := gin.New()
	auth := func(c *gin.Context) {
		role, _ := c.Cookie("e2e-role")
		switch role {
		case "operator":
			c.Set("user_id", uint(777))
			c.Set("is_admin", true)
		case "alice":
			c.Set("user_id", alice.ID)
			c.Set("is_admin", false)
		default:
			c.AbortWithStatus(401)
			return
		}
	}
	RegisterAdminWasmRoutes(router.Group("/api/admin", auth, middleware.AdminMiddleware()), db, cfg)
	member := router.Group("/api", auth)
	RegisterUserWasmRoutes(member.Group("/user"), db, cfg)
	member.PUT("/domains/:id/nameservers", NewDomainHandler(db, cfg).ModifyNameservers)
	router.GET("/fixture-count", func(c *gin.Context) { c.JSON(200, gin.H{"calls": reads.Load(), "writes": changes.Load()}) })
	rp := httputil.NewSingleHostReverseProxy(parsed)
	// Serve real Next assets and pages on the same origin as the real Go
	// endpoints, preserving the browser's multipart body and cookie handling.
	router.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			if c.Request.Method == http.MethodGet {
				c.JSON(200, gin.H{})
				return
			}
			c.AbortWithStatus(404)
			return
		}
		rp.ServeHTTP(c.Writer, c.Request)
	})
	router.GET("/api/public/site-config", func(c *gin.Context) { c.JSON(200, gin.H{"site_name": "Test"}) })
	member.GET("/user/profile", func(c *gin.Context) {
		c.JSON(200, gin.H{"id": c.GetUint("user_id"), "is_admin": c.GetBool("is_admin"), "username": "fixture", "email_verified": true})
	})
	empty := func(c *gin.Context) { c.JSON(200, gin.H{"plugins": []any{}, "examples": []any{}, "can_encrypt": true}) }
	member.GET("/admin/plugins", empty)
	member.GET("/user/plugins", empty)
	member.GET("/domains", func(c *gin.Context) {
		c.JSON(200, gin.H{"domains": []gin.H{{"id": d.ID, "full_domain": d.FullDomain, "status": "active"}}})
	})
	backend := httptest.NewServer(router)
	defer backend.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	script, err := filepath.Abs("../../web/scripts/smoke-wasm-live.cjs")
	if err != nil {
		t.Fatal(err)
	}
	sample, err := filepath.Abs("../../plugins/wasmplugin/examples/zone-policy/dist/zone-policy.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", script, backend.URL, strconv.FormatUint(uint64(d.ID), 10), sample)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser failed: %v\n%s", err, out)
	} else {
		t.Log(string(out))
	}
	var persisted models.Domain
	if err := db.First(&persisted, d.ID).Error; err != nil {
		t.Fatal(err)
	}
	if changes.Load() != 1 || persisted.UseDefaultNameservers || persisted.Nameservers == "" {
		t.Fatalf("expected one verified delegation, got %d: %s", changes.Load(), persisted.Nameservers)
	}
}
