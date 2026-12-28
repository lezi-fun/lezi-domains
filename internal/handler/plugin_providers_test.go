package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"opendomain/internal/models"
	"opendomain/plugins"
)

func installExamples(t *testing.T, r http.Handler) {
	t.Helper()
	for _, m := range plugins.Examples() {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		uploadPlugin(t, r, m.ID+".json", string(b), 201)
	}
}

func TestPersonalPluginsAndOwnership(t *testing.T) {
	r, db, cfg := pluginTest(t)
	if err := db.AutoMigrate(&plugins.UserConfig{}, &models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	installExamples(t, r)
	one := createTestUser(t, db, "one@site.test", true)
	two := createTestUser(t, db, "two@site.test", true)
	user := r.Group("/user", func(c *gin.Context) {
		switch c.GetHeader("Test-Role") {
		case "one":
			c.Set("user_id", one.ID)
		case "two":
			c.Set("user_id", two.ID)
		}
	})
	RegisterUserPluginRoutes(user, db, cfg)
	var fail, applied atomic.Bool
	fail.Store(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		switch r.Method {
		case "GET":
			fmt.Fprint(w, `{"name":"site.test.","api_rectify":true}`)
		case "PATCH":
			var data struct {
				RRSets []struct {
					Name, Type, ChangeType string
					Records                []struct{ Content string }
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Error(err)
			}
			for _, rr := range data.RRSets {
				if rr.Type == "NS" && rr.Name == "demo.site.test." && rr.ChangeType == "REPLACE" && len(rr.Records) == 2 && rr.Records[0].Content == "a.ns.test." && rr.Records[1].Content == "b.ns.test." {
					applied.Store(true)
				}
			}
			w.WriteHeader(204)
		case "DELETE":
			if !applied.Load() {
				t.Error("removed child before delegating")
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
	}))
	defer upstream.Close()
	cfg.PowerDNS.APIURL = upstream.URL
	user.PUT("/domains/:id/nameservers", NewDomainHandler(db, cfg).ModifyNameservers)
	call := func(role, method, path string, body any, want int) string {
		t.Helper()
		code, v := doJSON(r, method, path, body, "Test-Role", role)
		if code != want {
			t.Fatalf("%s %s %s got %d want %d: %v", role, method, path, code, want, v)
		}
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), "private-key") || strings.Contains(string(b), "encrypted_key") {
			t.Fatalf("secret in %s", path)
		}
		return string(b)
	}
	const admin = "/admin/plugins/"
	const userAPI = "/user/plugins"
	allow := gin.H{"enabled": true}
	call("", "GET", userAPI, nil, 401)
	call("one", "PUT", admin+"cloudflare/users", allow, 403)
	call("admin", "PUT", admin+"team-login/users", allow, 400)
	call("admin", "PUT", admin+"edge-dns/users", allow, 400)
	call("admin", "PUT", admin+"dnspod/config", gin.H{"secret_id": "admin-id", "api_key": "admin-private-key"}, 204)
	call("admin", "PUT", admin+"dnspod/enabled", allow, 204)
	call("admin", "PUT", admin+"dnspod/users", allow, 204)
	call("admin", "PUT", admin+"team-ns/users", allow, 204)
	call("admin", "PUT", admin+"cloudflare/users", allow, 204)
	if list := call("one", "GET", userAPI, nil, 200); strings.Contains(list, "admin-id") || strings.Contains(list, `"configured":true`) || strings.Contains(list, "team-login") {
		t.Fatal("inherited site settings", list)
	}
	call("one", "PUT", userAPI+"/cloudflare/config", gin.H{"api_key": "a", "base_url": "https://other.site.test"}, 400)
	call("one", "PUT", userAPI+"/cloudflare/config", gin.H{"api_key": "a", "user_id": two.ID}, 400)
	call("one", "PUT", userAPI+"/team-login/config", gin.H{}, 404)
	for _, role := range []string{"one", "two"} {
		call(role, "PUT", userAPI+"/dnspod/config", gin.H{"secret_id": role + "-id", "api_key": role + "-private-key"}, 204)
	}
	call("one", "PUT", userAPI+"/dnspod/config", gin.H{"secret_id": "one-id"}, 204)
	call("one", "PUT", userAPI+"/dnspod/config", gin.H{"secret_id": "two-id"}, 400)
	if list := call("one", "GET", userAPI, nil, 200); !strings.Contains(list, "one-id") || strings.Contains(list, "two-id") {
		t.Fatal("mixed accounts", list)
	}
	if list := call("admin", "GET", "/admin/plugins", nil, 200); !strings.Contains(list, "admin-id") || strings.Contains(list, "one-id") {
		t.Fatal("mixed site and user", list)
	}
	var row plugins.UserConfig
	if err := db.Where("user_id = ? AND plugin_id = ?", one.ID, "dnspod").Take(&row).Error; err != nil || row.EncryptedKey == "" || strings.Contains(row.EncryptedKey, "private-key") {
		t.Fatal("unencrypted settings", err)
	}
	if err := db.Model(&plugins.UserConfig{}).Where("user_id = ? AND plugin_id = ?", two.ID, "dnspod").Updates(map[string]any{"encrypted_key": row.EncryptedKey, "options": row.Options}).Error; err != nil {
		t.Fatal(err)
	}
	if list := call("two", "GET", userAPI, nil, 200); !strings.Contains(list, `"source":"locked"`) {
		t.Fatal("copied credentials should be unusable")
	}
	root := models.RootDomain{Domain: "site.test", Provider: "local"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	d := models.Domain{RootDomainID: root.ID, FullDomain: "demo.site.test", Subdomain: "demo", UserID: one.ID, Status: "active"}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	preview := fmt.Sprintf("%s/team-ns/domains/%d/nameservers", userAPI, d.ID)
	update := fmt.Sprintf("/user/domains/%d/nameservers", d.ID)
	ns := gin.H{"nameservers": []string{"A.ns.test.", "b.ns.test"}}
	call("one", "PUT", userAPI+"/team-ns/config", gin.H{"nameservers": []string{"a.ns.test.", "A.ns.test"}}, 400)
	call("one", "PUT", userAPI+"/team-ns/config", ns, 204)
	if v := call("one", "GET", preview, nil, 200); !strings.Contains(v, `["a.ns.test","b.ns.test"]`) {
		t.Fatal(v)
	}
	call("two", "GET", preview, nil, 404)
	stale := gin.H{"user_plugin_id": "team-ns", "nameservers": []string{"c.ns.test", "b.ns.test"}}
	call("two", "PUT", update, stale, 403)
	call("one", "PUT", update, stale, 409)
	call("one", "PUT", update, gin.H{"user_plugin_id": "team-ns", "use_default_nameservers": true}, 400)
	call("admin", "PUT", admin+"team-ns/config", ns, 204)
	call("admin", "PUT", admin+"team-ns/enabled", allow, 204)
	call("one", "PUT", update, gin.H{"plugin_id": "team-ns"}, 409)
	confirm := gin.H{"nameservers": []string{"a.ns.test", "b.ns.test"}, "user_plugin_id": "team-ns"}
	call("one", "PUT", update, confirm, 502)
	if err := db.First(&d, d.ID).Error; err != nil || d.Nameservers != "" || !d.UseDefaultNameservers {
		t.Fatal("saved failed switch", err)
	}
	fail.Store(false)
	call("one", "PUT", update, confirm, 200)
	if err := db.First(&d, d.ID).Error; err != nil || d.Nameservers != `["a.ns.test","b.ns.test"]` || d.UseDefaultNameservers || !applied.Load() {
		t.Fatal("retry did not delegate", err)
	}
	if err := db.Model(&d).Update("status", "suspended").Error; err != nil {
		t.Fatal(err)
	}
	call("one", "GET", preview, nil, 404)
	call("one", "PUT", update, stale, 403)
	call("admin", "PUT", admin+"team-ns/users", gin.H{"enabled": false}, 204)
	call("one", "PUT", userAPI+"/team-ns/config", ns, 404)
	if _, err := plugins.PersonalNS(db, cfg, one.ID, "team-ns", d.FullDomain); err != plugins.ErrMissing {
		t.Fatal("continued to use paused plugin")
	}
	call("one", "DELETE", userAPI+"/team-ns/config", nil, 204)
	if list := call("one", "GET", userAPI, nil, 200); strings.Contains(list, "team-ns") {
		t.Fatal(list)
	}
	call("one", "DELETE", userAPI+"/dnspod/config", nil, 204)
	var n int64
	if err := db.Model(&plugins.UserConfig{}).Where("user_id = ?", two.ID).Count(&n).Error; err != nil || n != 1 {
		t.Fatal("deleting one config affected another user")
	}
}

func TestPluginOAuthStateAndAccount(t *testing.T) {
	r, db, cfg := pluginTest(t)
	installExamples(t, r)
	h := NewOAuthHandler(db, cfg)
	const path = "/api/auth/plugins/team-login"
	r.GET("/api/auth/plugins/:id", h.PluginLogin)
	r.GET("/api/auth/plugins/:id/callback", h.PluginCallback)
	r.GET("/config", NewSettingHandler(db, cfg).GetPublicSiteConfig)
	s := plugins.Settings{ClientSecret: "oauth-secret", Options: plugins.Options{ClientID: "client-test", AuthorizeURL: "https://id.site.test/start", TokenURL: "https://id.site.test/token", UserInfoURL: "https://id.site.test/profile"}}
	if err := plugins.Configure(db, cfg, "team-login", s); err != nil {
		t.Fatal(err)
	}
	if err := plugins.SetEnabled(db, cfg, "team-login", true); err != nil {
		t.Fatal(err)
	}
	get := func(path string, cookie *http.Cookie) *http.Response {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Result()
	}
	code, v := doJSON(r, "GET", "/config", nil)
	b, _ := json.Marshal(v)
	if code != 200 || !strings.Contains(string(b), `"icon":"fingerprint"`) || !strings.Contains(string(b), "team-login") || strings.Contains(string(b), "client-test") || strings.Contains(string(b), "id.site.test") || strings.Contains(string(b), "oauth-secret") {
		t.Fatal("bad public settings", v)
	}
	res := get(path, nil)
	loc, err := res.Location()
	if err != nil || loc.Host != "id.site.test" || res.StatusCode != 302 || len(res.Cookies()) != 1 {
		t.Fatal("login redirect failed", err)
	}
	cookie := res.Cookies()[0]
	q := loc.Query()
	if cookie.Name != "__Host-oauth_plugin_team-login" || !cookie.HttpOnly || !cookie.Secure || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode || q.Get("code_challenge") != oauth2.S256ChallengeFromVerifier(cookie.Value) || q.Get("state") == "" || q.Get("redirect_uri") != "https://feok.uk"+path+"/callback" {
		t.Fatal("bad authorization flow")
	}
	check := func(state, want string) {
		t.Helper()
		res := get(path+"/callback?state="+url.QueryEscape(state), cookie)
		loc, err := res.Location()
		if err != nil || loc.Query().Get("error") != want || len(res.Cookies()) == 0 || res.Cookies()[0].MaxAge != -1 {
			t.Fatal("callback", loc, err)
		}
	}
	check("stale", "invalid_state")
	check(q.Get("state"), "no_code")
	p, err := plugins.Get(db, cfg, "team-login")
	if err != nil {
		t.Fatal(err)
	}
	existing := createTestUser(t, db, "existing@site.test", true)
	identity := plugins.Identity{Email: "EXISTING@site.test", Verified: true, Subject: "one", Username: "demo"}
	// A provider-verified email auto-binds to the same-email account.
	if bound, err := h.pluginAccount(t.Context(), p, identity, "127.0.0.1"); err != nil || bound.ID != existing.ID {
		t.Fatal("same-email auto-bind", bound, err)
	}
	identity = plugins.Identity{Email: "new@site.test", Verified: true, Subject: "two", Username: "demo"}
	for _, invalid := range []plugins.Identity{
		{Verified: false, Subject: "other", Email: identity.Email, Username: "demo"},
		{Verified: true, Subject: "other", Email: partnerServiceEmail, Username: "demo"},
		{Verified: true, Subject: "other", Email: identity.Email, Username: partnerServiceUsername},
	} {
		if _, err := h.pluginAccount(t.Context(), p, invalid, "127.0.0.1"); err != plugins.ErrIdentity {
			t.Fatal("invalid identity", err)
		}
	}
	u, err := h.pluginAccount(t.Context(), p, identity, "127.0.0.1")
	if err != nil || u.Provider != "team-login" || !u.EmailVerified || u.IsAdmin {
		t.Fatal("new account", err)
	}
	if u2, err := h.pluginAccount(t.Context(), p, identity, "127.0.0.1"); err != nil || u2.ID != u.ID {
		t.Fatal("duplicate login", err)
	}
	if err := db.Model(u).Update("status", "banned").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := h.pluginAccount(t.Context(), p, identity, "127.0.0.1"); err != plugins.ErrIdentity {
		t.Fatal("inactive login", err)
	}
	s.ClientID = "other"
	if err := plugins.Configure(db, cfg, "team-login", s); err != plugins.ErrPinned {
		t.Fatal("changed service", err)
	}
	s.ClientID = "client-test"
	s.ClientSecret = "rotated"
	if err := plugins.Configure(db, cfg, "team-login", s); err != nil {
		t.Fatal(err)
	}
	check(q.Get("state"), "invalid_state")
	if _, err := h.pluginAccount(t.Context(), p, identity, "127.0.0.1"); err != plugins.ErrDisabled {
		t.Fatal("stale login revision accepted", err)
	}
	if err := plugins.SetEnabled(db, cfg, "team-login", false); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Uninstall(db, "team-login"); err != plugins.ErrPinned {
		t.Fatal("removed login binding", err)
	}
	if loc, err := get(path, nil).Location(); err != nil || loc.Query().Get("error") != "provider_unavailable" {
		t.Fatal("paused OAuth", err)
	}
}
