package handler

import (
	"testing"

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
