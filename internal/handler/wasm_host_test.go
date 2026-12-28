package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
)

func TestHostedWasmApprovalConsentAndOwnedStorage(t *testing.T) {
	db := newTestDB(t)
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("host-fixture-key", 3)
	if err := db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.PersonalRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}, &models.RootDomain{}, &models.Domain{}, &models.ExternalDomain{}); err != nil {
		t.Fatal(err)
	}
	a := createTestUser(t, db, "host-alice@example.test", true)
	b := createTestUser(t, db, "host-bob@example.test", true)
	admin := createTestUser(t, db, "host-admin@example.test", true)
	admin2 := createTestUser(t, db, "host-admin-two@example.test", true)
	root := models.RootDomain{Domain: "site.test", Provider: "local"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{FullDomain: "owned.site.test", Subdomain: "owned", RootDomainID: root.ID, UserID: a.ID, Status: "active"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	z := models.ExternalDomain{UserID: a.ID, Name: "example.net", State: "ready", Marker: "do-not-expose-token", ImportPlan: "[]"}
	if err := db.Create(&z).Error; err != nil {
		t.Fatal(err)
	}
	pending := models.ExternalDomain{UserID: a.ID, Name: "pending.net", State: "preparing", Marker: "hidden", ImportPlan: "[]"}
	if err := db.Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	auth := func(c *gin.Context) {
		switch c.GetHeader("Test-Role") {
		case "alice":
			c.Set("user_id", a.ID)
			c.Set("is_admin", false)
		case "bob":
			c.Set("user_id", b.ID)
			c.Set("is_admin", false)
		case "admin":
			c.Set("user_id", admin.ID)
			c.Set("is_admin", true)
		case "admin2":
			c.Set("user_id", admin2.ID)
			c.Set("is_admin", true)
		default:
			c.AbortWithStatus(401)
			return
		}
	}
	adminPath, userPath := "/api/admin/wasm-plugins", "/api/user/wasm-plugins"
	RegisterAdminWasmRoutes(r.Group("/api/admin", auth, middleware.AdminMiddleware()), db, cfg)
	RegisterUserWasmRoutes(r.Group("/api/user", auth), db, cfg)
	call := func(role, method, path string, body any, want int) map[string]any {
		t.Helper()
		status, out := doJSON(r, method, path, body, "Test-Role", role)
		if status != want {
			t.Fatalf("%s %s %s: want %d got %d: %v", role, method, path, want, status, out)
		}
		return out
	}
	archive, err := os.ReadFile(filepath.Join("..", "..", "plugins", "wasmplugin", "examples", "workspace-check", "dist", "workspace-check.ldplugin"))
	if err != nil {
		t.Fatal(err)
	}
	install := func() map[string]any {
		t.Helper()
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		f, e := m.CreateFormFile("file", "fixture.ldplugin")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(archive); e != nil {
			t.Fatal(e)
		}
		if e = m.WriteField("import_action", "confirm-review"); e != nil {
			t.Fatal(e)
		}
		if e = m.WriteField("review_digest", fmt.Sprintf("%x", sha256.Sum256(archive))); e != nil {
			t.Fatal(e)
		}
		if e = m.Close(); e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest("POST", adminPath, &body)
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.Header.Set("Test-Role", "admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 201 {
			t.Fatalf("install: %d %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Body.String())
		}
		return out
	}
	installed := install()
	if installed["id"] != "workspace-check" {
		t.Fatal(installed)
	}
	hash := installed["digest"].(string)
	p := "/workspace-check"
	run := gin.H{"digest": hash}
	config := gin.H{"config": gin.H{}}
	grant := func(scope string, yes bool) gin.H { return gin.H{"scope": scope, "approved": yes, "digest": hash} }
	consent := func(yes bool) gin.H { return gin.H{"consented": yes, "digest": hash} }
	values := func(want int64) {
		t.Helper()
		var n int64
		if err := db.Model(&wasmstore.HostValue{}).Count(&n).Error; err != nil || n != want {
			t.Fatalf("host storage %d want %d: %v", n, want, err)
		}
	}
	message := func(role, path string, body any, want string) {
		t.Helper()
		res := call(role, "POST", path+"/run", body, 200)
		if !strings.Contains(fmt.Sprint(res["message"]), want) {
			t.Fatal(res)
		}
		if len(res) != 1 {
			t.Fatal("host internals escaped", res)
		}
	}
	view := func(role, path string) map[string]any {
		return call(role, "GET", path, nil, 200)["plugins"].([]any)[0].(map[string]any)
	}
	if len(call("alice", "GET", userPath, nil, 200)["plugins"].([]any)) != 0 {
		t.Fatal("hidden package visible")
	}
	call("alice", "PUT", userPath+p+"/host-consent", consent(false), 404)
	call("alice", "POST", userPath+p+"/run", run, 404)
	call("alice", "PUT", adminPath+p+"/host-grants", grant("user", true), 403)
	call("admin", "PUT", adminPath+p+"/config", config, 204)
	call("admin", "PUT", adminPath+p+"/state", gin.H{"enabled": true, "user_enabled": true}, 204)
	call("alice", "PUT", userPath+p+"/config", config, 204)
	call("bob", "PUT", userPath+p+"/config", config, 204)
	call("admin", "POST", adminPath+p+"/run", run, 403)
	call("alice", "POST", userPath+p+"/run", run, 403)
	call("alice", "PUT", userPath+p+"/host-consent", consent(true), 403)
	values(0)
	call("admin", "PUT", adminPath+p+"/host-grants", gin.H{"scope": "admin", "approved": true, "digest": strings.Repeat("0", 64)}, 409)
	call("admin", "PUT", adminPath+p+"/host-grants", grant("admin", true), 204)
	if v := view("admin", adminPath); v["host_admin_granted"] != true || v["host_user_granted"] == true {
		t.Fatal(v)
	}
	message("admin", adminPath+p, run, "First check")
	message("admin", adminPath+p, run, "previous private marker")
	message("admin2", adminPath+p, run, "First check")
	values(2)
	// An administrator's global role does not grant other members' zone access.
	owned := gin.H{"digest": hash, "domain_kind": "registered", "domain_id": d.ID}
	ext := gin.H{"digest": hash, "domain_kind": "external", "domain_id": z.ID}
	call("admin", "POST", adminPath+p+"/run", owned, 404)
	call("admin", "PUT", adminPath+p+"/host-grants", grant("user", true), 204)
	call("alice", "POST", userPath+p+"/run", run, 403)
	call("alice", "PUT", userPath+p+"/host-consent", consent(true), 204)
	if v := view("alice", userPath); v["host_user_granted"] != true || v["host_consented"] != true || v["host_admin_granted"] == true {
		t.Fatal(v)
	}
	call("bob", "POST", userPath+p+"/run", run, 403)
	call("bob", "PUT", userPath+p+"/host-consent", consent(true), 204)
	call("bob", "POST", userPath+p+"/run", owned, 404)
	call("bob", "POST", userPath+p+"/run", ext, 404)
	call("alice", "POST", userPath+p+"/run", gin.H{"digest": hash, "domain_kind": "external", "domain_id": pending.ID}, 404)
	call("alice", "POST", userPath+p+"/run", gin.H{"digest": hash, "domain_kind": "registered"}, 400)
	call("alice", "POST", userPath+p+"/run", gin.H{"digest": hash, "domain_id": d.ID}, 400)
	call("alice", "POST", userPath+p+"/run", gin.H{"digest": strings.Repeat("f", 64)}, 409)
	call("alice", "POST", userPath+p+"/run", gin.H{"digest": hash, "scope": "admin"}, 400)
	values(2)
	message("alice", userPath+p, run, "First check")
	message("bob", userPath+p, run, "First check")
	message("alice", userPath+p, owned, "Selected domain verified")
	message("alice", userPath+p, ext, "Selected domain verified")
	values(4)
	var stored []wasmstore.HostValue
	if err := db.Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	for _, v := range stored {
		if v.Digest != hash || v.Key != "visited" || v.Ciphertext == "yes" || v.Ciphertext == "" {
			t.Fatal("plaintext or invalid store")
		}
	}
	// A task cannot be applied through the existing DNS selector.
	call("alice", "GET", fmt.Sprintf("%s%s/domains/%d/nameservers", userPath, p, d.ID), nil, 400)
	if err := db.Model(&d).Update("status", "suspended").Error; err != nil {
		t.Fatal(err)
	}
	call("alice", "POST", userPath+p+"/run", owned, 404)
	if err := db.Model(&d).Update("status", "active").Error; err != nil {
		t.Fatal(err)
	}
	// Revoking a site scope removes every user's consent. Reapproval never
	// silently restores it. Retain private values until explicit config removal.
	call("admin", "PUT", adminPath+p+"/host-grants", grant("user", false), 204)
	call("alice", "POST", userPath+p+"/run", run, 403)
	call("admin", "PUT", adminPath+p+"/host-grants", grant("user", true), 204)
	if v := view("alice", userPath); v["host_consented"] == true {
		t.Fatal(v)
	}
	call("alice", "POST", userPath+p+"/run", run, 403)
	call("alice", "PUT", userPath+p+"/host-consent", consent(true), 204)
	message("alice", userPath+p, run, "previous private marker")
	call("alice", "PUT", userPath+p+"/host-consent", consent(false), 204)
	call("alice", "POST", userPath+p+"/run", run, 403)
	values(4)
	call("alice", "DELETE", userPath+p+"/config", nil, 204)
	values(3)
	call("bob", "DELETE", userPath+p+"/config", nil, 204)
	values(2)
	call("admin", "PUT", adminPath+p+"/state", gin.H{"enabled": false, "user_enabled": false}, 204)
	call("admin", "DELETE", adminPath+p, nil, 204)
	values(0)
	// Reinstall the exact same bytes still starts from no grants/consent.
	install()
	if v := view("admin", adminPath); v["host_admin_granted"] == true || v["host_user_granted"] == true || v["enabled"] == true || v["user_enabled"] == true {
		t.Fatal(v)
	}
}

// Reproducible adversarial packages are compiled from the ABI assembler in
// plugins/wasmplugin/host_test.go, not mocked host or guest handlers.
func TestHostedWasmConfirmedDNSAndRollback(t *testing.T) {
	db := newTestDB(t)
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("host-regression", 3)
	if err := db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.PersonalRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}, &models.RootDomain{}, &models.Domain{}, &models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	owner := createTestUser(t, db, "host-dns-owner@example.test", true)
	operator := createTestUser(t, db, "host-dns-admin@example.test", true)
	root := models.RootDomain{Domain: "site.test", Provider: "local"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{FullDomain: "owned.site.test", Subdomain: "owned", RootDomainID: root.ID, UserID: owner.ID, Status: "active"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	var dnsCalls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dnsCalls.Add(1)
		switch r.Method {
		case "GET":
			fmt.Fprint(w, `{"name":"site.test.","api_rectify":true}`)
		case "PATCH", "DELETE":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected provider request %s", r.Method)
			w.WriteHeader(400)
		}
	}))
	defer provider.Close()
	cfg.PowerDNS.APIURL = provider.URL
	router := gin.New()
	auth := func(c *gin.Context) {
		if c.GetHeader("Test-Role") == "admin" {
			c.Set("user_id", operator.ID)
			c.Set("is_admin", true)
		} else {
			c.Set("user_id", owner.ID)
			c.Set("is_admin", false)
		}
	}
	a, u := "/api/admin/wasm-plugins", "/api/user/wasm-plugins"
	RegisterAdminWasmRoutes(router.Group("/api/admin", auth, middleware.AdminMiddleware()), db, cfg)
	RegisterUserWasmRoutes(router.Group("/api/user", auth), db, cfg)
	router.PUT("/api/domains/:id/nameservers", auth, NewDomainHandler(db, cfg).ModifyNameservers)
	call := func(role, method, path string, body any, want int) map[string]any {
		t.Helper()
		status, out := doJSON(router, method, path, body, "Test-Role", role)
		if status != want {
			t.Fatalf("%s %s %s want %d got %d: %v", role, method, path, want, status, out)
		}
		return out
	}
	install := func(id string) string {
		t.Helper()
		raw, e := os.ReadFile(filepath.Join("..", "..", "plugins", "wasmplugin", "testdata", "host", id+".ldplugin"))
		if e != nil {
			t.Fatal(e)
		}
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		f, e := m.CreateFormFile("file", id+".ldplugin")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(raw); e != nil {
			t.Fatal(e)
		}
		if e = m.WriteField("import_action", "confirm-review"); e != nil {
			t.Fatal(e)
		}
		if e = m.WriteField("review_digest", fmt.Sprintf("%x", sha256.Sum256(raw))); e != nil {
			t.Fatal(e)
		}
		if e = m.Close(); e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest("POST", a, &body)
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.Header.Set("Test-Role", "admin")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != 201 {
			t.Fatalf("%s upload %d: %s", id, w.Code, w.Body.String())
		}
		var v map[string]any
		if json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Body.String())
		}
		hash := v["digest"].(string)
		call("admin", "PUT", a+"/"+id+"/state", gin.H{"user_enabled": true}, 204)
		call("member", "PUT", u+"/"+id+"/config", gin.H{"config": gin.H{}}, 204)
		call("admin", "PUT", a+"/"+id+"/host-grants", gin.H{"scope": "user", "digest": hash, "approved": true}, 204)
		call("member", "PUT", u+"/"+id+"/host-consent", gin.H{"digest": hash, "consented": true}, 204)
		return hash
	}
	hash := install("qa-dns-read")
	install("qa-reject-write")
	failedHash := install("qa-task-rollback")
	preview := fmt.Sprintf("%s/qa-dns-read/domains/%d/nameservers", u, d.ID)
	proposed := call("member", "GET", preview, nil, 200)["nameservers"]
	if fmt.Sprint(proposed) != "[ns1.example.net ns2.example.net]" {
		t.Fatal(proposed)
	}
	call("member", "GET", fmt.Sprintf("%s/qa-reject-write/domains/%d/nameservers", u, d.ID), nil, 422)
	call("member", "POST", u+"/qa-task-rollback/run", gin.H{"digest": failedHash}, 422)
	var n int64
	if err := db.Model(&wasmstore.HostValue{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("failed guest or preview wrote storage", n, err)
	}
	if dnsCalls.Load() != 0 {
		t.Fatal("preview/task changed DNS")
	}
	payload := gin.H{"nameservers": proposed, "wasm_user_plugin_id": "qa-dns-read"}
	apply := fmt.Sprintf("/api/domains/%d/nameservers", d.ID)
	call("admin", "PUT", a+"/qa-dns-read/host-grants", gin.H{"scope": "user", "digest": hash, "approved": false}, 204)
	call("member", "PUT", apply, payload, 403)
	if dnsCalls.Load() != 0 {
		t.Fatal("revoked guest reached parent")
	}
	call("admin", "PUT", a+"/qa-dns-read/host-grants", gin.H{"scope": "user", "digest": hash, "approved": true}, 204)
	call("member", "PUT", apply, payload, 403)
	call("member", "PUT", u+"/qa-dns-read/host-consent", gin.H{"digest": hash, "consented": true}, 204)
	call("member", "PUT", apply, payload, 200)
	if dnsCalls.Load() == 0 {
		t.Fatal("approved DNS not applied")
	}
	var read models.Domain
	if err := db.First(&read, d.ID).Error; err != nil || read.Nameservers != "[\"ns1.example.net\",\"ns2.example.net\"]" {
		t.Fatal("wrong confirmed NS", read.Nameservers, err)
	}
	if err := db.Model(&wasmstore.HostValue{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("recheck wrote storage", n, err)
	}
}
