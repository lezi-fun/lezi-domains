package handler

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	qrcode "github.com/skip2/go-qrcode"
	"gorm.io/gorm"

	wire "opendomain/internal/paymentwire"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

// AdapterQRCode never dispatches an upstream request. The only payload accepted
// is the host's existing, independently signed-and-validated payment attempt.
func (h *PaymentHandler) AdapterQRCode(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store, max-age=0, must-revalidate")
	c.Header("CDN-Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cross-Origin-Resource-Policy", "same-origin")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	o, ok := h.ownsOrder(c)
	if !ok {
		return
	}
	if len(c.Request.URL.RawQuery) != 0 {
		bad(c, 400, "QR requires the recorded order only")
		return
	}
	var image []byte
	var expiry time.Time
	// Keep the payment order locked while deriving the QR. No checkout URLs
	// are accepted from the browser, returned as text, logged or sent to another
	// service. Do not expose QR on expired, changed or completed attempts.
	e := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(rowLock).Where("id=? AND user_id=?", o.ID, o.UserID).Take(&o).Error; e != nil {
			return errConflict
		}
		if o.Status != "pending" || !o.ExpiresAt.After(time.Now()) {
			return errConflict
		}
		var a adapterAttempt
		if e := tx.Clauses(rowLock).Where("order_id=?", o.ID).Take(&a).Error; e != nil {
			return errConflict
		}
		if a.State != "pending" || a.FundsReceived || !wire.Token(a.TransactionID) || !wire.Token(a.Reference) || a.CheckoutURL == "" {
			return errConflict
		}
		var r adapterRoute
		if e := tx.Where("order_id=? AND method=?", o.ID, "plugin").Take(&r).Error; e != nil {
			return errConflict
		}
		var m adapterMerchant
		if e := tx.Take(&m, a.MethodID).Error; e != nil {
			return errConflict
		}
		amount, e := wire.Quote(o.FinalPrice, m.RateNum, m.RateDen)
		if e != nil || a.AmountMinor != amount {
			return errConflict
		}
		f, e := frozen(tx, o)
		if e != nil || f != a.Frozen {
			return errConflict
		}
		p, e := plugins.LoadBackend(tx, m.PluginID, m.Digest, wasmplugin.BackendPayment)
		if e != nil {
			return errConflict
		}
		// The checkout host must remain the exact approved create/verify origin.
		endpoint := p.Manifest.Backend.Endpoints["create"]
		if !wire.CheckoutURL(a.CheckoutURL, endpoint) {
			return errConflict
		}
		// A fixed minimum four-pixel module width retains scannability with longer
		// URLs. The full standard quiet zone is kept by the encoder.
		expiry = o.ExpiresAt
		image, e = qrcode.Encode(a.CheckoutURL, qrcode.Medium, -4)
		if e != nil {
			return errAdapter
		}
		if !o.ExpiresAt.After(time.Now()) {
			return errConflict
		}
		return nil
	})
	if e != nil || len(image) == 0 {
		bad(c, 409, "No active payment QR is available. Refresh your order.")
		return
	}
	c.Header("X-Payment-QR-Expiry", strconv.FormatInt(expiry.UnixMilli(), 10))
	c.Data(200, "image/png", image)
}
