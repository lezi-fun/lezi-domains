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
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
)

const (
	providerTestSecret   = "test-secret-test-secret-test-secret-0123456789"
	providerTestRedirect = "https://mail.lezi.chat/api/auth/feok/callback"
)

func providerTestRouter(t *testing.T) (*gin.Engine, *config.Config, *models.User, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	if err := db.AutoMigrate(&models.OAuthIdentity{}, &models.SystemSetting{},
		&models.OAuthProviderApplication{}, &models.OAuthProviderCode{}, &models.OAuthProviderToken{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cfg := testConfig()
	cfg.JWT.ExpiresIn = 168
	cfg.JWT.Secret = "test-jwt-secret-test-jwt-secret-0123456789"
	cfg.OAuthProvider = config.OAuthProviderConfig{
		MailClientID:     "lezi-mail",
		MailClientSecret: providerTestSecret,
		MailRedirectURIs: providerTestRedirect,
	}
	nodelocID := "28710"
	user := createTestUser(t, db, "tier@example.com", true, func(u *models.User) {
		u.Username = "tieruser"
		u.Provider = "nodeloc"
		u.OAuthID = &nodelocID
		u.UserLevel = "regular" // TL3 -> level quota 10
		u.DomainQuota = 13      // includes bonus above the level quota
	})
	if err := db.Create(&models.OAuthIdentity{
		UserID: user.ID, Provider: "nodeloc", Subject: nodelocID, Email: user.Email,
	}).Error; err != nil {
		t.Fatal(err)
	}
	h := NewOAuthProviderHandler(db, cfg)
	r := gin.New()
	r.Use(middleware.I18nMiddleware())
	r.GET("/api/oauth/authorize", h.Authorize)
	r.GET("/api/oauth/request", h.RequestInfo)
	admin := r.Group("/api/admin", middleware.AuthMiddleware(db, cfg), middleware.AdminMiddleware())
	admin.GET("/oauth-applications", h.AdminApplications)
	admin.POST("/oauth-applications", h.AdminCreateApplication)
	admin.PUT("/oauth-applications/:id", h.AdminEditApplication)
	admin.POST("/oauth-applications/:id/rotate", h.AdminRotateApplication)
	r.POST("/api/oauth/authorize", middleware.AuthMiddleware(db, cfg), h.AuthorizeApprove)
	r.POST("/api/oauth/token", h.Token)
	r.GET("/api/oauth/userinfo", h.Userinfo)
	return r, cfg, user, db
}

func authorizeQuery(redirect string) string {
	q := url.Values{
		"response_type": {"code"},
		"client_id":     {"lezi-mail"},
		"redirect_uri":  {redirect},
		"scope":         {"openid profile email"},
		"state":         {"state-1"},
	}
	return "/api/oauth/authorize?" + q.Encode()
}

func approveAndGetCode(t *testing.T, r *gin.Engine, cfg *config.Config, user *models.User, extra gin.H) string {
	t.Helper()
	jwt, err := generateToken(user, cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := gin.H{
		"response_type": "code",
		"client_id":     "lezi-mail",
		"redirect_uri":  providerTestRedirect,
		"scope":         "openid profile email",
		"state":         "state-1",
		"decision":      "approve",
	}
	for k, v := range extra {
		body[k] = v
	}
	code, out := doJSON(r, http.MethodPost, "/api/oauth/authorize", body, "Authorization", "Bearer "+jwt)
	if code != http.StatusOK {
		t.Fatalf("approve status %d body %v", code, out)
	}
	redirectTo, _ := out["redirect_to"].(string)
	parsed, err := url.Parse(redirectTo)
	if err != nil || parsed.Query().Get("code") == "" || parsed.Query().Get("state") != "state-1" {
		t.Fatalf("bad redirect_to %q", redirectTo)
	}
	return parsed.Query().Get("code")
}

func exchangeCode(r *gin.Engine, form url.Values, secret string) (int, map[string]interface{}) {
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if secret != "" {
		req.SetBasicAuth("lezi-mail", secret)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	out := map[string]interface{}{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestOAuthProviderAuthorizeValidation(t *testing.T) {
	r, _, _, _ := providerTestRouter(t)

	// Redirect URI outside the allowlist must not be redirected to.
	code, out := doJSON(r, http.MethodGet, authorizeQuery("https://evil.example/callback"), nil)
	if code != http.StatusBadRequest || out["error"] != "invalid_redirect_uri" {
		t.Fatalf("evil redirect: %d %v", code, out)
	}
	// Unknown client.
	q := url.Values{"response_type": {"code"}, "client_id": {"nope"}, "redirect_uri": {providerTestRedirect}}
	code, out = doJSON(r, http.MethodGet, "/api/oauth/authorize?"+q.Encode(), nil)
	if code != http.StatusBadRequest || out["error"] != "invalid_client" {
		t.Fatalf("bad client: %d %v", code, out)
	}
	// Valid request hands off to the frontend consent page.
	req := httptest.NewRequest(http.MethodGet, authorizeQuery(providerTestRedirect), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "https://feok.uk/oauth/authorize?") {
		t.Fatalf("valid authorize: %d location %q", w.Code, w.Header().Get("Location"))
	}
}

func TestOAuthProviderCodeFlowAndUserinfo(t *testing.T) {
	r, cfg, user, _ := providerTestRouter(t)
	authCode := approveAndGetCode(t, r, cfg, user, nil)
	form := url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {authCode},
		"redirect_uri": {providerTestRedirect},
	}

	// Wrong client secret is rejected and must not consume the code.
	if code, out := exchangeCode(r, form, "wrong-secret-wrong-secret-wrong-secret"); code != http.StatusUnauthorized || out["error"] != "invalid_client" {
		t.Fatalf("wrong secret: %d %v", code, out)
	}
	// Mismatched redirect_uri is rejected.
	badRedirect := url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {authCode},
		"redirect_uri": {"https://mail.lezi.chat/other"},
	}
	if code, out := exchangeCode(r, badRedirect, providerTestSecret); code != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("bad redirect at token: %d %v", code, out)
	}
	// Correct exchange succeeds exactly once.
	code, out := exchangeCode(r, form, providerTestSecret)
	if code != http.StatusOK || out["access_token"] == "" || out["token_type"] != "Bearer" {
		t.Fatalf("exchange: %d %v", code, out)
	}
	accessToken := out["access_token"].(string)
	if code, out := exchangeCode(r, form, providerTestSecret); code != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("code reuse: %d %v", code, out)
	}

	// Userinfo exposes identity plus feok tier/quota for mail quota sizing.
	code, info := doJSON(r, http.MethodGet, "/api/oauth/userinfo", nil, "Authorization", "Bearer "+accessToken)
	if code != http.StatusOK {
		t.Fatalf("userinfo: %d %v", code, info)
	}
	if info["username"] != "tieruser" || info["email"] != "tier@example.com" || info["nodeloc_id"] != "28710" {
		t.Fatalf("userinfo identity: %v", info)
	}
	if info["tier"] != "regular" || info["user_level"] != "regular" ||
		info["domain_quota"] != float64(13) || info["level_domain_quota"] != float64(10) ||
		info["suggested_mail_quota"] != float64(10) || info["nodeloc_tier"] != float64(3) {
		t.Fatalf("userinfo tier/quota: %v", info)
	}
	if code, _ := doJSON(r, http.MethodGet, "/api/oauth/userinfo", nil, "Authorization", "Bearer bogus"); code != http.StatusUnauthorized {
		t.Fatalf("bogus token userinfo: %d", code)
	}
}

func TestOAuthProviderExpiredCodeAndPKCE(t *testing.T) {
	r, cfg, user, db := providerTestRouter(t)

	// Expired code cannot be redeemed.
	expired := approveAndGetCode(t, r, cfg, user, nil)
	if err := db.Model(&models.OAuthProviderCode{}).
		Where("code_hash = ?", hashOAuthSecret(expired)).
		Update("expires_at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {expired},
		"redirect_uri": {providerTestRedirect},
	}
	if code, out := exchangeCode(r, form, providerTestSecret); code != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("expired code: %d %v", code, out)
	}

	// PKCE S256: wrong verifier rejected, right verifier accepted.
	verifier := "test-verifier-test-verifier-test-verifier-0123456789"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	pkceCode := approveAndGetCode(t, r, cfg, user, gin.H{
		"code_challenge": challenge, "code_challenge_method": "S256",
	})
	badForm := url.Values{
		"grant_type": {"authorization_code"}, "code": {pkceCode},
		"redirect_uri": {providerTestRedirect}, "code_verifier": {"wrong"},
	}
	if code, out := exchangeCode(r, badForm, providerTestSecret); code != http.StatusBadRequest {
		t.Fatalf("bad verifier: %d %v", code, out)
	}
	goodForm := url.Values{
		"grant_type": {"authorization_code"}, "code": {pkceCode},
		"redirect_uri": {providerTestRedirect}, "code_verifier": {verifier},
	}
	if code, out := exchangeCode(r, goodForm, providerTestSecret); code != http.StatusOK || out["access_token"] == "" {
		t.Fatalf("good verifier: %d %v", code, out)
	}
}
