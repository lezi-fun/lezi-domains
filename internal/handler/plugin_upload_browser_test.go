package handler

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

// A real, working TinyGo guest plus a legal custom section (like a debug build).
// This checks transport and on-disk size, not increased guest memory privileges.
func largeGuest(t *testing.T) (map[string][]byte, []byte) {
	t.Helper()
	path := "../../plugins/wasmplugin/examples/zone-policy/dist/zone-policy.ldplugin"
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files := map[string][]byte{}
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		files[f.Name] = b
	}
	payload := append([]byte{5, 'd', 'e', 'b', 'u', 'g'}, make([]byte, 11<<20)...)
	raw := append(append([]byte{}, files["plugin.wasm"]...), 0)
	raw = binary.AppendUvarint(raw, uint64(len(payload)))
	raw = append(raw, payload...)
	return files, raw
}

// Build and start the Next server with default FEOK_API_ORIGIN (or the exact
// loopback address below). No external site, live user or DNS provider is used.
func TestPluginUploadBrowserE2E(t *testing.T) {
	if os.Getenv("FEOK_UPLOAD_BROWSER_E2E") != "1" {
		t.Skip("requires a production loopback Next server")
	}
	origin, err := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
	if err != nil || origin.Scheme != "http" || !net.ParseIP(origin.Hostname()).IsLoopback() {
		t.Fatal("loopback Next required")
	}
	apiAddr := os.Getenv("FEOK_UPLOAD_FIXTURE_ADDR")
	if apiAddr == "" {
		apiAddr = "127.0.0.1:18000"
	}
	host, _, err := net.SplitHostPort(apiAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		t.Fatal("loopback API required")
	}
	listener, err := net.Listen("tcp", apiAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	db := newTestDB(t)
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("synthetic", 6)
	if err = db.AutoMigrate(&plugins.Record{}, &plugins.UserConfig{}, &models.SystemSetting{}, &models.Domain{}, &models.RootDomain{}, &wasmstore.PackageRecord{}, &wasmstore.PersonalRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}); err != nil {
		t.Fatal(err)
	}
	user := createTestUser(t, db, "icon-test@example.test", true)
	for _, m := range plugins.Examples() {
		if err = plugins.Install(db, m); err != nil {
			t.Fatal(err)
		}
	}
	ns := plugins.Settings{Options: plugins.Options{Nameservers: []string{"a.example.net", "b.example.net"}}}
	oauth := plugins.Settings{ClientSecret: "fixture-key", Options: plugins.Options{ClientID: "fixture-client", AuthorizeURL: "https://id.example.org/start", TokenURL: "https://id.example.org/token", UserInfoURL: "https://id.example.org/profile"}}
	for id, s := range map[string]plugins.Settings{"team-ns": ns, "team-login": oauth} {
		if err = plugins.Configure(db, cfg, id, s); err != nil {
			t.Fatal(err)
		}
		if err = plugins.SetEnabled(db, cfg, id, true); err != nil {
			t.Fatal(err)
		}
	}
	if err = plugins.AllowUsers(db, cfg, "team-ns", true); err != nil {
		t.Fatal(err)
	}
	if err = plugins.SavePersonal(db, cfg, user.ID, "team-ns", ns); err != nil {
		t.Fatal(err)
	}
	seed, err := os.ReadFile("../../plugins/wasmplugin/examples/workspace-check/dist/workspace-check.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	_, marker, err := wasmstore.Install(db, seed, fmt.Sprintf("%x", sha256.Sum256(seed)))
	if err != nil {
		t.Fatal(err)
	}
	token := fmt.Sprint("local-upload-fixture-", time.Now().UnixNano())
	r := gin.New()
	auth := func(c *gin.Context) {
		switch c.GetHeader("Authorization") {
		case "Bearer " + token:
			c.Set("is_admin", true)
		case "Bearer " + token + "-member":
			c.Set("is_admin", false)
		default:
			c.AbortWithStatus(401)
			return
		}
		c.Set("user_id", user.ID)
	}
	admin := r.Group("/api/admin", auth, middleware.AdminMiddleware())
	RegisterPluginRoutes(admin, db, cfg)
	RegisterAdminWasmRoutes(admin, db, cfg)
	member := r.Group("/api/user", auth)
	RegisterUserPluginRoutes(member, db, cfg)
	RegisterUserWasmRoutes(member, db, cfg)
	r.GET("/api/public/site-config", NewSettingHandler(db, cfg).GetPublicSiteConfig)
	member.GET("/profile", func(c *gin.Context) {
		c.JSON(200, gin.H{"id": user.ID, "is_admin": c.GetBool("is_admin"), "username": "fixture", "email_verified": true})
	})
	r.GET("/api/domains", auth, func(c *gin.Context) {
		c.JSON(200, gin.H{"domains": []gin.H{{"id": 3, "full_domain": "demo.site.test", "root_domain": gin.H{"domain": "site.test"}, "status": "active", "use_default_nameservers": true, "nameservers": "[]"}}})
	})
	r.NoRoute(func(c *gin.Context) {
		if c.Request.Method == "GET" {
			c.JSON(200, gin.H{})
			return
		}
		c.Status(404)
	})
	// Simulate loss after the actual Go handler commits. Browser network
	// interception cannot reliably replay multipart file bytes.
	var fault atomic.Int32
	admin.PUT("/test-upload-mode", func(c *gin.Context) {
		var input struct {
			Mode string `json:"mode"`
		}
		if c.ShouldBindJSON(&input) != nil {
			c.AbortWithStatus(400)
			return
		}
		switch input.Mode {
		case "future-review":
			fault.Store(1)
		case "lose-committed-reply":
			fault.Store(2)
		default:
			c.AbortWithStatus(400)
			return
		}
		c.Status(204)
	})
	withFaults := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mode := fault.Load()
		if mode != 0 && req.URL.Path == "/api/admin/wasm-plugins" && req.Header.Get("Authorization") == "Bearer "+token {
			if mode == 3 && req.Method == "GET" && fault.CompareAndSwap(3, 0) {
				w.WriteHeader(503)
				return
			}
			if req.Method == "POST" {
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				w.Header().Set("Content-Type", "application/json")
				if mode == 1 && rec.Code == 428 && fault.CompareAndSwap(1, 0) {
					var v struct {
						Code   string                 `json:"code"`
						Review wasmstore.ImportReview `json:"review"`
					}
					if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.Review.Manifest.Backend == nil {
						t.Error("malformed real review")
						w.WriteHeader(500)
						return
					}
					v.Review.Manifest.Backend.Protocol = "future-v9"
					w.WriteHeader(428)
					json.NewEncoder(w).Encode(v)
					return
				}
				if mode == 2 && rec.Code == 201 && fault.CompareAndSwap(2, 3) {
					w.WriteHeader(502)
					fmt.Fprint(w, `{"error":"fixture lost committed reply"}`)
					return
				}
				w.WriteHeader(rec.Code)
				w.Write(rec.Body.Bytes())
				return
			}
		}
		r.ServeHTTP(w, req)
	})
	srv := &http.Server{Handler: withFaults, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	go srv.Serve(listener)
	defer srv.Close()
	files, large := largeGuest(t)
	tmp := t.TempDir()
	write := func(name string, b []byte) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(tmp, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	review, reviewFiles := importFixture(t, "review-browser")
	write("review.ldplugin", review)
	for _, name := range []string{"plugin.wasm", "manifest.json", "config.schema.json", "user-config.schema.json"} {
		write("risk-"+name, reviewFiles[name])
	}
	// Use a native file path rather than serializing a 16 MiB+1 JS Buffer
	// over the Playwright protocol just to exercise the client size gate.
	tooLarge, err := os.Create(filepath.Join(tmp, "too-big.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	if err = tooLarge.Truncate(int64(wasmplugin.MaxWASMSize) + 1); err != nil {
		t.Fatal(err)
	}
	if err = tooLarge.Close(); err != nil {
		t.Fatal(err)
	}
	write("big-module.wasm", large)
	archive, err := wasmplugin.PackRaw(large, files["manifest.json"], files["config.schema.json"], files["user-config.schema.json"])
	if err != nil {
		t.Fatal(err)
	}
	write("large.ldplugin", archive)
	for _, name := range []string{"plugin.wasm", "config.schema.json", "user-config.schema.json"} {
		write(name, files[name])
	}
	var m map[string]any
	if err = json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	m["id"] = "advanced"
	m["name"] = "Advanced NS"
	mraw, _ := json.Marshal(m)
	write("manifest.json", mraw)
	script, _ := filepath.Abs("../../web/scripts/smoke-plugin-upload-live.cjs")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", script, origin.String(), tmp, token, marker)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v: %s", e, out)
	} else {
		t.Log(string(out))
	}
}
