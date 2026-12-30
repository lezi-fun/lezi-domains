package handler

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"opendomain/internal/models"
)

func TestCouponScopeNoxcPN(t *testing.T) {
	c := &models.Coupon{Code: "NOXCPN"}
	if err := couponScopeError(c, "noxc.uk", 10, false); err != nil {
		t.Fatalf("noxc.uk 10y should pass: %v", err)
	}
	if err := couponScopeError(c, "v-1.top", 10, false); err != nil {
		t.Fatalf("v-1.top 10y should pass: %v", err)
	}
	for _, tc := range []struct {
		root     string
		years    int
		lifetime bool
	}{
		{"feok.uk", 10, false},
		{"fj.kg", 10, false},
		{"noxc.uk", 1, false},
		{"noxc.uk", 0, true},
	} {
		if err := couponScopeError(c, tc.root, tc.years, tc.lifetime); err == nil {
			t.Fatalf("%s years=%d lifetime=%v should be rejected", tc.root, tc.years, tc.lifetime)
		}
	}
	other := &models.Coupon{Code: "MEETLEZIDOMAIN"}
	if err := couponScopeError(other, "feok.uk", 1, false); err != nil {
		t.Fatalf("other coupons unaffected: %v", err)
	}
}

// MEETLEZIDOMAIN 仅限新注册：续费拒绝（大小写不敏感），其他码续费不受影响。
func TestCouponRenewalMeetLeziDomain(t *testing.T) {
	if err := couponRenewalError(&models.Coupon{Code: "MEETLEZIDOMAIN"}); err == nil {
		t.Fatal("MEETLEZIDOMAIN renewal should be rejected")
	}
	lower := " meetlezidomain "
	if err := couponCodeRenewalError(&lower); err == nil {
		t.Fatal("lowercase meetlezidomain renewal should be rejected")
	}
	for _, code := range []string{"NOXCPN", "RENEW10", ""} {
		c := code
		if err := couponCodeRenewalError(&c); err != nil {
			t.Fatalf("coupon %q renewal should pass: %v", code, err)
		}
	}
	if err := couponRenewalError(nil); err != nil {
		t.Fatalf("nil coupon should pass: %v", err)
	}
	if err := couponCodeRenewalError(nil); err != nil {
		t.Fatalf("nil code should pass: %v", err)
	}
}

// 续费用 MEETLEZIDOMAIN 被拒且到期不变、不建单；其他码续费与新注册用码仍可。
func TestRenewalMeetCouponRejectedNewRegistrationAllowed(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.Coupon{}, &models.CouponUsage{}, &models.CouponClaim{}, &models.OrderCouponLine{}, &models.Order{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	price, lifetime := 50.0, 500.0
	root := &models.RootDomain{
		Domain: "feok.uk", IsActive: true, IsFree: false,
		PricePerYear: &price, LifetimePrice: &lifetime,
		MinUserLevel: "normal", MinLength: 3, MaxLength: 63,
		Nameservers: `["ns1.example.com"]`, UseDefaultNameservers: true,
	}
	if err := db.Create(root).Error; err != nil {
		t.Fatalf("create root: %v", err)
	}
	// IsFree 默认 true，GORM 插入时会跳过 false，强制改为付费后缀。
	if err := db.Model(root).Update("is_free", false).Error; err != nil {
		t.Fatalf("set paid root: %v", err)
	}
	owner := createTestUser(t, db, "renewcoupon@example.com", true)
	expiry := time.Now().AddDate(1, 0, 0)
	domain := &models.Domain{
		UserID: owner.ID, RootDomainID: root.ID, Subdomain: "held",
		FullDomain: "held.feok.uk", Status: "active",
		RegisteredAt: time.Now(), ExpiresAt: expiry, UseDefaultNameservers: true,
	}
	if err := db.Create(domain).Error; err != nil {
		t.Fatalf("create domain: %v", err)
	}
	ids := map[string]uint{}
	for _, tc := range []struct {
		code  string
		value float64
	}{{"MEETLEZIDOMAIN", 200}, {"RENEW10", 10}} {
		v := tc.value
		c := &models.Coupon{
			Code: tc.code, DiscountType: "fixed", DiscountValue: &v,
			ValidFrom: time.Now().Add(-time.Hour), IsActive: true, IsReusable: true,
		}
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("create coupon %s: %v", tc.code, err)
		}
		ids[tc.code] = c.ID
		if err := db.Create(&models.CouponClaim{UserID: owner.ID, CouponID: c.ID, ClaimedAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
		// GORM skips zero-value bools with defaults; force the flags on.
		db.Model(c).Updates(map[string]interface{}{"is_active": true, "is_reusable": true})
	}

	r := gin.New()
	r.Use(withUser(owner.ID))
	r.POST("/domains/:id/renew", NewDomainHandler(db, testConfig()).RenewDomain)
	r.POST("/orders", NewOrderHandler(db, testConfig()).CreateOrder)

	// 续费叠加：拒绝、到期不变、无订单
	code, body := doJSON(r, "POST", fmt.Sprintf("/domains/%d/renew", domain.ID),
		gin.H{"years": 4, "coupon_ids": []uint{ids["MEETLEZIDOMAIN"]}})
	if code != http.StatusBadRequest {
		t.Fatalf("renew with MEETLEZIDOMAIN = %d %v, want 400", code, body)
	}
	var saved models.Domain
	if err := db.First(&saved, domain.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !saved.ExpiresAt.Equal(expiry) {
		t.Fatalf("expiry changed to %v, want %v", saved.ExpiresAt, expiry)
	}
	var orders int64
	db.Model(&models.Order{}).Count(&orders)
	if orders != 0 {
		t.Fatalf("orders = %d, want 0 after rejected renewal", orders)
	}

	// 其他优惠码续费仍可（建待付单）
	code, body = doJSON(r, "POST", fmt.Sprintf("/domains/%d/renew", domain.ID),
		gin.H{"years": 4, "coupon_ids": []uint{ids["RENEW10"]}})
	if code != http.StatusOK || body["final_price"] != 190.0 {
		t.Fatalf("renew with RENEW10 = %d %v, want 200 final 190", code, body)
	}

	// 新注册仍可用 MEETLEZIDOMAIN（4 年全免）
	code, body = doJSON(r, "POST", "/orders", gin.H{
		"subdomain": "fresh", "root_domain_id": root.ID, "years": 4,
		"coupon_ids": []uint{ids["MEETLEZIDOMAIN"]},
	})
	if code != http.StatusCreated {
		t.Fatalf("new registration with MEETLEZIDOMAIN = %d %v, want 201", code, body)
	}
	order := body["order"].(map[string]interface{})
	if order["final_price"] != 0.0 || order["discount_amount"] != 200.0 {
		t.Fatalf("new order pricing = %v, want final 0 discount 200", order)
	}
}
