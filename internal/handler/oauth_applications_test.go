package handler

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"opendomain/internal/models"
)

func TestOAuthApplicationsLifecycle(t *testing.T) {
	r, cfg, user, db := providerTestRouter(t)
	admin := createTestUser(t, db, "admin-oauth@example.test", true, func(u *models.User) { u.Username = "oauth-admin"; u.IsAdmin = true })
	adminJWT, _ := generateToken(admin, cfg)
	memberJWT, _ := generateToken(user, cfg)
	base := "/api/admin/oauth-applications"
	adminCall := func(method, path string, body any) (int, map[string]interface{}) {
		return doJSON(r, method, path, body, "Authorization", "Bearer "+adminJWT)
	}
	for _, method := range []string{"GET", "POST", "PUT"} {
		path := base
		if method == "PUT" {
			path += "/lezi-mail"
		}
		if code, _ := doJSON(r, method, path, gin.H{}, "Authorization", "Bearer "+memberJWT); code != 403 {
			t.Fatalf("member admin access %s: %d", method, code)
		}
	}
	if code, _ := doJSON(r, "GET", base, nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	cb := "https://test-app.example.test/callback"
	input := gin.H{"name": "Test Console", "icon": "key", "redirect_uris": []string{cb}, "scopes": []string{"openid", "profile", "email"}, "enabled": true}
	for _, bad := range []string{"http://test-app.example.test/callback", "https://user@host.test/callback", "https://host.test/#foo", "https://host.test/?code=x", "https://host.test/\\evil"} {
		input["redirect_uris"] = []string{bad}
		if code, _ := adminCall("POST", base, input); code != 400 {
			t.Fatalf("accepted invalid callback %s", bad)
		}
	}
	input["redirect_uris"] = []string{cb}
	code, created := adminCall("POST", base, input)
	if code != 201 {
		t.Fatalf("create: %d", code)
	}
	app := created["application"].(map[string]interface{})
	id := app["client_id"].(string)
	secret := created["client_secret"].(string)
	if len(secret) != 43 || !strings.HasPrefix(id, "app_") {
		t.Fatal("unexpected random credential format")
	}
	var stored models.OAuthProviderApplication
	if db.First(&stored, "client_id = ?", id).Error != nil || stored.SecretHash != hashOAuthSecret(secret) || stored.SecretHash == secret {
		t.Fatal("stored secret is not a hash")
	}
	code, list := adminCall("GET", base, nil)
	encoded, _ := json.Marshal(list)
	if code != 200 || strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), stored.SecretHash) || strings.Contains(string(encoded), providerTestSecret) {
		t.Fatal("credential exposure")
	}
	input["revision"] = 1
	if code, _ := adminCall("PUT", base+"/lezi-mail", input); code != 403 {
		t.Fatal("legacy env application must remain read-only")
	}
	verifier := "managed-test-verifier-0123456789-abcdefghijklmnopqrst"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	body := gin.H{"client_id": id, "redirect_uri": cb, "response_type": "code", "scope": "openid", "state": "test-state", "code_challenge": challenge, "code_challenge_method": "S256", "decision": "approve", "client_revision": 1}
	approve := func(want int) string {
		t.Helper()
		code, out := doJSON(r, "POST", "/api/oauth/authorize", body, "Authorization", "Bearer "+memberJWT)
		if code != want {
			t.Fatalf("approve status %d want %d", code, want)
		}
		if code != 200 {
			return ""
		}
		dst, _ := url.Parse(out["redirect_to"].(string))
		return dst.Query().Get("code")
	}
	exchange := func(client, sec, authCode string) (int, map[string]interface{}) {
		t.Helper()
		form := url.Values{"grant_type": {"authorization_code"}, "code": {authCode}, "redirect_uri": {cb}, "code_verifier": {verifier}}
		req := httptest.NewRequest("POST", "/api/oauth/token", strings.NewReader(form.Encode()))
		req.SetBasicAuth(client, sec)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	body["code_challenge_method"] = "plain"
	approve(400)
	body["code_challenge_method"] = "S256"
	body["redirect_uri"] = cb + "?other=true"
	approve(400)
	body["redirect_uri"] = cb
	body["scope"] = "admin"
	approve(400)
	body["scope"] = "openid"
	body["client_revision"] = 0
	approve(409)
	body["client_revision"] = 1
	body["decision"] = "deny"
	if approve(200) != "" {
		t.Fatal("denial issued code")
	}
	body["decision"] = "approve"
	first := approve(200)
	if code, _ := exchange("lezi-mail", providerTestSecret, first); code != 400 {
		t.Fatalf("cross client code: %d", code)
	}
	if code, _ := exchange(id, "wrong-secret", first); code != 401 {
		t.Fatal("incorrect credential accepted")
	}
	code, reply := exchange(id, secret, first)
	if code != 200 {
		t.Fatalf("token issue: %d", code)
	}
	token := reply["access_token"].(string)
	info := func(tok string, want int) map[string]interface{} {
		t.Helper()
		code, out := doJSON(r, "GET", "/api/oauth/userinfo", nil, "Authorization", "Bearer "+tok)
		if code != want {
			t.Fatalf("userinfo code %d want %d", code, want)
		}
		return out
	}
	if out := info(token, 200); len(out) != 2 || out["sub"] == nil {
		t.Fatal("openid-only exposed profile")
	}
	input["name"] = "Renamed"
	if code, _ := adminCall("PUT", base+"/"+id, input); code != 200 {
		t.Fatalf("cosmetic edit: %d", code)
	}
	info(token, 200)
	approve(409)
	body["client_revision"] = 2
	if code, _ := adminCall("POST", base+"/"+id+"/rotate", gin.H{"revision": 2}); code != 400 {
		t.Fatal("rotation without confirmation")
	}
	pending := approve(200)
	code, rotated := adminCall("POST", base+"/"+id+"/rotate", gin.H{"revision": 2, "confirm": true})
	if code != 200 {
		t.Fatal("rotation failed")
	}
	nextSecret := rotated["client_secret"].(string)
	if nextSecret == secret {
		t.Fatal("repeated secret")
	}
	info(token, 401)
	if code, _ := exchange(id, secret, pending); code != 401 {
		t.Fatal("old secret accepted")
	}
	if code, _ := exchange(id, nextSecret, pending); code != 400 {
		t.Fatal("old code survived rotation")
	}
	body["client_revision"] = 3
	body["scope"] = "profile email"
	code, reply = exchange(id, nextSecret, approve(200))
	if code != 200 {
		t.Fatal("new credentials rejected")
	}
	token = reply["access_token"].(string)
	if out := info(token, 200); out["email"] == nil || out["username"] == nil || out["domain_quota"] == nil {
		t.Fatal("authorized profile/email missing")
	}
	input["revision"] = 3
	input["enabled"] = false
	if code, _ := adminCall("PUT", base+"/"+id, input); code != 200 {
		t.Fatal("disable")
	}
	info(token, 401)
	approve(400)
	input["revision"] = 4
	input["enabled"] = true
	input["scopes"] = []string{"openid"}
	if code, _ := adminCall("PUT", base+"/"+id, input); code != 200 {
		t.Fatal("enable")
	}
	info(token, 401)
	body["client_revision"] = 5
	approve(400)
	body["scope"] = "openid"
	if approve(200) == "" {
		t.Fatal("enabled app unavailable")
	}
	if code, _ := adminCall("PUT", base+"/"+id, input); code != 409 {
		t.Fatal("stale edit accepted")
	}
	// Malformed JSON must not be interpreted as form/cookie credentials.
	req := httptest.NewRequest(http.MethodPost, base, strings.NewReader("name=invalid"))
	req.Header.Set("Authorization", "Bearer "+adminJWT)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 415 {
		t.Fatal("non-JSON mutation accepted")
	}
}
