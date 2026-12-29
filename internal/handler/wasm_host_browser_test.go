package handler

// This optional browser smoke mounts the actual plugin HTTP routes and runtime
// behind a test-only loopback login shell. It never touches production DNS or
// any external host.
import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins/wasmplugin"
)

func TestWasmHostBrowserE2E(t *testing.T) {
	if os.Getenv("FEOK_HOST_BROWSER_E2E") != "1" {
		t.Skip("set FEOK_HOST_BROWSER_E2E=1 to run against local Next and Playwright")
	}
	parsed, err := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || !net.ParseIP(parsed.Hostname()).IsLoopback() {
		t.Fatal("FEOK_PREVIEW_ORIGIN must be a loopback HTTP origin")
	}
	db := newTestDB(t)
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("fixture-", 6)
	if err := db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.PersonalRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}, &models.RootDomain{}, &models.Domain{}, &models.ExternalDomain{}); err != nil {
		t.Fatal(err)
	}
	admin := createTestUser(t, db, "host-operator@example.test", true)
	member := createTestUser(t, db, "host-member@example.test", true)
	external := models.ExternalDomain{UserID: member.ID, Name: "owned.example.test", State: "ready", Marker: "fixture"}
	if err := db.Create(&external).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	auth := func(c *gin.Context) {
		role, _ := c.Cookie("e2e-role")
		switch role {
		case "operator":
			c.Set("user_id", admin.ID)
			c.Set("is_admin", true)
		case "member":
			c.Set("user_id", member.ID)
			c.Set("is_admin", false)
		default:
			c.AbortWithStatus(401)
		}
	}
	RegisterAdminWasmRoutes(router.Group("/api/admin", auth, middleware.AdminMiddleware()), db, cfg)
	authed := router.Group("/api", auth)
	RegisterUserWasmRoutes(authed.Group("/user"), db, cfg)
	router.GET("/api/public/site-config", func(c *gin.Context) { c.JSON(200, gin.H{"site_name": "Host Test"}) })
	authed.GET("/user/profile", func(c *gin.Context) {
		c.JSON(200, gin.H{"id": c.GetUint("user_id"), "is_admin": c.GetBool("is_admin"), "username": "fixture", "email_verified": true})
	})
	empty := func(c *gin.Context) { c.JSON(200, gin.H{"plugins": []any{}, "can_encrypt": true, "examples": []any{}}) }
	authed.GET("/admin/plugins", empty)
	authed.GET("/user/plugins", empty)
	authed.GET("/domains", func(c *gin.Context) { c.JSON(200, gin.H{"domains": []any{}}) })
	authed.GET("/external-domains", func(c *gin.Context) {
		zones := []models.ExternalDomain{}
		if c.GetUint("user_id") == member.ID {
			zones = append(zones, external)
		}
		c.JSON(200, gin.H{"domains": zones})
	})
	router.GET("/fixture-count", func(c *gin.Context) {
		var n int64
		if err := db.Model(&wasmstore.HostValue{}).Count(&n).Error; err != nil {
			c.AbortWithStatus(500)
			return
		}
		c.JSON(200, gin.H{"stored": n})
	})
	rp := httputil.NewSingleHostReverseProxy(parsed)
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
	backend := httptest.NewServer(router)
	defer backend.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	script, err := filepath.Abs("../../web/scripts/smoke-plugin-host-live.cjs")
	if err != nil {
		t.Fatal(err)
	}
	sample, err := filepath.Abs("../../plugins/wasmplugin/examples/workspace-check/dist/workspace-check.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	// Reuse the local-only workspace guest with separate site and member
	// schemas. No test credentials are sent to a provider.
	_, files := importFixture(t, "scoped-keys")
	var m map[string]any
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	m["name"], m["host_api"] = "Scoped Keys", "2.3.0"
	m["permissions"] = map[string]any{"network": []string{"api.example.com"}, "authorization": true, "secrets": true, "storage": true}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := wasmplugin.PackRaw(files["plugin.wasm"], manifest,
		[]byte(`{"type":"object","additionalProperties":false,"required":["site_token"],"properties":{"site_token":{"type":"string","writeOnly":true}}}`),
		[]byte(`{"type":"object","additionalProperties":false,"required":["member_token"],"properties":{"member_token":{"type":"string","writeOnly":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	authSample := filepath.Join(t.TempDir(), "scoped-keys.ldplugin")
	if err := os.WriteFile(authSample, archive, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(ctx, "node", script, backend.URL, sample, authSample).CombinedOutput(); err != nil {
		t.Fatalf("browser failed: %v\n%s", err, out)
	} else {
		t.Log(string(out))
	}
	var left int64
	if err := db.Model(&wasmstore.HostValue{}).Count(&left).Error; err != nil || left != 1 {
		t.Fatalf("only admin storage should remain, found %d: %v", left, err)
	}
}
