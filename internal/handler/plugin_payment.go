package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"net/url"
	"opendomain/internal/config"
	"opendomain/internal/models"
	wire "opendomain/internal/paymentwire"
	"opendomain/internal/wasmhost"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
	"strconv"
	"strings"
	"time"
)

func siteOrigin(cfg *config.Config) (string, error) {
	s := strings.TrimRight(cfg.FrontendURL, "/")
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.Opaque != "" {
		return "", errAdapter
	}
	return s, nil
}
func (h *PaymentHandler) exchange(ctx context.Context, a adapterAttempt, m adapterMerchant, o models.Order, action, key string) (wire.Message, string, error) {
	var out wire.Message
	p, e := plugins.LoadBackend(h.db, m.PluginID, m.Digest, wasmplugin.BackendPayment)
	if e != nil {
		return out, "", errAdapter
	}
	endpoint := p.Manifest.Backend.Endpoints[action]
	n, e := wire.Nonce()
	if e != nil {
		return out, endpoint, e
	}
	req := wire.Message{Protocol: wire.Protocol, Merchant: m.Merchant, Order: o.OrderNumber, Reference: a.Reference, Amount: a.AmountMinor, Currency: m.Currency, Nonce: n}
	if action == "create" {
		s, e := siteOrigin(h.cfg)
		if e != nil {
			return out, endpoint, e
		}
		req.Callback = s + "/api/plugins/" + url.PathEscape(m.PluginID) + "/payment/callback"
		if p.GuestCallbackEnabled() {
			req.Callback += "?reference=" + url.QueryEscape(a.Reference)
		}
		req.Return = fmt.Sprintf("%s/payment/processing?order_id=%d", s, o.ID)
	}
	signed, e := wire.Sign(key, action+".request", req)
	if e != nil {
		return out, endpoint, e
	}
	// Only non-sensitive order metadata crosses the guest boundary. The host pins
	// endpoint, verb, signing key, method, immutable quote and response evidence.
	safe, _ := json.Marshal(map[string]any{"order": o.OrderNumber, "amount_minor": a.AmountMinor, "currency": m.Currency})
	called, attested := false, false
	e = p.BackendInvocation(ctx, "payment."+action, safe, func(c context.Context, scope, op, method string, args json.RawMessage) (json.RawMessage, error) {
		if called || scope != "backend" || op != "payment."+action || method != "upstream.forward" || !noArgs(args) {
			return nil, errAdapter
		}
		called = true
		t := h.adapterTransport
		if t == nil {
			t = wasmhost.BackendRequest
		}
		raw, e := t(c, endpoint, "POST", "", "application/json", nil, signed)
		var response struct {
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		}
		var envelope wire.Envelope
		if e != nil || json.Unmarshal(raw, &response) != nil || response.Status < 200 || response.Status >= 300 || wire.Decode(response.Body, &envelope) != nil || !envelope.Verify(key, action+".response") || envelope.Read(&out) != nil || out.Protocol != wire.Protocol || out.Nonce != req.Nonce || out.Merchant != m.Merchant || out.Reference != a.Reference || out.Order != o.OrderNumber {
			return nil, errAdapter
		}
		attested = true
		return json.RawMessage(`{"confirmed":true}`), nil
	})
	if e != nil || !called || !attested {
		return wire.Message{}, endpoint, errAdapter
	}
	return out, endpoint, nil
}
func (h *PaymentHandler) AdapterInitiate(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	o, ok := h.ownsOrder(c)
	if !ok {
		return
	}
	var b struct {
		MethodID uint   `json:"method_id"`
		Amount   int64  `json:"amount_minor"`
		Currency string `json:"currency"`
	}
	if !bounded(c, &b) || b.MethodID == 0 {
		bad(c, 400, "Select a quoted payment method")
		return
	}
	if o.DomainID == nil && !allowNewOrder(c, h.db, h.cfg, o.RootDomain) {
		return
	}
	if o.DomainID != nil && couponCodeRenewalError(o.CouponCode) != nil {
		bad(c, 409, "Renewal order must be requoted")
		return
	}
	var a adapterAttempt
	var m adapterMerchant
	var key string
	fresh := false
	e := h.db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(rowLock).Where("id=? AND user_id=?", o.ID, o.UserID).Take(&o).Error; e != nil {
			return e
		}
		e := tx.Where("order_id=?", o.ID).Take(&a).Error
		if e == nil {
			if tx.Take(&m, a.MethodID).Error != nil || m.ID != b.MethodID || a.AmountMinor != b.Amount || m.Currency != b.Currency {
				return errConflict
			}
			return nil
		}
		if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		if o.Status != "pending" || !o.ExpiresAt.After(time.Now()) {
			return errConflict
		}
		if _, e := siteOrigin(h.cfg); e != nil {
			return e
		}
		if e := tx.Clauses(rowLock).Where("id=? AND enabled=?", b.MethodID, true).Take(&m).Error; e != nil {
			return errConflict
		}
		amount, e := wire.Quote(o.FinalPrice, m.RateNum, m.RateDen)
		if e != nil || amount != b.Amount || m.Currency != b.Currency {
			return errConflict
		}
		key, e = cashKey(h.cfg, m)
		if e != nil {
			return e
		}
		if _, e := plugins.LoadBackend(tx, m.PluginID, m.Digest, wasmplugin.BackendPayment); e != nil {
			return e
		}
		var n int64
		if e := tx.Model(&models.Payment{}).Where("order_id=?", o.ID).Count(&n).Error; e != nil || n != 0 {
			return errConflict
		}
		if e := reservePayment(tx, o.ID, "plugin"); e != nil {
			return e
		}
		f, e := frozen(tx, o)
		if e != nil {
			return e
		}
		ref, e := wire.Nonce()
		if e != nil {
			return e
		}
		a = adapterAttempt{OrderID: o.ID, MethodID: m.ID, Reference: ref, Frozen: f, State: "creating", AmountMinor: amount, CreatedAt: time.Now()}
		fresh = true
		return tx.Create(&a).Error
	})
	if e != nil {
		bad(c, 409, "Order or quoted method changed; reload checkout")
		return
	}
	if fresh {
		out, endpoint, e := h.exchange(c.Request.Context(), a, m, o, "create", key)
		changes := map[string]any{"state": "pending"}
		// A lost create response is not a rejection: never retry create. A later
		// signed query by merchant/reference can recover the attempt.
		if e == nil {
			if out.Amount != a.AmountMinor || out.Currency != m.Currency || !wire.Token(out.Transaction) || out.Status != "pending" || !wire.CheckoutURL(out.Checkout, endpoint) {
				changes["state"] = "review"
			} else {
				changes["checkout_url"] = out.Checkout
				changes["transaction_id"] = out.Transaction
			}
		}
		if err := h.db.Model(&adapterAttempt{}).Where("order_id=? AND state=?", a.OrderID, "creating").Updates(changes).Error; err != nil {
			bad(c, 503, "Payment request already issued; check status")
			return
		}
	}
	h.adapterView(c, o)
}
func (h *PaymentHandler) adapterView(c *gin.Context, o models.Order) {
	a, m, e := h.existing(o.ID)
	if e != nil {
		bad(c, 404, "No plugin payment attempt")
		return
	}
	if h.db.Where("id=? AND user_id=?", o.ID, o.UserID).Take(&o).Error != nil {
		bad(c, 404, "Order not found")
		return
	}
	c.JSON(200, gin.H{"attempt": h.view(a, m, o)})
}
func (h *PaymentHandler) AdapterQuery(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	o, ok := h.ownsOrder(c)
	if !ok {
		return
	}
	a, m, e := h.existing(o.ID)
	if e != nil {
		bad(c, 404, "No plugin payment attempt")
		return
	}
	if a.State != "paid" && a.State != "review" { // Only an authenticated, order-scoped, read-only query. Limit manual polling.
		now := time.Now().UTC()
		r := h.db.Model(&adapterAttempt{}).Where("order_id=? AND (last_query_at IS NULL OR last_query_at < ?)", a.OrderID, now.Add(-3*time.Second)).Update("last_query_at", now)
		if r.Error != nil {
			bad(c, 503, "Unable to query payment")
			return
		}
		if r.RowsAffected == 1 {
			if e := h.reconcile(c.Request.Context(), a, m, o, ""); e != nil {
				bad(c, 502, "Cannot confirm payment; no new charge was started")
				return
			}
		}
	}
	h.adapterView(c, o)
}
func (h *PaymentHandler) AdapterCallback(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if ref := c.Query("reference"); ref != "" {
		h.adapterGuestCallback(c, ref)
		return
	}
	var env wire.Envelope
	var v wire.Message
	if !bounded(c, &env) || env.Read(&v) != nil || len(v.Reference) != 32 || v.Protocol != wire.Protocol || !wire.Token(v.Transaction) {
		bad(c, 400, "Invalid notification")
		return
	}
	var a adapterAttempt
	var m adapterMerchant
	var o models.Order
	// All rejection paths are deliberately non-specific. Do not reveal provider
	// secrets by forwarding envelope fields, authorization headers or raw cookies.
	if h.db.Where("reference=?", v.Reference).Take(&a).Error != nil || h.db.Where("id=? AND plugin_id=?", a.MethodID, c.Param("id")).Take(&m).Error != nil || h.db.Take(&o, a.OrderID).Error != nil {
		bad(c, 400, "Invalid notification")
		return
	}
	k, e := cashKey(h.cfg, m)
	if e != nil || !env.Verify(k, "callback") || v.Order != o.OrderNumber || v.Merchant != m.Merchant || v.Amount != a.AmountMinor || v.Currency != m.Currency {
		bad(c, 400, "Invalid notification")
		return
	}
	p, pe := plugins.LoadBackend(h.db, m.PluginID, m.Digest, wasmplugin.BackendPayment)
	if pe != nil || p.GuestCallbackEnabled() {
		bad(c, 400, "Invalid notification")
		return
	}
	if a.State == "paid" || a.State == "review" {
		c.Status(204)
		return
	}
	if e := h.reconcile(c.Request.Context(), a, m, o, v.Transaction); e != nil {
		bad(c, 502, "Unable to confirm payment")
		return
	}
	c.Status(204)
}
func (h *PaymentHandler) reconcile(ctx context.Context, a adapterAttempt, m adapterMerchant, o models.Order, callbackTxn string) error {
	k, e := cashKey(h.cfg, m)
	if e != nil {
		return e
	}
	out, endpoint, e := h.exchange(ctx, a, m, o, "verify", k)
	if e != nil {
		return e
	}
	settle := false
	e = h.db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(rowLock).Take(&o, o.ID).Error; e != nil {
			return e
		}
		if e := tx.Clauses(rowLock).Where("order_id=?", o.ID).Take(&a).Error; e != nil {
			return e
		}
		if a.State == "paid" || a.State == "review" {
			return nil
		}
		review := func() error { return tx.Model(&a).Updates(map[string]any{"state": "review", "checkout_url": ""}).Error }
		if out.Amount != a.AmountMinor || out.Currency != m.Currency || !wire.Token(out.Transaction) || a.TransactionID != "" && out.Transaction != a.TransactionID {
			return review()
		}
		if callbackTxn != "" && out.Transaction != callbackTxn {
			return errConflict
		} // A notification hint cannot poison an independently verified attempt.
		switch out.Status {
		case "pending":
			if a.State == "closed" {
				return nil
			}
			u := map[string]any{"state": "pending", "transaction_id": out.Transaction}
			if out.Checkout != "" {
				if !wire.CheckoutURL(out.Checkout, endpoint) {
					return review()
				}
				u["checkout_url"] = out.Checkout
			}
			return tx.Model(&a).Updates(u).Error
		case "closed":
			if e := tx.Model(&a).Updates(map[string]any{"state": "closed", "transaction_id": out.Transaction, "checkout_url": ""}).Error; e != nil {
				return e
			}
			if o.WalletCheckout {
				if e := tx.Model(&o).Where("status IN ?", []string{"pending", "expired"}).Update("status", "cancelled").Error; e != nil {
					return e
				}
				return tx.Model(&models.OrderCouponLine{}).Where("order_id=? AND state='reserved'", o.ID).Update("state", "released").Error
			}
			return nil
		case "paid":
		default:
			return review()
		}
		ident := identity(m.PluginID, m.Merchant, out.Transaction)
		r := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&adapterReceipt{Identity: ident, OrderID: a.OrderID})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return review()
		}
		// First persist proof independently of fulfillment. A crash or an ambiguous
		// registrar write now leaves funds_received + review, never a second create.
		frozenNow, err := frozen(tx, o)
		settle = a.State != "closed" && o.Status == "pending" && o.ExpiresAt.After(time.Now()) && err == nil && frozenNow == a.Frozen
		return tx.Model(&a).Updates(map[string]any{"state": "review", "funds_received": true, "checkout_url": "", "transaction_id": out.Transaction}).Error
	})
	if e != nil || !settle {
		return e
	}
	// Only the invocation that inserted the receipt may enter this block.
	e = h.db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(rowLock).Take(&o, o.ID).Error; e != nil {
			return e
		}
		if o.Status != "pending" || !o.ExpiresAt.After(time.Now()) {
			return errConflict
		}
		f, e := frozen(tx, o)
		if e != nil || f != a.Frozen {
			return errConflict
		}
		copy := *h
		copy.db = tx
		p := models.Payment{OrderID: o.ID, NodelocPaymentID: "plugin:" + strconv.FormatUint(uint64(m.ID), 10), Amount: float64(a.AmountMinor) / 100, Currency: m.Currency, Status: "processing"}
		if e := tx.Create(&p).Error; e != nil {
			return e
		}
		id := "plugin:" + identity(m.PluginID, m.Merchant, out.Transaction)
		now := time.Now().UTC()
		proof := models.NodelocCallbackRequest{TransactionID: id, ExternalReference: o.OrderNumber, Amount: p.Amount, Status: "completed", PaidAt: now.Format(time.RFC3339)}
		if e := copy.processSuccessfulPayment(&p, &o, &proof, now, ""); e != nil {
			return e
		}
		return tx.Model(&adapterAttempt{}).Where("order_id=? AND funds_received=?", a.OrderID, true).Update("state", "paid").Error
	})
	if e == nil && o.DomainID != nil && h.pdns != nil {
		var d models.Domain
		if h.db.Preload("RootDomain").First(&d, *o.DomainID).Error == nil && d.RootDomain != nil && !d.DNSSynced {
			var ns []string
			if json.Unmarshal([]byte(d.Nameservers), &ns) == nil {
				go h.updateDomainNSRecordsInPowerDNS(&d, ns, d.UseDefaultNameservers)
			}
		}
	}
	// Failed provision is safely recorded as funds_received + review, not a new charge.
	return nil
}
