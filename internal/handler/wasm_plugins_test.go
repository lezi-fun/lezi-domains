package handler

import (
	"bytes"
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

func TestWasmPluginLifecycleAndOwnedDNS(t *testing.T) {
	db := newTestDB(t)
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("operatortest", 4)
	if err := db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.PersonalRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}, &models.RootDomain{}, &models.Domain{}, &models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	one := createTestUser(t, db, "alice@example.test", true)
	two := createTestUser(t, db, "bob@example.test", true)
	root := models.RootDomain{Domain: "site.test", Provider: "local"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{RootDomainID: root.ID, FullDomain: "demo.site.test", Subdomain: "demo", UserID: one.ID, Status: "active"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	var providerCalls, delegationCalls atomic.Int32
	var rejectChildCleanup atomic.Bool
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		switch r.Method {
		case "GET":
			fmt.Fprint(w, `{"name":"site.test.","api_rectify":true}`)
		case "PATCH":
			var x struct {
				RRSets []struct{ Type, ChangeType string }
			}
			if err := json.NewDecoder(r.Body).Decode(&x); err != nil {
				t.Error(err)
			}
			for _, rr := range x.RRSets {
				if rr.Type == "NS" && rr.ChangeType == "REPLACE" {
					delegationCalls.Add(1)
				}
			}
			w.WriteHeader(204)
		case "DELETE":
			if delegationCalls.Load() == 0 {
				t.Error("cleaned child before confirming delegation")
			}
			if rejectChildCleanup.Load() {
				http.Error(w, "fixture child rejected", http.StatusBadGateway)
				return
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected provider request %s", r.Method)
			w.WriteHeader(400)
		}
	}))
	defer fake.Close()
	cfg.PowerDNS.APIURL = fake.URL
	r := gin.New()
	auth := func(c *gin.Context) {
		switch c.GetHeader("Test-Role") {
		case "operator":
			c.Set("user_id", uint(77))
			c.Set("is_admin", true)
		case "alice":
			c.Set("user_id", one.ID)
			c.Set("is_admin", false)
		case "bob":
			c.Set("user_id", two.ID)
			c.Set("is_admin", false)
		default:
			c.AbortWithStatus(401)
			return
		}
	}
	admin := r.Group("/api/admin", auth, middleware.AdminMiddleware())
	RegisterAdminWasmRoutes(admin, db, cfg)
	member := r.Group("/api", auth)
	RegisterUserWasmRoutes(member.Group("/user"), db, cfg)
	member.PUT("/domains/:id/nameservers", NewDomainHandler(db, cfg).ModifyNameservers)
	api := "/api/admin/wasm-plugins"
	mine := "/api/user/wasm-plugins"
	id := "/zone-policy"
	preview := fmt.Sprintf("%s%s/domains/%d/nameservers", mine, id, d.ID)
	apply := fmt.Sprintf("/api/domains/%d/nameservers", d.ID)
	call := func(role, method, path string, body any, want int) map[string]any {
		t.Helper()
		code, v := doJSON(r, method, path, body, "Test-Role", role)
		if code != want {
			t.Fatalf("%s %s %s: want %d got %d: %v", role, method, path, want, code, v)
		}
		return v
	}
	postFile := func(role, name string, raw []byte, want int) map[string]any {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		f, err := m.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(raw); err != nil {
			t.Fatal(err)
		}
		if err = m.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", api, &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.Header.Set("Test-Role", role)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("upload: want %d got %d: %s", want, w.Code, w.Body.String())
		}
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return body
	}
	archive, err := os.ReadFile(filepath.Join("..", "..", "plugins", "wasmplugin", "examples", "zone-policy", "dist", "zone-policy.ldplugin"))
	if err != nil {
		t.Fatal(err)
	}
	postFile("", "demo.ldplugin", archive, 401)
	postFile("alice", "demo.ldplugin", archive, 403)
	postFile("operator", "old.json", archive, 400)
	postFile("operator", "broken.ldplugin", []byte("not a package"), 400)
	installed := postFile("operator", "fixture.ldplugin", archive, 201)
	if installed["id"] != "zone-policy" || len(installed["digest"].(string)) != 64 {
		t.Fatal(installed)
	}
	postFile("operator", "fixture.ldplugin", archive, 409)
	if v := call("operator", "GET", api, nil, 200)["plugins"].([]any)[0].(map[string]any); v["enabled"] != false || v["user_enabled"] != false || v["configured"] != false {
		t.Fatal(v)
	}
	if a := call("alice", "GET", mine, nil, 200)["plugins"].([]any); len(a) != 0 {
		t.Fatal(a)
	}
	blue := gin.H{"config": gin.H{"pool": "blue"}}
	green := gin.H{"config": gin.H{"pool": "green"}}
	payload := gin.H{"domain": d.FullDomain}
	call("alice", "PUT", api+id+"/state", gin.H{"enabled": true}, 403)
	call("alice", "PUT", mine+id+"/config", blue, 404)
	call("operator", "PUT", api+id+"/state", gin.H{"user_enabled": true}, 204)
	call("operator", "PUT", api+id+"/config", gin.H{"config": gin.H{"pool": "not-an-option"}}, 400)
	call("operator", "PUT", api+id+"/config", green, 204)
	call("operator", "POST", api+id+"/resolve", payload, 404)
	operator := call("operator", "POST", api+id+"/test", payload, 200)["nameservers"]
	call("operator", "PUT", api+id+"/state", gin.H{"enabled": true}, 204)
	if v := call("operator", "POST", api+id+"/resolve", payload, 200)["nameservers"]; fmt.Sprint(v) != fmt.Sprint(operator) {
		t.Fatal("admin mismatch")
	}
	call("alice", "GET", preview, nil, 404)
	call("alice", "GET", preview+"?scope=admin", nil, 400)
	call("alice", "PUT", mine+id+"/config", blue, 204)
	call("bob", "PUT", mine+id+"/config", green, 204)
	res := call("alice", "GET", preview, nil, 200)
	aliceNS := res["nameservers"]
	if fmt.Sprint(aliceNS) == fmt.Sprint(operator) {
		t.Fatal("guest did not distinguish admin and personal settings")
	}
	call("bob", "GET", preview, nil, 404)
	v := call("alice", "GET", mine, nil, 200)["plugins"].([]any)[0].(map[string]any)
	for _, key := range []string{"admin_schema", "bundle", "config", "encrypted_config", "admin_config"} {
		if _, ok := v[key]; ok {
			t.Fatal("private list metadata", key)
		}
	}
	if v["configured"] != true || v["enabled"] != true || v["user_enabled"] != true {
		t.Fatal(v)
	}
	if providerCalls.Load() != 0 {
		t.Fatal("installation, config or preview had side effects")
	}
	returned := gin.H{"nameservers": aliceNS, "wasm_user_plugin_id": "zone-policy"}
	call("bob", "PUT", apply, returned, 403)
	call("alice", "PUT", apply, gin.H{"nameservers": aliceNS, "wasm_user_plugin_id": "zone-policy", "user_plugin_id": "native"}, 400)
	call("alice", "PUT", apply, gin.H{"nameservers": aliceNS, "wasm_user_plugin_id": "zone-policy", "use_default_nameservers": true}, 400)
	call("alice", "PUT", apply, gin.H{"nameservers": operator, "wasm_plugin_id": "zone-policy"}, 400)
	call("alice", "PUT", mine+id+"/config", green, 204)
	call("alice", "PUT", apply, returned, 409)
	if providerCalls.Load() != 0 {
		t.Fatal("unapproved guest result reached provider")
	}
	call("alice", "PUT", mine+id+"/config", blue, 204)
	call("operator", "PUT", api+id+"/state", gin.H{"user_enabled": false}, 204)
	call("alice", "PUT", apply, returned, 404)
	call("alice", "GET", preview, nil, 404)
	call("operator", "PUT", api+id+"/state", gin.H{"user_enabled": true}, 204)
	call("alice", "PUT", apply, returned, 200)
	if delegationCalls.Load() != 1 {
		t.Fatalf("unique confirmed operation %d", delegationCalls.Load())
	}
	var read models.Domain
	if err := db.First(&read, d.ID).Error; err != nil || read.UseDefaultNameservers || read.Nameservers == "" {
		t.Fatal("confirmed NS not persisted", err)
	}
	// Exercise the real guest and native reconciliation together: a current
	// preview can be confirmed even when the parent succeeds but child cleanup
	// fails. Never report full success or roll the acknowledged delegation back.
	call("alice", "PUT", mine+id+"/config", green, 204)
	newNS := call("alice", "GET", preview, nil, 200)["nameservers"]
	call("alice", "PUT", apply, returned, 409)
	if delegationCalls.Load() != 1 || fmt.Sprint(newNS) == fmt.Sprint(aliceNS) {
		t.Fatal("stale preview changed the parent or guest result did not change")
	}
	rejectChildCleanup.Store(true)
	partial := call("alice", "PUT", apply, gin.H{"nameservers": newNS, "wasm_user_plugin_id": "zone-policy"}, 502)
	encodedNS, _ := json.Marshal(newNS)
	read = models.Domain{}
	if err := db.First(&read, d.ID).Error; err != nil || partial["code"] != models.DNSChildSyncPending ||
		read.Nameservers != string(encodedNS) || read.DNSSynced || read.ReconciliationCode() != models.DNSChildSyncPending || delegationCalls.Load() != 2 {
		t.Fatalf("partial effect not preserved: result=%v delegationCalls=%d error=%v", partial, delegationCalls.Load(), err)
	}
	rejectChildCleanup.Store(false)
	if err := db.Model(&d).Update("status", "suspended").Error; err != nil {
		t.Fatal(err)
	}
	call("alice", "GET", preview, nil, 404)
	call("alice", "PUT", apply, returned, 403)
	if err := db.Model(&d).Update("status", "active").Error; err != nil {
		t.Fatal(err)
	}
	var a, b wasmstore.PersonalRecord
	if err := db.Where("user_id = ?", one.ID).Take(&a).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("user_id = ?", two.ID).Take(&b).Error; err != nil {
		t.Fatal(err)
	}
	if a.EncryptedConfig == "" || strings.Contains(a.EncryptedConfig, "\"pool\"") {
		t.Fatal("not stored opaquely")
	}
	if err := db.Model(&a).Update("encrypted_config", b.EncryptedConfig).Error; err != nil {
		t.Fatal(err)
	}
	call("alice", "GET", preview, nil, 400)
	call("alice", "PUT", mine+id+"/config", blue, 204)
	var p wasmstore.PackageRecord
	if err := db.First(&p).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&p).Update("digest", strings.Repeat("0", 64)).Error; err != nil {
		t.Fatal(err)
	}
	call("alice", "GET", preview, nil, 400)
	if err := db.Model(&p).Update("digest", installed["digest"]).Error; err != nil {
		t.Fatal(err)
	}
	call("operator", "DELETE", api+id, nil, 409)
	call("operator", "PUT", api+id+"/state", gin.H{"user_enabled": false, "enabled": false}, 204)
	call("operator", "DELETE", api+id, nil, 409)
	call("alice", "DELETE", mine+id+"/config", nil, 204)
	call("operator", "DELETE", api+id, nil, 409)
	call("bob", "DELETE", mine+id+"/config", nil, 204)
	call("operator", "DELETE", api+id, nil, 204)
	if res := call("operator", "GET", api, nil, 200)["plugins"].([]any); len(res) != 0 {
		t.Fatal(res)
	}
	if delegationCalls.Load() != 2 {
		t.Fatal("teardown changed DNS")
	}
}
