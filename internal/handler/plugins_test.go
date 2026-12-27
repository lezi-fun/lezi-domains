package handler

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/plugins"
)

const sampleManifest = `{"schema_version":1,"name":"Demo","id":"demo","driver":"zerexa-v1","version":"1.0.0","description":"Example","suffixes":["demo.test"]}`

func pluginTest(t *testing.T) (*gin.Engine, *gorm.DB, *config.Config) {
	t.Helper()
	db := newTestDB(t)
	if err := db.AutoMigrate(&plugins.Record{}, &models.RootDomain{}, &models.Domain{}, &models.SystemSetting{}, &models.OAuthIdentity{}, &models.OAuthEmailChallenge{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]plugins.Record{{ID: "zerexa", Enabled: true}, {ID: "noxc", Enabled: true}}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("test", 12)
	cfg.Zerexa.APIKey = "env-zerexa"
	cfg.Noxc.APIKey = "env-noxc"
	h := NewDomainHandler(db, cfg)
	r := gin.New()
	admin := r.Group("/admin", func(c *gin.Context) { c.Set("is_admin", c.GetHeader("Test-Role") == "admin") }, middleware.AdminMiddleware())
	RegisterPluginRoutes(admin, db, cfg)
	admin.POST("/root-domains", h.CreateRootDomain)
	admin.GET("/root-domains", h.ListAllRootDomains)
	admin.POST("/root-domains/:id/dnssec/repair", h.RepairRootDomainDelegations)
	r.GET("/roots", h.ListRootDomains)
	r.GET("/search", h.SearchDomain)
	return r, db, cfg
}

func uploadPlugin(t *testing.T, r http.Handler, name, body string, want int) {
	t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	file, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/plugins", &b)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Test-Role", "admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("upload %s got %d, want %d: %s", name, w.Code, want, w.Body)
	}
}

func TestPluginUploadAndLifecycle(t *testing.T) {
	r, db, cfg := pluginTest(t)
	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		code, v := doJSON(r, method, path, body, "Test-Role", "admin")
		if code != want {
			t.Fatalf("%s %s got %d want %d: %v", method, path, code, want, v)
		}
		return v
	}
	for _, route := range [][2]string{{"GET", ""}, {"POST", ""}, {"PUT", "/demo/config"}, {"PUT", "/demo/enabled"}, {"DELETE", "/demo/config"}, {"DELETE", "/demo"}} {
		if status, _ := doJSON(r, route[0], "/admin/plugins"+route[1], nil); status != 403 {
			t.Fatalf("unprivileged route %v returned %d", route, status)
		}
	}
	uploadPlugin(t, r, "demo.js", sampleManifest, 400)
	uploadPlugin(t, r, "large.json", strings.Repeat(" ", plugins.MaxManifestSize+1), 413)
	for _, bad := range []string{
		sampleManifest + `{}`, strings.Replace(sampleManifest, "demo", "../tmp", 1),
		strings.Replace(sampleManifest, "zerexa-v1", "shell", 1),
		strings.Replace(sampleManifest, `"id":`, `"id":"other","id":`, 1),
		strings.Replace(sampleManifest, `"id":`, `"api_key":"hidden","id":`, 1),
		strings.Replace(sampleManifest, `"id":`, `"base_url":"https://example.org","id":`, 1),
		strings.Replace(sampleManifest, "demo.test", "*.example.org", 1),
	} {
		uploadPlugin(t, r, "bad.json", bad, 400)
	}
	uploadPlugin(t, r, "builtin.json", strings.Replace(sampleManifest, "demo", "zerexa", 1), 409)
	uploadPlugin(t, r, "demo.json", sampleManifest, 201)
	uploadPlugin(t, r, "demo.json", sampleManifest, 409)
	call("DELETE", "/admin/plugins/noxc", nil, 409)
	const path = "/admin/plugins/demo"
	call("PUT", path+"/enabled", gin.H{}, 400)
	call("PUT", path+"/enabled", gin.H{"enabled": true}, 400)
	settings := gin.H{"base_url": "https://api.example.org", "partner_id": "demo", "api_key": "saved-secret"}
	master := cfg.PluginEncryptionKey
	cfg.PluginEncryptionKey = ""
	call("PUT", path+"/config", settings, 400)
	cfg.PluginEncryptionKey = master
	call("PUT", path+"/config", settings, 204)
	var saved plugins.Record
	if err := db.Where("id = ?", "demo").Take(&saved).Error; err != nil || saved.Enabled || saved.EncryptedKey == "" || strings.Contains(saved.EncryptedKey, "saved-secret") {
		t.Fatal("credential storage or initial activation")
	}
	settings["api_key"] = ""
	call("PUT", path+"/config", settings, 204)
	settings["base_url"] = "https://other.example.org"
	call("PUT", path+"/config", settings, 400)
	result := call("GET", "/admin/plugins", nil, 200)
	raw, _ := json.Marshal(result)
	for _, secret := range []string{"env-zerexa", "env-noxc", "saved-secret", master, saved.EncryptedKey} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("credential returned by list")
		}
	}
	call("PUT", path+"/enabled", gin.H{"enabled": true}, 204)
	call("DELETE", path, nil, 409)
	body := gin.H{"provider": "demo", "domain": "invalid.test", "use_default_nameservers": true, "is_active": true, "is_free": false, "price_per_year": 19}
	call("POST", "/admin/root-domains", body, 400)
	body["domain"] = "demo.test"
	call("POST", "/admin/root-domains", body, 201)
	roots := call("GET", "/roots", nil, 200)["root_domains"].([]any)
	if len(roots) != 1 || roots[0].(map[string]any)["provider_name"] != "Demo" || roots[0].(map[string]any)["is_free"] != false {
		t.Fatalf("public roots %v", roots)
	}
	var rd models.RootDomain
	if err := db.Where("domain = ?", "demo.test").Take(&rd).Error; err != nil {
		t.Fatal(err)
	}
	inbound := NewPartnerAPIHandler(db, cfg, NewDomainHandler(db, cfg))
	if list, err := inbound.activeRoots(); err != nil || len(list) != 0 {
		t.Fatal("external suffix exposed by inbound API")
	}
	if _, err := inbound.resolveRoot(rd.Domain); err == nil {
		t.Fatal("external root selected by inbound API")
	}
	call("PUT", path+"/enabled", gin.H{"enabled": false}, 204)
	if len(call("GET", "/roots", nil, 200)["root_domains"].([]any)) != 0 {
		t.Fatal("paused suffix visible")
	}
	call("GET", "/search?subdomain=example&root_domain_id=1", nil, 503)
	call("POST", "/admin/root-domains/1/dnssec/repair", nil, 400)
	visible := call("GET", "/admin/root-domains", nil, 200)["root_domains"].([]any)
	if len(visible) != 1 || visible[0].(map[string]any)["provider_paused"] != true {
		t.Fatal("paused suffix missing from admin root management")
	}
	call("DELETE", path, nil, 409)
	if err := db.Delete(&rd).Error; err != nil {
		t.Fatal(err)
	}
	call("DELETE", path, nil, 204)
	call("PUT", path+"/enabled", gin.H{"enabled": true}, 404)
}

func TestPluginKeyIsolationAndRecovery(t *testing.T) {
	_, db, cfg := pluginTest(t)
	s := plugins.Settings{BaseURL: "https://example.org", APIKey: "replacement"}
	for _, base := range []string{"http://example.org", "https://127.0.0.1", "https://[::1]", "https://user:pass@example.org", "https://example.org/path", "https://example.org:8900", "https://example.org?test=1"} {
		bad := s
		bad.BaseURL = base
		if err := plugins.Configure(db, cfg, "noxc", bad); err != plugins.ErrEndpoint {
			t.Fatalf("origin %q: %v", base, err)
		}
	}
	if err := plugins.Configure(db, cfg, "noxc", s); err != nil {
		t.Fatal(err)
	}
	p, err := plugins.Get(db, cfg, "noxc")
	if err != nil || !p.Enabled || p.Source != "database" {
		t.Fatal("database override was not applied")
	}
	cfg.PluginEncryptionKey = strings.Repeat("wrong", 8)
	p, err = plugins.Get(db, cfg, "noxc")
	if err != nil || p.Configured || p.Enabled || p.Source != "locked" {
		t.Fatal("decryption error must not silently use another key")
	}
	if err := plugins.Restore(db, cfg, "noxc"); err != nil {
		t.Fatal(err)
	}
	p, err = plugins.Get(db, cfg, "noxc")
	if err != nil || !p.Enabled || p.Source != "environment" || p.BaseURL != "https://nic.299282.xyz" {
		t.Fatal("environment restore failed")
	}
}

func TestPluginPauseDoesNotStrandDomains(t *testing.T) {
	_, db, cfg := pluginTest(t)
	owner := createTestUser(t, db, "owner@example.org", true)
	calls := make(chan string, 5)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.URL.Path
		if r.Method == "POST" {
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["email"] != owner.Email || r.Header.Get("Authorization") != "Bearer env-zerexa" {
				t.Error("wrong owner or wrong provider key")
			}
		}
		w.Write([]byte(`{"success":true,"available":true}`))
	}))
	defer upstream.Close()
	cfg.Zerexa.BaseURL = upstream.URL
	root := &models.RootDomain{Provider: "zerexa", Domain: "fj.kg"}
	domain := &models.Domain{FullDomain: "demo.fj.kg", RootDomain: root, UserID: owner.ID}
	if ok, err := plugins.Check(t.Context(), db, cfg, root, "demo", true); err != nil || !ok {
		t.Fatal(err)
	}
	if err := plugins.SetEnabled(db, cfg, "zerexa", false); err != nil {
		t.Fatal(err)
	}
	if _, err := plugins.Check(t.Context(), db, cfg, root, "demo", false); err != plugins.ErrDisabled {
		t.Fatal("search not blocked")
	}
	if err := plugins.Register(db, cfg, root, owner.ID, "demo", true); err != plugins.ErrDisabled {
		t.Fatal("new registration not blocked")
	}
	if err := plugins.Register(db, cfg, root, owner.ID, "demo", false); err != nil {
		t.Fatal(err)
	}
	if err := plugins.UpdateNameservers(db, cfg, domain, []string{"ns1.example.org", "ns2.example.org"}); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Delete(db, cfg, domain, true); err != nil {
		t.Fatal(err)
	}
	want := []string{"/api/check-subdomain", "/api/lezidomains/register", "/api/lezidomains/update", "/api/lezidomains/delete"}
	if len(calls) != len(want) {
		t.Fatalf("upstream call count %d", len(calls))
	}
	for _, path := range want {
		if got := <-calls; got != path {
			t.Fatalf("got %s want %s", got, path)
		}
	}
	p, err := plugins.Get(db, cfg, "noxc")
	if err != nil || !p.Enabled {
		t.Fatal("another plugin was paused")
	}
}
