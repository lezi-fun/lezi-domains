package handler

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
)

// Every invocation uses a database explicitly prepared by check-activity-pg.sh.
// Do not run these tests against a deployment database.
func activityTestPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("FEOK_ACTIVITY_TEST_PG")
	if dsn == "" {
		t.Skip("run scripts/check-activity-pg.sh for real PostgreSQL tests")
	}
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Hostname() != "127.0.0.1" || (parsed.Path != "/activity_test_suite" && parsed.Path != "/activity_test_browser") {
		t.Fatal("refusing non-disposable or non-loopback test database")
	}
	db, err := gorm.Open(postgres.Open(dsn))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(12)
	t.Cleanup(func() { conn.Close() })
	return db
}

func activityTestConfig() *config.Config {
	cfg := testConfig()
	cfg.FrontendURL = "https://feok.test"
	cfg.JWT.Secret = strings.Repeat("local-fixture-", 4)
	cfg.PluginEncryptionKey = strings.Repeat("activity-fixture-", 4)
	return cfg
}

type activityTestFixture struct {
	db                             *gorm.DB
	h                              *ActivityHandler
	router                         *gin.Engine
	cfg                            *config.Config
	admin, one, two                *models.User
	adminToken, oneToken, twoToken string
	clock                          time.Time
}

func activityFixture(t *testing.T, db *gorm.DB) *activityTestFixture {
	t.Helper()
	cfg := activityTestConfig()
	base := time.Now().UTC().AddDate(0, 0, -10)
	f := &activityTestFixture{db: db, cfg: cfg, clock: time.Date(base.Year(), base.Month(), base.Day(), 15, 59, 58, 0, time.UTC)}
	f.h = NewActivityHandler(db, cfg)
	f.h.now = func() time.Time { return f.clock }
	// This hook exists exclusively in the test process; it never handles real
	// challenge tokens and never makes a network request.
	f.h.verify = func(_ context.Context, secret, token, hostname string, _ time.Time) error {
		if secret != "local-fixture-secret" || hostname != "feok.test" || !strings.HasPrefix(token, "fixture-only-") || strings.Contains(token, "invalid") {
			return errors.New("mock challenge denied")
		}
		return nil
	}
	f.admin = createTestUser(t, db, "fixture-admin@example.test", true, func(u *models.User) { u.IsAdmin = true })
	f.one = createTestUser(t, db, "fixture-owner@example.test", true)
	f.two = createTestUser(t, db, "fixture-other@example.test", true)
	login := func(u *models.User) string {
		token := jwt.NewWithClaims(jwt.SigningMethodHS256, middleware.Claims{
			UserID: u.ID, RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
		})
		s, e := token.SignedString([]byte(cfg.JWT.Secret))
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	f.adminToken, f.oneToken, f.twoToken = login(f.admin), login(f.one), login(f.two)
	f.router = gin.New()
	member := f.router.Group("/api", middleware.AuthMiddleware(db, cfg))
	member.GET("/activity", f.h.Summary)
	member.POST("/activity/checkin", f.h.Checkin)
	const wallet = "/coupons"
	ch := NewCouponHandler(db, cfg)
	member.GET(wallet+"/wallet", ch.Wallet)
	member.GET(wallet+"/my-usage", ch.GetMyCouponUsage)
	member.POST("/orders/calculate", NewOrderHandler(db, cfg).CalculatePrice)
	member.POST(wallet+"/redeem", ch.Redeem)
	member.GET("/user/profile", func(c *gin.Context) {
		id, _ := middleware.GetUserID(c)
		var u models.User
		db.First(&u, id)
		c.JSON(200, gin.H{"id": id, "username": u.Username, "email_verified": true, "is_admin": u.IsAdmin, "domain_quota": u.DomainQuota, "user_level": "normal"})
	})
	admin := member.Group("/admin", middleware.AdminMiddleware())
	admin.GET("/activity", f.h.AdminGet)
	admin.PUT("/activity", f.h.AdminPut)
	return f
}
func (f *activityTestFixture) call(t *testing.T, method, path, token string, body any, want int) map[string]any {
	t.Helper()
	s, v := doJSON(f.router, method, path, body, "Authorization", "Bearer "+token)
	if s != want {
		t.Fatalf("%s %s returned %d, want %d; %v", method, path, s, want, v)
	}
	return v
}
func activityFixtureRules() []activityRule {
	return []activityRule{
		{Kind: "first", Threshold: 1, Amount: 50, Uses: 1, ExpiryDays: 30, Scene: "registration"},
		{Kind: "daily", Threshold: 1, Amount: 1, Uses: 1, ExpiryDays: 7, Stackable: true},
		{Kind: "streak", Threshold: 2, Amount: 3, Uses: 2, ExpiryDays: 15, Stackable: true},
		{Kind: "total", Threshold: 3, Amount: 5, Uses: 1, ExpiryDays: 30},
	}
}
func (f *activityTestFixture) configure(t *testing.T, enabled bool, secret string, rules []activityRule, want int) map[string]any {
	prior := f.call(t, "GET", "/api/admin/activity", f.adminToken, nil, 200)
	return f.call(t, "PUT", "/api/admin/activity", f.adminToken, gin.H{"enabled": enabled, "sitekey": "local-fixture-sitekey", "secret": secret, "rules": rules, "revision": prior["revision"]}, want)
}
func (f *activityTestFixture) check(t *testing.T, token, challenge string, want int) map[string]any {
	return f.call(t, "POST", "/api/activity/checkin", token, gin.H{"token": challenge}, want)
}
func activityAssertStats(t *testing.T, v map[string]any, streak, total, granted int, checked bool) {
	t.Helper()
	if v["streak"] != float64(streak) || v["total"] != float64(total) || v["checked_in"] != checked || len(v["granted"].([]any)) != granted {
		t.Fatalf("unexpected streak/total/check-in/award status: %v", v)
	}
}
func TestActivityPostgresContention(t *testing.T) {
	f := activityFixture(t, activityTestPostgres(t))
	if got := f.call(t, "GET", "/api/activity", f.oneToken, nil, 200); got["enabled"] != false || got["available"] != false {
		t.Fatal("new database unexpectedly enabled")
	}
	f.check(t, f.oneToken, "fixture-only-disabled", 503)
	f.call(t, "GET", "/api/admin/activity", f.oneToken, nil, 403)
	f.call(t, "PUT", "/api/admin/activity", f.oneToken, gin.H{"enabled": true}, 403)
	f.configure(t, true, "", activityFixtureRules(), 400)
	bad := append(activityFixtureRules(), activityFixtureRules()[0])
	f.configure(t, true, "local-fixture-secret", bad, 400)
	got := f.configure(t, true, "local-fixture-secret", activityFixtureRules(), 200)
	if got["secret_configured"] != true || strings.Contains(fmt.Sprint(got), "local-fixture-secret") {
		t.Fatal("secret not masked", got)
	}
	f.check(t, f.oneToken, "", 400)
	f.check(t, f.oneToken, "fixture-only-invalid", 400)
	f.check(t, f.oneToken, "fixture-only-invalid", 429)
	// Distinct legitimate synthetic tokens racing for the same user/day.
	var wg sync.WaitGroup
	granted := make(chan int, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, v := doJSON(f.router, "POST", "/api/activity/checkin", gin.H{"token": fmt.Sprintf("fixture-only-race-%d", i)}, "Authorization", "Bearer "+f.oneToken)
			if s != 200 {
				t.Errorf("concurrent checkin %d: %d %v", i, s, v)
				return
			}
			granted <- len(v["granted"].([]any))
		}(i)
	}
	wg.Wait()
	close(granted)
	n := 0
	for v := range granted {
		n += v
	}
	if n != 2 {
		t.Fatalf("same user/date issued %d rewards instead of two", n)
	}
	activityAssertStats(t, f.check(t, f.oneToken, "fixture-only-repeat", 200), 1, 1, 0, true)
	// Crossing midnight in Asia/Shanghai is a distinct day despite UTC date equality.
	f.clock = f.clock.Add(3 * time.Second)
	mid := f.check(t, f.oneToken, "fixture-only-midnight", 200)
	if mid["today"] != f.clock.In(time.FixedZone("UTC+08", 8*3600)).Format("2006-01-02") {
		t.Fatal(mid)
	}
	activityAssertStats(t, mid, 2, 2, 2, true)
	// Miss one entire calendar day; cumulative stays, consecutive restarts.
	f.clock = f.clock.AddDate(0, 0, 2)
	activityAssertStats(t, f.call(t, "GET", "/api/activity", f.oneToken, nil, 200), 0, 2, 0, false)
	activityAssertStats(t, f.check(t, f.oneToken, "fixture-only-missed", 200), 1, 3, 2, true)
	f.clock = f.clock.AddDate(0, 0, 1)
	activityAssertStats(t, f.check(t, f.oneToken, "fixture-only-streak-again", 200), 2, 4, 1, true)
	// A recognized milestone cannot mint again; all seven earned private coupons exist.
	var checkins []activityCheckin
	if e := f.db.Where("user_id=?", f.one.ID).Find(&checkins).Error; e != nil || len(checkins) != 4 {
		t.Fatal(e, checkins)
	}
	var count int64
	if e := f.db.Model(&activityReward{}).Where("user_id=?", f.one.ID).Count(&count).Error; e != nil || count != 7 {
		t.Fatal(e, count)
	}
	wallet := f.call(t, "GET", "/api/coupons/wallet", f.oneToken, nil, 200)
	if len(wallet["coupons"].([]any)) != 7 {
		t.Fatal(wallet)
	}
	for _, x := range wallet["coupons"].([]any) {
		card := x.(map[string]any)
		if card["discount_value"] == float64(50) && card["remaining"] != float64(1) {
			t.Fatal(card)
		}
		code, _ := card["code"].(string)
		if code != "" {
			s, _ := doJSON(f.router, "POST", "/api/coupons/redeem", gin.H{"code": code}, "Authorization", "Bearer "+f.twoToken)
			if s < 400 {
				t.Fatal("private activity reward redemption unexpectedly accepted")
			}
		}
	}
	price := 100.0
	root := models.RootDomain{Domain: "activity.example.test", Nameservers: "[]", Provider: "local", IsActive: true, IsFree: false, UseDefaultNameservers: true, PricePerYear: &price}
	if e := f.db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	if e := f.db.Model(&root).Update("is_free", false).Error; e != nil {
		t.Fatal(e)
	}
	var first activityReward
	if e := f.db.Where("user_id=? AND kind=?", f.one.ID, "first").Take(&first).Error; e != nil {
		t.Fatal(e)
	}
	req := gin.H{"root_domain_id": root.ID, "subdomain": "synthetic", "years": 1, "coupon_ids": []uint{first.CouponID}}
	quote := f.call(t, "POST", "/api/orders/calculate", f.oneToken, req, 200)
	if quote["final_price"] != 50.0 {
		t.Fatal("issued 50 NL coupon did not discount authoritative quote", quote)
	}
	f.call(t, "POST", "/api/orders/calculate", f.twoToken, req, 400)
	// Same token across distinct accounts: only one may pass reservation.
	f.clock = f.clock.AddDate(0, 0, 1)
	statuses := make(chan int, 2)
	for _, auth := range []string{f.oneToken, f.twoToken} {
		wg.Add(1)
		go func(auth string) {
			defer wg.Done()
			s, _ := doJSON(f.router, "POST", "/api/activity/checkin", gin.H{"token": "fixture-only-cross-user"}, "Authorization", "Bearer "+auth)
			statuses <- s
		}(auth)
	}
	wg.Wait()
	close(statuses)
	hits := map[int]int{}
	for s := range statuses {
		hits[s]++
	}
	if hits[200] != 1 || hits[429] != 1 {
		t.Fatal("cross-user challenge was not single-use", hits)
	}
	// Delayed verification while an administrator disables the feature.
	f.clock = f.clock.AddDate(0, 0, 1)
	started, release := make(chan struct{}), make(chan struct{})
	f.h.verify = func(context.Context, string, string, string, time.Time) error { close(started); <-release; return nil }
	status := make(chan int, 1)
	go func() {
		s, _ := doJSON(f.router, "POST", "/api/activity/checkin", gin.H{"token": "fixture-only-inflight"}, "Authorization", "Bearer "+f.oneToken)
		status <- s
	}()
	<-started
	f.configure(t, false, "", activityFixtureRules(), 200)
	close(release)
	if s := <-status; s != 409 {
		t.Fatalf("configuration change not detected: %d", s)
	}
	activityFixtureGitHub(t, f)
	f.call(t, "GET", "/api/admin/activity/github", f.oneToken, nil, 403)
	state := func(auth, purpose string) map[string]any {
		resp := f.call(t, "POST", "/api/activity/github/start", auth, gin.H{"purpose": purpose}, 200)
		target, err := url.Parse(resp["authorization_url"].(string))
		if err != nil || target.Host != "github.com" || target.Query().Get("code_challenge_method") != "S256" || target.Query().Get("scope") != "" || target.Query().Get("state") == "" {
			t.Fatal(resp)
		}
		return gin.H{"state": target.Query().Get("state"), "code": "fixture-browser-code"}
	}
	// Each account must link a unique stable GitHub identity even if two
	// authorization callbacks reach separate database connections concurrently.
	type outcome struct {
		auth string
		code int
		body map[string]any
	}
	results := make(chan outcome, 2)
	for _, auth := range []string{f.oneToken, f.twoToken} {
		input := state(auth, "bind")
		wg.Add(1)
		go func(auth string, input map[string]any) {
			defer wg.Done()
			s, v := doJSON(f.router, "POST", "/api/activity/github/finish", input, "Authorization", "Bearer "+auth)
			results <- outcome{auth, s, v}
		}(auth, input)
	}
	wg.Wait()
	close(results)
	winner := ""
	rejected := 0
	for v := range results {
		if v.code == 200 && v.body["bound"] == true {
			winner = v.auth
		} else if v.code == 409 {
			rejected++
		} else {
			t.Fatal(v)
		}
	}
	if rejected != 1 || winner == "" {
		t.Fatal("GitHub duplicate binding race unexpectedly succeeded")
	}
	// Binding itself does not award anything. Concurrent successful claim
	// callbacks from the verified owner can mint only one coupon.
	var awards int64
	if e := f.db.Model(&activityGitHubAward{}).Where("github_id = ?", 10101).Count(&awards).Error; e != nil || awards != 0 {
		t.Fatal(e, awards)
	}
	results = make(chan outcome, 2)
	payloads := []map[string]any{state(winner, "claim"), state(winner, "claim")}
	for _, input := range payloads {
		wg.Add(1)
		go func(input map[string]any) {
			defer wg.Done()
			s, v := doJSON(f.router, "POST", "/api/activity/github/finish", input, "Authorization", "Bearer "+winner)
			results <- outcome{winner, s, v}
		}(input)
	}
	wg.Wait()
	close(results)
	claims := map[string]int{}
	for v := range results {
		if v.code != 200 {
			t.Fatal(v)
		}
		claims[fmt.Sprint(v.body["status"])]++
	}
	if claims["claimed"] != 1 || claims["already_claimed"] != 1 {
		t.Fatal(claims)
	}
	for _, input := range payloads {
		f.call(t, "POST", "/api/activity/github/finish", winner, input, 400)
	}
	if e := f.db.Model(&activityGitHubAward{}).Where("github_id = ?", 10101).Count(&awards).Error; e != nil || awards != 1 {
		t.Fatal(e, awards)
	}

}
