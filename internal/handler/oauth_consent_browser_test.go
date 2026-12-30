package handler

import (
	"context"
	"net"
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
	"golang.org/x/crypto/bcrypt"

	"opendomain/internal/middleware"
	"opendomain/internal/models"
)

// Opt-in real Go → Next → Go → test callback. No external account or service.
func TestOAuthConsentBrowser(t *testing.T) {
	if os.Getenv("FEOK_OAUTH_CONSENT_BROWSER") != "1" {
		t.Skip("requires a loopback production Next build and Playwright Chromium")
	}
	next, err := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
	if err != nil || next.Scheme != "http" || !net.ParseIP(next.Hostname()).IsLoopback() {
		t.Fatal("a loopback Next origin is required")
	}
	r, cfg, u, db := providerTestRouter(t)
	cfg.SiteName = "乐子Domain"
	cfg.OAuthProvider.MailRedirectURIs = "https://mail.example.test/complete"
	hash, err := bcrypt.GenerateFromPassword([]byte("oauth-browser-fixture"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(u).Update("password_hash", string(hash)).Error; err != nil {
		t.Fatal(err)
	}
	createTestUser(t, db, "admin-oauth@example.test", true, func(u *models.User) { u.Username = "app-admin"; u.IsAdmin = true; u.PasswordHash = string(hash) })
	h := NewUserHandler(db, nil, cfg, nil)
	r.POST("/api/auth/login", h.Login)
	r.GET("/api/user/profile", middleware.AuthMiddleware(db, cfg), h.GetProfile)
	r.GET("/api/public/site-config", NewSettingHandler(db, cfg).GetPublicSiteConfig)
	proxy := httputil.NewSingleHostReverseProxy(next)
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.AbortWithStatus(404)
			return
		}
		proxy.ServeHTTP(c.Writer, c.Request)
	})
	server := httptest.NewUnstartedServer(r)
	cfg.FrontendURL = "http://" + server.Listener.Addr().String()
	server.Start()
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	script, err := filepath.Abs("../../web/scripts/smoke-oauth-consent.cjs")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", script, server.URL)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, data)
	} else {
		t.Log(string(data))
	}
	var codes int64
	if err := db.Model(&models.OAuthProviderCode{}).Count(&codes).Error; err != nil || codes != 2 {
		t.Fatalf("expected exactly two approvals only; count=%d, error=%v", codes, err)
	}
}
