package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"io"
	"net/http"
	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	wire "opendomain/internal/paymentwire"
	"opendomain/pkg/crypto"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var errAdapter = errors.New("payment operation unavailable")
var errConflict = errors.New("payment route or order changed")
var rowLock = clause.Locking{Strength: "UPDATE"}

type adapterMerchant struct {
	ID        uint   `gorm:"primaryKey" json:"id"`
	PluginID  string `json:"plugin_id"`
	Digest    string `json:"digest"`
	Title     string `json:"title"`
	Merchant  string `json:"merchant"`
	Currency  string `json:"currency"`
	RateNum   int64  `json:"rate_num"`
	RateDen   int64  `json:"rate_den"`
	Enabled   bool   `json:"enabled"`
	Encrypted string `json:"-"`
}
type adapterRoute struct {
	OrderID uint `gorm:"primaryKey;autoIncrement:false"`
	Method  string
}
type adapterAttempt struct {
	OrderID       uint `gorm:"primaryKey;autoIncrement:false"`
	MethodID      uint
	Reference     string
	Frozen        string
	AmountMinor   int64
	State         string
	TransactionID string
	CheckoutURL   string
	FundsReceived bool
	LastQueryAt   *time.Time
	CreatedAt     time.Time
}
type adapterReceipt struct {
	Identity string `gorm:"primaryKey"`
	OrderID  uint
}

func (adapterMerchant) TableName() string { return "adapter_merchants" }
func (adapterRoute) TableName() string    { return "adapter_routes" }
func (adapterAttempt) TableName() string  { return "adapter_attempts" }
func (adapterReceipt) TableName() string  { return "adapter_receipts" }
func bounded(c *gin.Context, out any) bool {
	r := http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	b, e := io.ReadAll(r)
	return e == nil && wire.Decode(b, out) == nil
}
func bad(c *gin.Context, n int, s string) { c.JSON(n, gin.H{"error": s}) }
func identity(s ...string) string {
	b, _ := json.Marshal(s)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func contextOf(m adapterMerchant) string {
	return identity(m.PluginID, m.Digest, m.Merchant, m.Currency, strconv.FormatInt(m.RateNum, 10), strconv.FormatInt(m.RateDen, 10))
}
func cashKey(cfg *config.Config, m adapterMerchant) (string, error) {
	if !plugins.CanEncrypt(cfg) {
		return "", errAdapter
	}
	v, e := crypto.Decrypt(m.Encrypted, cfg.PluginEncryptionKey)
	p := contextOf(m) + "\n"
	if e != nil || !strings.HasPrefix(v, p) || len(v)-len(p) < 32 {
		return "", errAdapter
	}
	return v[len(p):], nil
}
func (h *PaymentHandler) AdapterAdminList(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var ms []adapterMerchant
	if h.db.Order("id DESC").Limit(250).Find(&ms).Error != nil {
		bad(c, 503, "Payment settings unavailable")
		return
	}
	c.JSON(200, gin.H{"methods": ms})
}
func (h *PaymentHandler) AdapterAdminSave(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var b struct {
		PluginID string `json:"plugin_id"`
		Digest   string `json:"digest"`
		Title    string `json:"title"`
		Merchant string `json:"merchant"`
		Currency string `json:"currency"`
		RateNum  int64  `json:"rate_num"`
		RateDen  int64  `json:"rate_den"`
		Secret   string `json:"secret"`
	}
	if !bounded(c, &b) || len(b.Title) == 0 || len([]rune(b.Title)) > 64 || strings.TrimSpace(b.Title) != b.Title || strings.IndexFunc(b.Title, unicode.IsControl) >= 0 || len(b.Merchant) > 96 || !wire.Token(b.Merchant) || b.Currency != "CNY" && b.Currency != "USD" || b.RateNum < 1 || b.RateNum > 1000000 || b.RateDen < 1 || b.RateDen > 1000000 || len(b.Secret) < 32 || len(b.Secret) > 2048 || !plugins.CanEncrypt(h.cfg) {
		bad(c, 400, "Invalid merchant, rate, currency, credential or host encryption configuration")
		return
	}
	m := adapterMerchant{PluginID: b.PluginID, Digest: b.Digest, Merchant: b.Merchant, Title: b.Title, Currency: b.Currency, RateNum: b.RateNum, RateDen: b.RateDen, Enabled: true}
	secret, e := crypto.Encrypt(contextOf(m)+"\n"+b.Secret, h.cfg.PluginEncryptionKey)
	if e != nil {
		bad(c, 503, "Merchant vault unavailable")
		return
	}
	m.Encrypted = secret
	e = h.db.Transaction(func(tx *gorm.DB) error {
		var id struct{ ID string }
		if tx.Table("wasm_plugin_packages").Clauses(rowLock).Select("id").Where("id=? AND digest=?", m.PluginID, m.Digest).Take(&id).Error != nil {
			return errAdapter
		}
		if _, e := plugins.LoadBackend(tx, m.PluginID, m.Digest, wasmplugin.BackendPayment); e != nil {
			return e
		}
		if e := tx.Model(&adapterMerchant{}).Where("plugin_id=? AND enabled=?", m.PluginID, true).Update("enabled", false).Error; e != nil {
			return e
		}
		return tx.Create(&m).Error
	})
	if e != nil {
		bad(c, 409, "Payment package unavailable or changed; review permissions again")
		return
	}
	c.JSON(201, m)
}
func (h *PaymentHandler) AdapterAdminDisable(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	r := h.db.Model(&adapterMerchant{}).Where("id=?", c.Param("id")).Update("enabled", false)
	if r.Error != nil || r.RowsAffected != 1 {
		bad(c, 404, "Method not found")
		return
	}
	c.Status(204)
}
func activeAdapters(db *gorm.DB, cfg *config.Config) bool {
	if !plugins.CanEncrypt(cfg) {
		return false
	}
	var n int64
	return db.Model(&adapterMerchant{}).Where("enabled=?", true).Limit(1).Count(&n).Error == nil && n > 0
}
func reservePayment(tx *gorm.DB, id uint, kind string) error {
	r := adapterRoute{OrderID: id, Method: kind}
	if e := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&r).Error; e != nil {
		return e
	}
	if e := tx.Where("order_id=? AND method=?", id, kind).Take(&r).Error; e != nil {
		return errConflict
	}
	return nil
}
func (h *PaymentHandler) reserveNative(id uint) error {
	return h.db.Transaction(func(tx *gorm.DB) error {
		var o models.Order
		if e := tx.Clauses(rowLock).Select("id,status,expires_at").Take(&o, id).Error; e != nil {
			return e
		}
		if o.Status != "pending" || !o.ExpiresAt.After(time.Now()) {
			return errConflict
		}
		return reservePayment(tx, id, "nodeloc")
	})
}
func (h *PaymentHandler) ownsOrder(c *gin.Context) (models.Order, bool) {
	uid, ok := middleware.GetUserID(c)
	var o models.Order
	n, e := strconv.ParseUint(c.Param("orderId"), 10, 32)
	if !ok {
		bad(c, 401, "Unauthorized")
		return o, false
	}
	if e != nil || n == 0 || h.db.Preload("RootDomain").Where("id=? AND user_id=?", n, uid).Take(&o).Error != nil {
		bad(c, 404, "Order not found")
		return o, false
	}
	return o, true
}

// Hash precisely the host-owned economic intent, and for renewals the actual
// current owner, complete name, domain id and baseline expiry. Not editable by a guest.
func frozen(tx *gorm.DB, o models.Order) (string, error) {
	var renew string
	if o.DomainID != nil {
		var d models.Domain
		if e := tx.Clauses(rowLock).Select("id,user_id,root_domain_id,full_domain,status,expires_at").Where("id=? AND user_id=? AND full_domain=? AND root_domain_id=?", *o.DomainID, o.UserID, o.FullDomain, o.RootDomainID).Take(&d).Error; e != nil {
			return "", errConflict
		}
		renew = fmt.Sprintf("%d/%s/%s", d.ID, d.Status, d.ExpiresAt.UTC().Format(time.RFC3339Nano))
	}
	data, e := json.Marshal([]any{o.ID, o.UserID, o.OrderNumber, o.FullDomain, o.Subdomain, o.RootDomainID, o.Years, o.IsLifetime, o.CouponID, o.CouponCode, o.FinalPrice, o.ExpiresAt.UTC(), o.RegistrarSnapshot, renew})
	if e != nil {
		return "", e
	}
	// Preserve hashes of pre-wallet attempts (including migrated one-code orders).
	if o.WalletCheckout && o.CouponID == nil {
		var ls []models.OrderCouponLine
		if e := tx.Where("order_id=? AND user_id=?", o.ID, o.UserID).Order("coupon_id").Find(&ls).Error; e != nil {
			return "", e
		}
		if len(ls) == 0 {
			return "", errConflict
		}
		for i := range ls {
			ls[i].State = ""
		}
		rows, e := json.Marshal(ls)
		if e != nil {
			return "", e
		}
		return identity(string(data), string(rows)), nil
	}
	return identity(string(data)), nil
}
func (h *PaymentHandler) existing(id uint) (adapterAttempt, adapterMerchant, error) {
	var a adapterAttempt
	var m adapterMerchant
	e := h.db.Where("order_id=?", id).Take(&a).Error
	if e == nil {
		e = h.db.Take(&m, a.MethodID).Error
	}
	return a, m, e
}
func (h *PaymentHandler) view(a adapterAttempt, m adapterMerchant, o models.Order) gin.H {
	r := gin.H{"state": a.State, "amount_minor": a.AmountMinor, "currency": m.Currency, "method_id": m.ID, "title": m.Title, "funds_received": a.FundsReceived}
	if a.State == "pending" && a.CheckoutURL != "" && o.Status == "pending" && o.ExpiresAt.After(time.Now()) {
		r["checkout_url"] = a.CheckoutURL
	}
	if a.State == "paid" && o.DomainID != nil {
		var d models.Domain
		if h.db.Select("dns_synced").Where("id=? AND user_id=?", *o.DomainID, o.UserID).Take(&d).Error == nil {
			r["dns_synced"] = d.DNSSynced
		}
	}
	return r
}
func (h *PaymentHandler) AdapterMethods(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	o, ok := h.ownsOrder(c)
	if !ok {
		return
	}
	methods := []gin.H{}
	native := h.cfg.Payment.NodelocPaymentID != "" && h.cfg.Payment.NodelocSecretKey != ""
	r := gin.H{"order_number": o.OrderNumber, "order_status": o.Status, "energy": o.FinalPrice, "methods": methods, "nodeloc": false}
	if a, m, e := h.existing(o.ID); e == nil {
		r["attempt"] = h.view(a, m, o)
		c.JSON(200, r)
		return
	} else if !errors.Is(e, gorm.ErrRecordNotFound) {
		bad(c, 503, "Checkout unavailable")
		return
	}
	if o.Status == "pending" && o.ExpiresAt.After(time.Now()) && o.FinalPrice >= 0.01 {
		var route adapterRoute
		err := h.db.Where("order_id=?", o.ID).Take(&route).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			bad(c, 503, "Checkout unavailable")
			return
		}
		var n int64
		if e := h.db.Model(&models.Payment{}).Where("order_id=?", o.ID).Count(&n).Error; e != nil {
			bad(c, 503, "Checkout unavailable")
			return
		}
		r["nodeloc_requires_whole"] = native && !wholeEnergy(o.FinalPrice)
		r["nodeloc"] = native && wholeEnergy(o.FinalPrice) && (route.Method == "" || route.Method == "nodeloc")
		if n == 0 && route.Method == "" && plugins.CanEncrypt(h.cfg) {
			var ms []adapterMerchant
			if h.db.Where("enabled=?", true).Order("id").Limit(50).Find(&ms).Error != nil {
				bad(c, 503, "Checkout unavailable")
				return
			}
			for _, m := range ms {
				if a, e := wire.Quote(o.FinalPrice, m.RateNum, m.RateDen); e == nil {
					methods = append(methods, gin.H{"id": m.ID, "title": m.Title, "currency": m.Currency, "amount_minor": a})
				}
			}
			r["methods"] = methods
		}
	}
	c.JSON(200, r)
}
func noArgs(a json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(a), []byte("{}")) }
