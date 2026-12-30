package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	wire "opendomain/internal/paymentwire"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

const maxSelectedCoupons = 12

var errWallet = errors.New("coupon wallet")

func walletErr(s string) error { return fmt.Errorf("%w: %s", errWallet, s) }
func walletFailure(c *gin.Context, e error) {
	if errors.Is(e, errWallet) {
		bad(c, 400, strings.TrimPrefix(e.Error(), "coupon wallet: "))
		return
	}
	bad(c, 500, "Coupon service unavailable; please retry")
}
func rulesFor(c models.Coupon) models.CouponRules {
	if c.Rules == nil {
		return models.CouponRules{}
	}
	return *c.Rules
}
func limitPer(c models.Coupon) int {
	if c.DiscountType == "quota_increase" || !c.IsReusable {
		return 1
	}
	return rulesFor(c).PerUser
}
func valueValid(c models.Coupon) bool {
	if c.DiscountType == "quota_increase" {
		return c.QuotaIncrease > 0
	}
	if c.DiscountType != "percentage" && c.DiscountType != "fixed" || c.DiscountValue == nil {
		return false
	}
	v := *c.DiscountValue
	return v > 0 && v <= 99999999.99 && !math.IsNaN(v) && !math.IsInf(v, 0) && (c.DiscountType != "percentage" || v <= 100) && math.Abs(v*100-math.Round(v*100)) < 0.00001
}
func adminCouponRules(c models.Coupon) error {
	r := rulesFor(c)
	if !valueValid(c) || c.MaxUses < 0 || r.PerUser < 0 || r.MaxClaims < 0 || r.Years < 0 || r.Years > 10 || c.ValidUntil != nil && !c.ValidUntil.After(c.ValidFrom) {
		return walletErr("Invalid discount, usage limit, or validity period")
	}
	if r.Scene != "" && r.Scene != "registration" && r.Scene != "renewal" || r.Term != "" && r.Term != "annual" && r.Term != "lifetime" || r.Term == "lifetime" && r.Years != 0 {
		return walletErr("Invalid usage scenario or term")
	}
	if c.DiscountType == "quota_increase" && (r.Stackable || r.PerUser > 1 || r.Scene != "" || r.Term != "" || r.Years != 0 || len(r.Suffixes)+len(r.Providers) > 0) {
		return walletErr("Quota coupons grant account quota once and cannot be stacked at checkout")
	}
	if !c.IsReusable && r.PerUser > 1 {
		return walletErr("Enable reusable to allow more than one use per user")
	}
	for _, list := range [][]string{r.Suffixes, r.Providers} {
		if len(list) > 128 {
			return walletErr("Too many restrictions")
		}
		for _, x := range list {
			if x == "" || len(x) > 253 || strings.ContainsAny(x, " ,\t\n\r") {
				return walletErr("Invalid suffix or provider")
			}
		}
	}
	return nil
}
func campaignOpen(c models.Coupon, now time.Time) bool {
	return c.IsActive && !now.Before(c.ValidFrom) && (c.ValidUntil == nil || now.Before(*c.ValidUntil))
}

type couponStats struct {
	Used        int64  `json:"used"`
	Reserved    int64  `json:"reserved"`
	AllReserved int64  `json:"-"`
	Remaining   *int64 `json:"remaining"`
}
type walletCard struct {
	*models.CouponResponse
	couponStats
	Available bool `json:"available"`
}

func statsFor(db *gorm.DB, c models.Coupon, uid uint) (v couponStats, err error) {
	if err = db.Model(&models.CouponUsage{}).Where("coupon_id=? AND user_id=?", c.ID, uid).Count(&v.Used).Error; err != nil {
		return
	}
	var totals struct {
		Personal int64
		Global   int64
	}
	err = db.Model(&models.OrderCouponLine{}).Select("COALESCE(SUM(CASE WHEN user_id=? THEN 1 ELSE 0 END),0) AS personal, COUNT(*) AS global", uid).Where("coupon_id=? AND state=?", c.ID, "reserved").Scan(&totals).Error
	if err != nil {
		return
	}
	v.Reserved = totals.Personal
	v.AllReserved = totals.Global
	v.setRemaining(c)
	return
}
func (v *couponStats) setRemaining(c models.Coupon) {
	if lim := limitPer(c); lim > 0 {
		n := int64(lim) - v.Used - v.Reserved
		v.Remaining = &n
	}
	if c.MaxUses > 0 {
		n := int64(c.MaxUses-c.UsedCount) - v.AllReserved
		if v.Remaining == nil || *v.Remaining > n {
			v.Remaining = &n
		}
	}
	if v.Remaining != nil && *v.Remaining < 0 {
		*v.Remaining = 0
	}
}
func eligible(c models.Coupon, root *models.RootDomain, scene string, years int, life bool) error {
	if c.DiscountType == "quota_increase" || !valueValid(c) {
		return walletErr("This coupon cannot discount an order")
	}
	if scene == "renewal" {
		if e := couponRenewalError(&c); e != nil {
			return walletErr(e.Error())
		}
	}
	if e := couponScopeError(&c, root.Domain, years, life); e != nil {
		return walletErr(e.Error())
	}
	r := rulesFor(c)
	match := func(ls []string, x string) bool {
		if len(ls) == 0 {
			return true
		}
		for _, s := range ls {
			if strings.EqualFold(s, x) {
				return true
			}
		}
		return false
	}
	if r.Scene != "" && scene != r.Scene || r.Years > 0 && (life || years != r.Years) || r.Term == "lifetime" && !life || r.Term == "annual" && life || !match(r.Suffixes, root.Domain) || !match(r.Providers, root.Provider) {
		return walletErr("Coupon is not valid for this order")
	}
	return nil
}
func (h *CouponHandler) Wallet(c *gin.Context) {
	uid, ok := middleware.GetUserID(c)
	if !ok {
		bad(c, 401, "Unauthorized")
		return
	}
	db := h.db.WithContext(c.Request.Context())
	var cs []models.Coupon
	if e := db.Model(&models.Coupon{}).Joins("JOIN coupon_claims w ON w.coupon_id=coupons.id AND w.user_id=?", uid).Order("w.claimed_at DESC,coupons.id").Find(&cs).Error; e != nil {
		walletFailure(c, e)
		return
	}
	// Group once per account, not once per coupon in a large wallet.
	type countRow struct {
		CouponID uint
		N        int64
		Personal int64
	}
	var used, held []countRow
	if len(cs) > 0 {
		if e := db.Model(&models.CouponUsage{}).Select("coupon_id,COUNT(*) AS n").Where("user_id=?", uid).Group("coupon_id").Scan(&used).Error; e != nil {
			walletFailure(c, e)
			return
		}
		if e := db.Model(&models.OrderCouponLine{}).Select("coupon_id,COUNT(*) AS n,SUM(CASE WHEN user_id=? THEN 1 ELSE 0 END) AS personal", uid).Where("state='reserved' AND coupon_id IN (SELECT coupon_id FROM coupon_claims WHERE user_id=?)", uid).Group("coupon_id").Scan(&held).Error; e != nil {
			walletFailure(c, e)
			return
		}
	}
	stats := map[uint]couponStats{}
	for _, v := range used {
		stats[v.CouponID] = couponStats{Used: v.N}
	}
	for _, v := range held {
		s := stats[v.CouponID]
		s.Reserved = v.Personal
		s.AllReserved = v.N
		stats[v.CouponID] = s
	}
	cards := make([]walletCard, 0, len(cs))
	now := timeutil.Now()
	for _, x := range cs {
		s := stats[x.ID]
		s.setRemaining(x)
		cards = append(cards, walletCard{x.ToResponse(), s, campaignOpen(x, now) && (s.Remaining == nil || *s.Remaining > 0)})
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"coupons": cards})
}
func (h *CouponHandler) Redeem(c *gin.Context) {
	uid, ok := middleware.GetUserID(c)
	if !ok {
		bad(c, 401, "Unauthorized")
		return
	}
	var req models.CouponApplyRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if c.ShouldBindJSON(&req) != nil || len(req.Code) > 50 {
		bad(c, 400, "Invalid coupon code")
		return
	}
	var already, quota bool
	var newQuota int
	now := timeutil.Now()
	e := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var x models.Coupon
		e := tx.Clauses(rowLock).Where("code=?", strings.ToUpper(strings.TrimSpace(req.Code))).Take(&x).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			return walletErr("Coupon not found")
		}
		if e != nil {
			return e
		}
		var claims int64
		if e = tx.Model(&models.CouponClaim{}).Where("user_id=? AND coupon_id=?", uid, x.ID).Count(&claims).Error; e != nil {
			return e
		}
		if claims > 0 {
			already = true
			return nil
		}
		if x.ActivitySource != "" {
			return walletErr("Coupon not found")
		}
		if !campaignOpen(x, now) || !valueValid(x) {
			return walletErr("Coupon is inactive, not yet valid or expired")
		}
		if cap := rulesFor(x).MaxClaims; cap > 0 {
			if e = tx.Model(&models.CouponClaim{}).Where("coupon_id=?", x.ID).Count(&claims).Error; e != nil {
				return e
			}
			if claims >= int64(cap) {
				return walletErr("All claims have been redeemed")
			}
		}
		s, e := statsFor(tx, x, uid)
		if e != nil {
			return e
		}
		if s.Remaining != nil && *s.Remaining == 0 {
			return walletErr("No uses remaining")
		}
		if e = tx.Create(&models.CouponClaim{CouponID: x.ID, UserID: uid, ClaimedAt: now}).Error; e != nil {
			return e
		}
		if x.DiscountType != "quota_increase" {
			return nil
		}
		quota = true
		if e = tx.Model(&models.Coupon{}).Where("id=?", x.ID).UpdateColumn("used_count", gorm.Expr("used_count+1")).Error; e != nil {
			return e
		}
		res := tx.Model(&models.User{}).Where("id=?", uid).UpdateColumn("domain_quota", gorm.Expr("domain_quota+?", x.QuotaIncrease))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if e = tx.Create(&models.CouponUsage{CouponID: x.ID, UserID: uid, UsedAt: now, BenefitApplied: fmt.Sprintf("Domain quota +%d", x.QuotaIncrease)}).Error; e != nil {
			return e
		}
		return tx.Model(&models.User{}).Select("domain_quota").Where("id=?", uid).Scan(&newQuota).Error
	})
	if e != nil {
		walletFailure(c, e)
		return
	}
	c.JSON(200, gin.H{"already_claimed": already, "quota_applied": quota, "new_quota": newQuota})
}

// calculateWallet reads selected campaigns in ID order (global lock order), then
// applies percentages before fixed discounts in ascending ID order within type.
// All arithmetic after decoding DECIMAL(10,2) is in integer hundredths.
func calculateWallet(tx *gorm.DB, uid uint, ids []uint, root *models.RootDomain, scene string, years int, life bool, base int64, lock bool) ([]models.OrderCouponLine, int64, error) {
	if len(ids) == 0 {
		return nil, base, nil
	}
	if len(ids) > maxSelectedCoupons || base <= 0 {
		return nil, 0, walletErr("Choose up to 12 coupons for a paid order")
	}
	sorted := append([]uint(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var campaigns []models.Coupon
	for i, id := range sorted {
		if id == 0 || i > 0 && id == sorted[i-1] {
			return nil, 0, walletErr("Duplicate or invalid coupon")
		}
		var x models.Coupon
		q := tx
		if lock {
			q = q.Clauses(rowLock)
		}
		if e := q.Where("id=? AND discount_type IN ('percentage','fixed') AND EXISTS (SELECT 1 FROM coupon_claims w WHERE w.coupon_id=coupons.id AND w.user_id=?)", id, uid).Take(&x).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				return nil, 0, walletErr("Redeem this coupon in your wallet first")
			}
			return nil, 0, e
		}
		if !campaignOpen(x, timeutil.Now()) {
			return nil, 0, walletErr("Coupon is inactive, not yet valid or expired")
		}
		if len(ids) > 1 && !rulesFor(x).Stackable {
			return nil, 0, walletErr("A selected coupon can only be used on its own")
		}
		if e := eligible(x, root, scene, years, life); e != nil {
			return nil, 0, e
		}
		st, e := statsFor(tx, x, uid)
		if e != nil {
			return nil, 0, e
		}
		if st.Remaining != nil && *st.Remaining == 0 {
			return nil, 0, walletErr("No uses remaining; check your pending orders")
		}
		campaigns = append(campaigns, x)
	}
	sort.SliceStable(campaigns, func(i, j int) bool {
		return campaigns[i].DiscountType == "percentage" && campaigns[j].DiscountType != "percentage"
	})
	remaining := base
	out := make([]models.OrderCouponLine, 0, len(ids))
	for _, x := range campaigns {
		v := int64(math.Round(*x.DiscountValue * 100))
		d := v
		if x.DiscountType == "percentage" {
			d = (remaining*v + 5000) / 10000
		}
		if d > remaining {
			d = remaining
		}
		if d <= 0 {
			return nil, 0, walletErr("Remove the coupon that adds no discount")
		}
		remaining -= d
		out = append(out, models.OrderCouponLine{CouponID: x.ID, UserID: uid, Code: x.Code, DiscountMinor: d, State: "reserved"})
	}
	return out, remaining, nil
}
func createWalletOrder(tx *gorm.DB, o *models.Order, ids []uint, root *models.RootDomain, scene string, expected *int64, configs ...*config.Config) error {
	base := int64(math.Round(o.BasePrice * 100))
	if base < 0 || base > 9999999999 {
		return walletErr("Price is outside the supported range")
	}
	lines, rem, e := calculateWallet(tx, o.UserID, ids, root, scene, o.Years, o.IsLifetime, base, true)
	if e != nil {
		return e
	}
	if len(lines) > 0 && len(configs) > 0 {
		if e := compatibleWalletPayment(tx, configs[0], rem); e != nil {
			return e
		}
	}
	if expected != nil && *expected != rem {
		return walletErr("The quote changed; review the new total")
	}
	o.BasePrice = float64(base) / 100
	o.FinalPrice = float64(rem) / 100
	o.DiscountAmount = float64(base-rem) / 100
	o.WalletCheckout = len(lines) > 0
	if e = tx.Create(o).Error; e != nil {
		return e
	}
	if len(lines) == 0 {
		return nil
	}
	for i := range lines {
		lines[i].OrderID = o.ID
	}
	return tx.Create(&lines).Error
}

// Called only inside a transaction that has locked and fulfilled this order.
func settleWallet(tx *gorm.DB, o *models.Order) error {
	if !o.WalletCheckout {
		return nil
	}
	var ls []models.OrderCouponLine
	if e := tx.Where("order_id=? AND user_id=?", o.ID, o.UserID).Order("coupon_id").Find(&ls).Error; e != nil {
		return e
	}
	if len(ls) == 0 {
		return walletErr("Missing coupon reservation")
	}
	for _, l := range ls {
		if l.State != "reserved" {
			return walletErr("Order coupon is no longer reserved")
		}
		r := tx.Model(&models.Coupon{}).Where("id=?", l.CouponID).UpdateColumn("used_count", gorm.Expr("used_count+1"))
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		if e := tx.Create(&models.CouponUsage{CouponID: l.CouponID, UserID: o.UserID, DomainID: o.DomainID, UsedAt: timeutil.Now(), BenefitApplied: fmt.Sprintf("%s: -%.2f", o.OrderNumber, float64(l.DiscountMinor)/100)}).Error; e != nil {
			return e
		}
	}
	return tx.Model(&models.OrderCouponLine{}).Where("order_id=? AND state='reserved'", o.ID).Update("state", "used").Error
}

// Never recycle a coupon from a payment that might have crossed the gateway.
// Serialized with both payment routes by the parent order lock.
func releaseSafe(tx *gorm.DB, o *models.Order) error {
	if !o.WalletCheckout {
		return nil
	}
	var n int64
	if e := tx.Model(&adapterRoute{}).Where("order_id=?", o.ID).Count(&n).Error; e != nil {
		return e
	}
	if n > 0 {
		return nil
	}
	if e := tx.Model(&models.Payment{}).Where("order_id=? AND status <> 'failed'", o.ID).Count(&n).Error; e != nil {
		return e
	}
	if n > 0 {
		return nil
	}
	return tx.Model(&models.OrderCouponLine{}).Where("order_id=? AND state='reserved'", o.ID).Update("state", "released").Error
}
func (h *OrderHandler) SweepWallet(ctx context.Context) error {
	return h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var os []models.Order
		q := tx.Where("wallet_checkout=? AND expires_at<=? AND status IN ? AND EXISTS (SELECT 1 FROM order_coupon_lines l WHERE l.order_id=orders.id AND l.state='reserved') AND NOT EXISTS (SELECT 1 FROM adapter_routes r WHERE r.order_id=orders.id) AND NOT EXISTS (SELECT 1 FROM payments p WHERE p.order_id=orders.id AND p.status <> 'failed')", true, timeutil.Now(), []string{"pending", "expired", "cancelled"}).Order("id").Limit(128)
		if tx.Dialector.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		if e := q.Find(&os).Error; e != nil {
			return e
		}
		for _, o := range os {
			if o.Status == "pending" {
				if e := tx.Model(&o).Update("status", "expired").Error; e != nil {
					return e
				}
			}
			if e := releaseSafe(tx, &o); e != nil {
				return e
			}
		}
		return nil
	})
}
func (h *OrderHandler) StartWalletExpiry(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		_ = h.SweepWallet(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func wholeEnergy(n float64) bool { return n == math.Trunc(n) }

var walletKeyPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{16,64}$")

// Request keys identify the same click after a lost HTTP response. Store only
// a digest of the original input, never additional copies of registrar fields.
func walletIntent(payload any) string {
	b, _ := json.Marshal(payload)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func existingWalletOrder(tx *gorm.DB, uid uint, key, hash string, lock bool) (*models.Order, error) {
	if key == "" {
		return nil, nil
	}
	if !walletKeyPattern.MatchString(key) {
		return nil, walletErr("Invalid order request key")
	}
	if lock {
		var u models.User
		if e := tx.Clauses(rowLock).Select("id").Take(&u, uid).Error; e != nil {
			return nil, e
		}
	}
	var existing models.Order
	e := tx.Where("user_id=? AND wallet_request_key=?", uid, key).Take(&existing).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if existing.WalletRequestHash != hash {
		return nil, walletErr("Order request key was already used for a different selection")
	}
	return &existing, nil
}

// A legacy integer-only gateway must never receive a truncated order amount.
// Check available cash adapters before reserving an otherwise unpayable coupon.
func compatibleWalletPayment(db *gorm.DB, cfg *config.Config, minor int64) error {
	if minor == 0 || minor%100 == 0 || cfg == nil || cfg.Payment.NodelocPaymentID == "" || cfg.Payment.NodelocSecretKey == "" {
		return nil
	}
	if plugins.CanEncrypt(cfg) {
		var ms []adapterMerchant
		if e := db.Where("enabled=?", true).Order("id").Limit(50).Find(&ms).Error; e != nil {
			return e
		}
		for _, m := range ms {
			if _, e := wire.Quote(float64(minor)/100, m.RateNum, m.RateDen); e == nil {
				return nil
			}
		}
	}
	return walletErr("This selection leaves a fractional energy total. No enabled method supports that amount; choose a different coupon.")
}
