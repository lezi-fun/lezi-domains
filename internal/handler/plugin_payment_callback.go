package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"opendomain/internal/models"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

// Only this single, already-bound notification body can be verified using the
// immutable merchant credential. Never accept a caller-selected key or message.
func (h *PaymentHandler) adapterGuestCallback(c *gin.Context, ref string) {
	raw, e := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
	sig := c.GetHeader("X-Lezi-Callback-Signature")
	if e != nil || len(ref) != 32 || len(sig) > 512 {
		bad(c, 400, "Invalid notification")
		return
	}
	var a adapterAttempt
	var m adapterMerchant
	var o models.Order
	if h.db.Where("reference=?", ref).Take(&a).Error != nil || h.db.Where("id=? AND plugin_id=?", a.MethodID, c.Param("id")).Take(&m).Error != nil || h.db.Take(&o, a.OrderID).Error != nil {
		bad(c, 400, "Invalid notification")
		return
	}
	p, e := plugins.LoadBackend(h.db, m.PluginID, m.Digest, wasmplugin.BackendPayment)
	if e != nil || !p.GuestCallbackEnabled() {
		bad(c, 400, "Invalid notification")
		return
	}
	k, e := cashKey(h.cfg, m)
	if e != nil {
		bad(c, 503, "Merchant unavailable")
		return
	}
	txn, e := p.VerifyPaymentCallback(c.Request.Context(), raw, sig, func() bool {
		v, e := hex.DecodeString(sig)
		if e != nil {
			return false
		}
		mac := hmac.New(sha256.New, []byte(k))
		mac.Write(raw)
		return hmac.Equal(mac.Sum(nil), v)
	})
	if e != nil {
		bad(c, 400, "Invalid notification")
		return
	}
	if a.State != "paid" && a.State != "review" {
		if e = h.reconcile(c.Request.Context(), a, m, o, txn); e != nil {
			bad(c, 502, "Unable to confirm payment")
			return
		}
	}
	c.Status(204)
}
