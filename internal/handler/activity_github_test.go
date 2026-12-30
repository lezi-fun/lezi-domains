package handler

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"opendomain/internal/models"
)

type ghActivityTransport func(*http.Request) (*http.Response, error)

func (f ghActivityTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func githubActivityTestResponse(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type githubActivityFixture struct {
	t                      *testing.T
	h                      *ActivityGitHubHandler
	db                     *gorm.DB
	user, other            *models.User
	member, foreign, admin *gin.Engine
	challenge              string
	starStatus             int
	profileID              int64
	token                  string
	repoPublic             bool
	calls                  atomic.Int32
}

func githubActivityFixtureNew(t *testing.T, pg bool) *githubActivityFixture {
	t.Helper()
	var db *gorm.DB
	if pg {
		dsn := os.Getenv("FEOK_ACTIVITY_TEST_PG")
		if dsn == "" {
			t.Skip("set FEOK_ACTIVITY_TEST_PG for an isolated migrated loopback database")
		}
		u, e := url.Parse(dsn)
		if e != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/activity_test") {
			t.Fatal("refusing non-test PostgreSQL")
		}
		db, e = gorm.Open(postgres.Open(dsn))
		if e != nil {
			t.Fatal(e)
		}
		sql, _ := db.DB()
		sql.SetMaxOpenConns(12)
		t.Cleanup(func() { sql.Close() })
	} else {
		db = newTestDB(t)
		if e := db.AutoMigrate(&activityGitHubSettings{}, &activityGitHubState{}, &activityGitHubBinding{}, &activityGitHubAward{}, &models.OAuthIdentity{}, &models.Coupon{}, &models.CouponUsage{}, &models.CouponClaim{}, &models.OrderCouponLine{}); e != nil {
			t.Fatal(e)
		}
		if e := db.Create(&activityGitHubSettings{ID: 1, ExpiresDays: 30, Revision: 1}).Error; e != nil {
			t.Fatal(e)
		}
	}
	user := createTestUser(t, db, fmt.Sprintf("gh-test-a-%d@example.test", time.Now().UnixNano()), true)
	other := createTestUser(t, db, fmt.Sprintf("gh-test-b-%d@example.test", time.Now().UnixNano()), true)
	cfg := testConfig()
	cfg.FrontendURL = "https://feok.example.test"
	cfg.PluginEncryptionKey = strings.Repeat("synthetic-key-", 4)
	h := NewActivityGitHubHandler(db, cfg)
	fixture := &githubActivityFixture{t: t, h: h, db: db, user: user, other: other, starStatus: 204, profileID: 123456789, token: "ghu_syntheticMockNotARealToken12345", repoPublic: true}
	h.client.Transport = ghActivityTransport(fixture.mock)
	routes := func(uid uint, admin bool) *gin.Engine {
		g := gin.New()
		g.Use(withUser(uid), func(c *gin.Context) { c.Set("is_admin", admin); c.Next() })
		g.GET("/summary", h.Summary)
		g.POST("/start", h.Start)
		g.POST("/finish", h.Finish)
		g.GET("/settings", h.AdminGet)
		g.PUT("/settings", h.AdminPut)
		g.GET("/wallet", NewCouponHandler(db, cfg).Wallet)
		g.POST("/redeem", NewCouponHandler(db, cfg).Redeem)
		return g
	}
	fixture.member = routes(user.ID, false)
	fixture.foreign = routes(other.ID, false)
	fixture.admin = routes(user.ID, true)
	return fixture
}

func (f *githubActivityFixture) mock(r *http.Request) (*http.Response, error) {
	t := f.t
	f.calls.Add(1)
	if r.URL.Scheme != "https" {
		t.Error("mock observed non-https endpoint")
	}
	switch r.URL.Host + r.URL.Path {
	case "github.com/login/oauth/access_token":
		if r.Method != "POST" || r.Header.Get("Authorization") != "" {
			t.Error("incorrect token request method/header")
		}
		if e := r.ParseForm(); e != nil {
			t.Error(e)
		}
		if f.challenge != "" {
			h := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(h[:]) != f.challenge {
				t.Error("incorrect PKCE verifier")
			}
		}
		if r.Form.Get("client_id") != "Iv23example" || r.Form.Get("client_secret") != "synthetic-secret" || r.Form.Get("redirect_uri") != "https://feok.example.test/activity/github/callback" || r.Form.Get("code") != "synthetic-code" {
			t.Error("incorrect token exchange")
		}
		return githubActivityTestResponse(200, fmt.Sprintf(`{"access_token":"%s","token_type":"bearer","refresh_token":"must-not-be-stored"}`, f.token))
	case "api.github.com/user":
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+f.token {
			t.Error("incorrect user request")
		}
		return githubActivityTestResponse(200, fmt.Sprintf(`{"id":%d,"login":"fixture-user","type":"User","email":"ignored@example.test"}`, f.profileID))
	case "api.github.com/repos/lezi-fun/test-repository":
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+f.token {
			t.Error("incorrect repo request")
		}
		if f.repoPublic {
			return githubActivityTestResponse(200, `{"full_name":"lezi-fun/test-repository","private":false,"visibility":"public"}`)
		}
		return githubActivityTestResponse(200, `{"full_name":"lezi-fun/test-repository","private":true,"visibility":"private"}`)
	case "api.github.com/user/starred/lezi-fun/test-repository":
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+f.token {
			t.Error("incorrect star request")
		}
		return githubActivityTestResponse(f.starStatus, "")
	default:
		t.Errorf("unexpected upstream: %s %s", r.Method, r.URL.Host+r.URL.Path)
		return nil, fmt.Errorf("denied")
	}
}

func (f *githubActivityFixture) enable() (rev int64) {
	t := f.t
	res := checkHTTP(t, f.admin, "GET", "/settings", nil, 200)
	rev = int64(res["revision"].(float64))
	b := gin.H{"enabled": true, "owner": "lezi-fun", "repo": "test-repository", "client_id": "Iv23example", "client_secret": "synthetic-secret", "expires_days": 30, "revision": rev}
	checkHTTP(t, f.admin, "PUT", "/settings", b, 400)
	b["acknowledge_policy"] = true
	res = checkHTTP(t, f.admin, "PUT", "/settings", b, 200)
	if res["has_secret"] != true || res["callback_url"] != "https://feok.example.test/activity/github/callback" || res["client_secret"] != nil || res["secret_cipher"] != nil {
		t.Fatal("secret exposed or callback invalid")
	}
	checkHTTP(t, f.admin, "PUT", "/settings", b, 409)
	return int64(res["revision"].(float64))
}

func (f *githubActivityFixture) start(g *gin.Engine, purpose string) string {
	res := checkHTTP(f.t, g, "POST", "/start", gin.H{"purpose": purpose}, 200)
	u, e := url.Parse(res["authorization_url"].(string))
	if e != nil || u.Host != "github.com" || u.Path != "/login/oauth/authorize" {
		f.t.Fatal("invalid authorize URL")
	}
	q := u.Query()
	if q.Get("redirect_uri") != "https://feok.example.test/activity/github/callback" || q.Get("scope") != "" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || len(q.Get("state")) != 43 {
		f.t.Fatal("invalid state, scope or PKCE")
	}
	f.challenge = q.Get("code_challenge")
	return q.Get("state")
}
func (f *githubActivityFixture) finish(g *gin.Engine, state string, expected int) map[string]any {
	return checkHTTP(f.t, g, "POST", "/finish", gin.H{"state": state, "code": "synthetic-code"}, expected)
}
func (f *githubActivityFixture) advance(d time.Duration) {
	current := f.h.now().Add(d)
	f.h.now = func() time.Time { return current }
}

func TestGitHubActivityContract(t *testing.T) {
	f := githubActivityFixtureNew(t, false)
	checkHTTP(t, f.member, "GET", "/settings", nil, 403)
	checkHTTP(t, f.member, "POST", "/start", gin.H{"purpose": "bind"}, 409)
	f.enable()
	checkHTTP(t, f.member, "POST", "/start", gin.H{"purpose": "claim"}, 409)
	state := f.start(f.member, "bind")
	f.finish(f.foreign, state, 400)
	if f.calls.Load() != 0 {
		t.Fatal("foreign state exchanged upstream")
	}
	res := f.finish(f.member, state, 200)
	if res["status"] != "bound" || res["claimed"] != false || res["login"] != "fixture-user" {
		t.Fatal(res)
	}
	f.finish(f.member, state, 400)
	// State consumed, verifier erased; neither raw token nor refresh token persists.
	var used activityGitHubState
	if e := f.db.First(&used, "state_hash=?", githubActivityHash(state)).Error; e != nil || used.UsedAt == nil || used.VerifierCipher != "" {
		t.Fatal("unconsumed verifier", e)
	}
	f.finish(f.foreign, f.start(f.foreign, "bind"), 409)
	// 404 is not a grant, even on a public repository.
	f.starStatus = 404
	res = f.finish(f.member, f.start(f.member, "claim"), 200)
	if res["status"] != "not_starred" || res["claimed"] != false {
		t.Fatal(res)
	}
	f.starStatus = 204
	res = f.finish(f.member, f.start(f.member, "claim"), 200)
	if res["status"] != "claimed" || res["claimed"] != true {
		t.Fatal(res)
	}
	wallet := checkHTTP(t, f.member, "GET", "/wallet", nil, 200)["coupons"].([]any)
	if len(wallet) != 1 {
		t.Fatal("wrong wallet size")
	}
	v := wallet[0].(map[string]any)
	if v["discount_value"] != float64(50) || v["remaining"] != float64(1) || v["discount_type"] != "fixed" {
		t.Fatal(v)
	}
	var coupon models.Coupon
	if e := f.db.First(&coupon, uint(v["id"].(float64))).Error; e != nil {
		t.Fatal(e)
	}
	if coupon.Rules == nil || !coupon.Rules.Stackable {
		t.Fatal("github reward coupon must be stackable", coupon.Rules)
	}
	checkHTTP(t, f.foreign, "POST", "/redeem", gin.H{"code": coupon.Code}, 400)
	res = f.finish(f.member, f.start(f.member, "claim"), 200)
	if res["status"] != "already_claimed" {
		t.Fatal(res)
	}
	f.start(f.member, "bind") // fifth admitted request in the rolling interval
	checkHTTP(t, f.member, "POST", "/start", gin.H{"purpose": "bind"}, 429)
	var n int64
	if e := f.db.Model(&activityGitHubAward{}).Count(&n).Error; e != nil || n != 1 {
		t.Fatal("award duplicated", n, e)
	}
}

func TestGitHubActivityRejectsAmbiguousResponses(t *testing.T) {
	f := githubActivityFixtureNew(t, false)
	f.enable()
	f.finish(f.member, f.start(f.member, "bind"), 200)
	for _, status := range []int{200, 301, 304, 401, 403, 429, 500} {
		f.advance(11 * time.Minute)
		f.starStatus = status
		f.finish(f.member, f.start(f.member, "claim"), 503)
	}
	f.advance(11 * time.Minute)
	f.starStatus = 204
	f.repoPublic = false
	f.finish(f.member, f.start(f.member, "claim"), 503)
	f.advance(11 * time.Minute)
	f.repoPublic = true
	f.token = "ghp_syntheticNotAGitHubAppToken"
	f.finish(f.member, f.start(f.member, "claim"), 503)
	f.advance(11 * time.Minute)
	f.token = "ghu_syntheticMockNotARealToken12345"
	f.profileID++
	f.finish(f.member, f.start(f.member, "claim"), 409)
	var n int64
	if e := f.db.Model(&activityGitHubAward{}).Count(&n).Error; e != nil || n != 0 {
		t.Fatal("ambiguous grant", n, e)
	}
}

func TestGitHubActivityStaleStateAndIdentity(t *testing.T) {
	f := githubActivityFixtureNew(t, false)
	rev := f.enable()
	state := f.start(f.member, "bind")
	f.advance(11 * time.Minute)
	f.finish(f.member, state, 400)
	if f.calls.Load() != 0 {
		t.Fatal("expired state exchanged")
	}
	state = f.start(f.member, "bind")
	b := gin.H{"enabled": true, "owner": "lezi-fun", "repo": "test-repository", "client_id": "Iv23example", "expires_days": 30, "revision": rev, "acknowledge_policy": true}
	checkHTTP(t, f.admin, "PUT", "/settings", b, 200)
	f.finish(f.member, state, 409)
	if f.calls.Load() != 0 {
		t.Fatal("stale state exchanged")
	}
	// A conflicting existing trusted provider identity may not be displaced.
	if e := f.db.Create(&models.OAuthIdentity{UserID: f.other.ID, Provider: "github", Subject: fmt.Sprint(f.profileID), Email: f.other.Email}).Error; e != nil {
		t.Fatal(e)
	}
	f.finish(f.member, f.start(f.member, "bind"), 409)
	// Unverified or inactive actors are not allowed to initiate authorization.
	if e := f.db.Model(f.user).Update("email_verified", false).Error; e != nil {
		t.Fatal(e)
	}
	checkHTTP(t, f.member, "POST", "/start", gin.H{"purpose": "bind"}, 403)
}

func TestGitHubActivityPostgres(t *testing.T) {
	f := githubActivityFixtureNew(t, true)
	if e := purgeGitHubActivityStates(f.db, f.h.now()); e != nil {
		t.Fatal("PostgreSQL bounded cleanup:", e)
	}
	f.enable()
	f.finish(f.member, f.start(f.member, "bind"), 200)
	a := f.start(f.member, "claim")
	b := f.start(f.member, "claim")
	// Mock transport verifies exact endpoints and token, and accepts both real
	// generated verifiers for this concurrent test; their hashes differ.
	f.challenge = ""
	var wg sync.WaitGroup
	res := make(chan int, 2)
	for _, state := range []string{a, b} {
		wg.Add(1)
		go func(state string) {
			defer wg.Done()
			s, _ := doJSON(f.member, "POST", "/finish", gin.H{"state": state, "code": "synthetic-code"})
			res <- s
		}(state)
	}
	wg.Wait()
	close(res)
	for s := range res {
		if s != 200 {
			t.Fatalf("concurrent completions: %d", s)
		}
	}
	var n int64
	if e := f.db.Model(&activityGitHubAward{}).Where("user_id=?", f.user.ID).Count(&n).Error; e != nil || n != 1 {
		t.Fatal("award count", n, e)
	}
	if e := f.db.Model(&models.CouponClaim{}).Where("user_id=?", f.user.ID).Count(&n).Error; e != nil || n != 1 {
		t.Fatal("wallet count", n, e)
	}
}

// Old abandoned states are cleaned across accounts, in bounded stable order,
// without removing fresh/just-expired states that still serve rate limiting.
func TestGitHubActivityBoundedStateCleanup(t *testing.T) {
	f := githubActivityFixtureNew(t, false)
	now := f.h.now()
	rows := make([]activityGitHubState, 0, 131)
	for i := 0; i < 129; i++ {
		uid := f.other.ID
		if i%2 == 0 {
			uid = f.user.ID
		}
		rows = append(rows, activityGitHubState{StateHash: fmt.Sprintf("%064d", i+1), UserID: uid, Purpose: "bind", Revision: 1, CreatedAt: now.Add(-3 * time.Hour), ExpiresAt: now.Add(-2 * time.Hour)})
	}
	rows = append(rows,
		activityGitHubState{StateHash: "recent-used", UserID: f.other.ID, Purpose: "bind", Revision: 1, CreatedAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(8 * time.Minute)},
		activityGitHubState{StateHash: "recent-expired", UserID: f.other.ID, Purpose: "bind", Revision: 1, CreatedAt: now.Add(-12 * time.Minute), ExpiresAt: now.Add(-2 * time.Minute)},
	)
	if e := f.db.CreateInBatches(&rows, 30).Error; e != nil {
		t.Fatal(e)
	}
	if e := purgeGitHubActivityStates(f.db, now); e != nil {
		t.Fatal(e)
	}
	var states []activityGitHubState
	if e := f.db.Order("expires_at,state_hash").Find(&states).Error; e != nil {
		t.Fatal(e)
	}
	if len(states) != 3 || states[0].StateHash != fmt.Sprintf("%064d", 129) || states[1].StateHash != "recent-expired" || states[2].StateHash != "recent-used" {
		t.Fatal("cleanup did not preserve bounded stable order or recent state", len(states))
	}
	if e := purgeGitHubActivityStates(f.db, now); e != nil {
		t.Fatal(e)
	}
	if e := f.db.Order("expires_at,state_hash").Find(&states).Error; e != nil {
		t.Fatal(e)
	}
	if len(states) != 2 || states[0].StateHash != "recent-expired" || states[1].StateHash != "recent-used" {
		t.Fatal("second bounded cleanup removed recent state", len(states))
	}
}
