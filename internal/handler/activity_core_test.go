package handler

import (
	"errors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"opendomain/internal/models"
	"strings"
	"testing"
	"time"
)

func TestActivityCoreCalendarAndMilestones(t *testing.T) {
	before := time.Date(2026, 12, 30, 15, 59, 59, 0, time.UTC)
	after := before.Add(time.Second)
	if activityDay(before) != "2026-12-30" || activityDay(after) != "2026-12-31" || activityPreviousDay(after) != "2026-12-30" {
		t.Fatal("local day boundary")
	}
	rules := []activityRule{{Kind: "daily", Threshold: 1, Amount: 1, Uses: 1, ExpiryDays: 1}, {Kind: "first", Threshold: 1, Amount: 50, Uses: 1, ExpiryDays: 30}, {Kind: "streak", Threshold: 7, Amount: 5, Uses: 1, ExpiryDays: 30}, {Kind: "total", Threshold: 30, Amount: 20, Uses: 1, ExpiryDays: 30}}
	if err := validateActivityRules(rules); err != nil {
		t.Fatal(err)
	}
	check := activityCheckin{Day: "2026-12-31", Streak: 6, Total: 30}
	for i, want := range []string{"daily:2026-12-31", "", "", "total:30"} {
		if got := activityRuleEvent(rules[i], check); got != want {
			t.Fatalf("rule %d: %q != %q", i, got, want)
		}
	}
	check.Streak++
	if got := activityRuleEvent(rules[2], check); got != "streak:7" {
		t.Fatal(got)
	}
	if validateActivityRules(append(rules, rules[0])) == nil {
		t.Fatal("duplicate rule accepted")
	}
	for _, r := range []activityRule{
		{Kind: "daily", Threshold: 2, Amount: 1, Uses: 1, ExpiryDays: 1},
		{Kind: "streak", Threshold: 0, Amount: 1, Uses: 1, ExpiryDays: 1},
		{Kind: "daily", Threshold: 1, Amount: .001, Uses: 1, ExpiryDays: 1},
		{Kind: "daily", Threshold: 1, Amount: 1, Uses: 0, ExpiryDays: 1},
		{Kind: "daily", Threshold: 1, Amount: 1, Uses: 1, ExpiryDays: 0},
		{Kind: "daily", Threshold: 1, Amount: 1, Uses: 1, ExpiryDays: 1, Scene: "other"},
	} {
		if validateActivityRules([]activityRule{r}) == nil {
			t.Fatalf("invalid rule accepted: %+v", r)
		}
	}
}

func TestActivityCorePrivateCouponAndAttemptLedger(t *testing.T) {
	f := newWalletFixture(t, false)
	if err := f.db.AutoMigrate(&activityChallenge{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	r := activityRule{Kind: "first", Threshold: 1, Amount: 50, Uses: 1, ExpiryDays: 30, Scene: "registration"}
	// If an enclosing business transaction fails, both the coupon and its claim roll back.
	var discarded uint
	forced := errors.New("fixture transaction rejected")
	if e := f.db.Transaction(func(tx *gorm.DB) error {
		var err error
		discarded, err = mintActivityCoupon(tx, f.u.ID, "First check-in", r, now)
		if err != nil {
			return err
		}
		return forced
	}); !errors.Is(e, forced) {
		t.Fatal(e)
	}
	var n int64
	if e := f.db.Model(&models.Coupon{}).Where("id=?", discarded).Count(&n).Error; e != nil || n != 0 {
		t.Fatal(e, n)
	}
	var id uint
	if e := f.db.Transaction(func(tx *gorm.DB) error {
		var err error
		id, err = mintActivityCoupon(tx, f.u.ID, "First check-in", r, now)
		return err
	}); e != nil {
		t.Fatal(e)
	}
	var x models.Coupon
	if e := f.db.First(&x, id).Error; e != nil {
		t.Fatal(e)
	}
	if x.ActivitySource != "first" || len(x.Code) > 50 || x.DiscountValue == nil || *x.DiscountValue != 50 || x.MaxUses != 1 || x.Rules.Scene != "registration" || !x.ValidUntil.Equal(now.AddDate(0, 0, 30)) {
		t.Fatal("wrong minted coupon")
	}
	checkHTTP(t, f.other, "POST", "/api/coupons/redeem", gin.H{"code": x.Code}, 400)
	// Legacy public campaigns are determined by their provenance, never by code text.
	legacy := f.campaign(t, activityCouponPrefix+"DEMO", "fixed", 1, 0, models.CouponRules{})
	checkHTTP(t, f.other, "POST", "/api/coupons/redeem", gin.H{"code": legacy.Code}, 200)
	admin := checkHTTP(t, f.router, "GET", "/api/admin/coupons", nil, 200)
	campaigns := admin["coupons"].([]any)
	if len(campaigns) != 1 || campaigns[0].(map[string]any)["code"] != legacy.Code {
		t.Fatal("private reward leaked into admin campaign listing", admin)
	}
	wallet := checkHTTP(t, f.router, "GET", "/api/coupons/wallet", nil, 200)
	if wallet["coupons"].([]any)[0].(map[string]any)["activity_source"] != "first" {
		t.Fatal("activity provenance not exposed to owner", wallet)
	}
	v := checkHTTP(t, f.router, "POST", "/api/coupons/redeem", gin.H{"code": x.Code}, 200)
	if v["already_claimed"] != true {
		t.Fatal(v)
	}
	if e := reserveActivityChallenge(f.db, f.u.ID, "fixture-hash", now); e != nil {
		t.Fatal(e)
	}
	if e := reserveActivityChallenge(f.db, f.v.ID, "fixture-hash", now); !errors.Is(e, errActivityReplay) {
		t.Fatal("cross-user replay accepted", e)
	}
	for i := 0; i < 11; i++ {
		if e := reserveActivityChallenge(f.db, f.u.ID, strings.Repeat("a", i+1), now); e != nil {
			t.Fatal(e)
		}
	}
	if e := reserveActivityChallenge(f.db, f.u.ID, "overflow", now); !errors.Is(e, errActivityReplay) {
		t.Fatal("rate limit not enforced", e)
	}
	if e := reserveActivityChallenge(f.db, f.u.ID, "after-expiry", now.Add(16*time.Minute)); e != nil {
		t.Fatal(e)
	}
	if e := f.db.Model(&activityChallenge{}).Count(&n).Error; e != nil || n != 1 {
		t.Fatal("expired challenge not pruned", e, n)
	}
}

func TestActivityCoreConfigurationCAS(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&activityConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&activityConfig{ID: 1, Rules: []activityRule{}}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.FrontendURL = "https://feok.test"
	cfg.PluginEncryptionKey = strings.Repeat("fixture-activity-secret-", 4)
	h := NewActivityHandler(db, cfg)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_id", uint(1)); c.Set("is_admin", true); c.Next() })
	r.GET("/admin/activity", h.AdminGet)
	r.PUT("/admin/activity", h.AdminPut)
	got := checkHTTP(t, r, "GET", "/admin/activity", nil, 200)
	if got["revision"] != float64(0) {
		t.Fatal(got)
	}
	original := gin.H{"enabled": true, "sitekey": "fixture-key", "secret": "fixture-secret", "rules": []activityRule{{Kind: "daily", Threshold: 1, Amount: 1, Uses: 1, ExpiryDays: 7}}, "revision": got["revision"]}
	got = checkHTTP(t, r, "PUT", "/admin/activity", original, 200)
	if got["revision"] != float64(1) || got["enabled"] != true {
		t.Fatal(got)
	}
	// Admin B disables the program while admin A still has the enabled draft.
	disable := gin.H{"enabled": false, "sitekey": "fixture-key", "rules": original["rules"], "revision": got["revision"]}
	got = checkHTTP(t, r, "PUT", "/admin/activity", disable, 200)
	if got["revision"] != float64(2) || got["enabled"] != false {
		t.Fatal(got)
	}
	original["revision"] = float64(1)
	checkHTTP(t, r, "PUT", "/admin/activity", original, 409)
	delete(original, "revision")
	checkHTTP(t, r, "PUT", "/admin/activity", original, 409)
	got = checkHTTP(t, r, "GET", "/admin/activity", nil, 200)
	if got["revision"] != float64(2) || got["enabled"] != false || got["secret_configured"] != true {
		t.Fatal("stale admin draft changed configuration", got)
	}
}
