package handler

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/middleware"
)

func TestActivityBrowserFixture(t *testing.T) {
	if os.Getenv("FEOK_ACTIVITY_BROWSER") != "1" {
		t.Skip("isolated browser fixture")
	}
	gin.SetMode(gin.ReleaseMode)
	f := activityFixture(t, activityTestPostgres(t))
	f.clock = time.Now().UTC()
	f.configure(t, true, "local-fixture-secret", activityFixtureRules(), 200)
	activityFixtureGitHub(t, f)
	f.router.GET("/fixture", func(c *gin.Context) {
		c.JSON(200, gin.H{"admin": f.adminToken, "one": f.oneToken, "two": f.twoToken, "fixture_id": os.Getenv("FEOK_ACTIVITY_FIXTURE_ID")})
	})
	srv := &http.Server{Addr: "127.0.0.1:55657", Handler: f.router, ReadHeaderTimeout: 5 * time.Second}
	time.AfterFunc(5*time.Minute, func() { srv.Close() })
	if e := srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		t.Fatal(e)
	}
}

func activityFixtureGitHub(t *testing.T, f *activityTestFixture) {
	t.Helper()
	// Activity page and OAuth callback use the real Go controllers. The
	// third-party client is replaced exclusively in this gated test fixture.
	gh := NewActivityGitHubHandler(f.db, f.cfg)
	gh.client = &http.Client{Transport: walletTestTransport(func(r *http.Request) (*http.Response, error) {
		status := 200
		var body string
		switch {
		case r.Method == "POST" && r.URL.String() == "https://github.com/login/oauth/access_token":
			if e := r.ParseForm(); e != nil || r.Form.Get("code") != "fixture-browser-code" || r.Form.Get("code_verifier") == "" || r.Form.Get("redirect_uri") != "https://feok.test/activity/github/callback" {
				return nil, fmt.Errorf("unexpected synthetic OAuth request")
			}
			body = `{"access_token":"ghu_LOCAL_SYNTHETIC_FIXTURE","token_type":"bearer"}`
		case r.Method == "GET" && r.URL.String() == "https://api.github.com/user":
			body = `{"id":10101,"login":"fixture-only-account","type":"User"}`
		case r.Method == "GET" && r.URL.String() == "https://api.github.com/repos/fixture/fixture":
			body = `{"full_name":"fixture/fixture","private":false,"visibility":"public"}`
		case r.Method == "GET" && r.URL.String() == "https://api.github.com/user/starred/fixture/fixture":
			status = 204
		default:
			return nil, fmt.Errorf("all unrecognized fixture egress is denied")
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	// Mount through the same auth and admin middleware as production.
	// Calling the actual controllers through their public route contract.
	member := f.router.Group("/api", middleware.AuthMiddleware(f.db, f.cfg))
	member.GET("/activity/github", gh.Summary)
	member.POST("/activity/github/start", gh.Start)
	member.POST("/activity/github/finish", gh.Finish)
	admin := member.Group("/admin", middleware.AdminMiddleware())
	admin.GET("/activity/github", gh.AdminGet)
	admin.PUT("/activity/github", gh.AdminPut)
	conf := f.call(t, "GET", "/api/admin/activity/github", f.adminToken, nil, 200)
	f.call(t, "PUT", "/api/admin/activity/github", f.adminToken, gin.H{
		"enabled": true, "owner": "fixture", "repo": "fixture", "client_id": "localFixtureClient",
		"client_secret": "local-fixture-github-app-secret", "acknowledge_policy": true,
		"expires_days": 30, "revision": conf["revision"],
	}, 200)
}
