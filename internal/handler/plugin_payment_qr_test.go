package handler

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/makiuchi-d/gozxing"
	decoder "github.com/makiuchi-d/gozxing/qrcode"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
)

func TestLocalPaymentQRRealDecodeAndAuthorization(t *testing.T) {
	db := newTestDB(t)
	if e := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.Order{}, &wasmstore.PackageRecord{}, &adapterMerchant{}, &adapterRoute{}, &adapterAttempt{}); e != nil {
		t.Fatal(e)
	}
	cfg := testConfig()
	owner, other := createTestUser(t, db, "qr-owner@example.test", true), createTestUser(t, db, "qr-other@example.test", true)
	root := models.RootDomain{Domain: "fixture.example.test", Provider: "local", Nameservers: "[]"}
	if e := db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	order := models.Order{OrderNumber: "QR-ORDER", UserID: owner.ID, Subdomain: "qr-test", FullDomain: "qr-test." + root.Domain, RootDomainID: root.ID, Years: 1, FinalPrice: 2, BasePrice: 2, Status: "pending", ExpiresAt: time.Now().UTC().Add(time.Hour).Truncate(time.Second)}
	if e := db.Create(&order).Error; e != nil {
		t.Fatal(e)
	}
	bundle, e := os.ReadFile("../../plugins/wasmplugin/examples/backend-adapter/payment.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(bundle))
	if e = db.Create(&wasmstore.PackageRecord{ID: "demo-payment", Digest: digest, Manifest: "{}", AdminSchema: "{}", Bundle: bundle}).Error; e != nil {
		t.Fatal(e)
	}
	merchant := adapterMerchant{PluginID: "demo-payment", Digest: digest, Currency: "CNY", RateNum: 25, RateDen: 2, Merchant: "fixture", Title: "test"}
	if e = db.Create(&merchant).Error; e != nil {
		t.Fatal(e)
	}
	if e = db.Create(&adapterRoute{OrderID: order.ID, Method: "plugin"}).Error; e != nil {
		t.Fatal(e)
	}
	f, e := frozen(db, order)
	if e != nil {
		t.Fatal(e)
	}
	const checkout = "https://api.example.net/checkout/test-only?opaque=specific-order&encoded=a%2Fb"
	a := adapterAttempt{OrderID: order.ID, MethodID: merchant.ID, Reference: "order-qr-ref", Frozen: f, State: "pending", TransactionID: "trx-fixture", AmountMinor: 25, CheckoutURL: checkout}
	if e = db.Create(&a).Error; e != nil {
		t.Fatal(e)
	}
	h := NewPaymentHandler(db, cfg)
	h.adapterTransport = nil // This endpoint must work entirely without an upstream exchange.
	r := gin.New()
	r.GET("/pay/:orderId/qr", func(c *gin.Context) {
		switch c.GetHeader("X-Test-User") {
		case "owner":
			c.Set("user_id", owner.ID)
		case "other":
			c.Set("user_id", other.ID)
		}
	}, h.AdapterQRCode)
	ask := func(who, query string) *httptest.ResponseRecorder {
		q := httptest.NewRequest("GET", fmt.Sprintf("/pay/%d/qr%s", order.ID, query), nil)
		q.Header.Set("X-Test-User", who)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, q)
		return w
	}
	w := ask("owner", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	img, e := png.Decode(bytes.NewReader(w.Body.Bytes()))
	if e != nil {
		t.Fatal(e)
	}
	bitmap, e := gozxing.NewBinaryBitmapFromImage(img)
	if e != nil {
		t.Fatal(e)
	}
	code, e := decoder.NewQRCodeReader().Decode(bitmap, nil)
	if e != nil || code.GetText() != checkout {
		t.Fatal("encoded content does not exactly match recorded checkout", e)
	}
	denied := func(w *httptest.ResponseRecorder, n int) {
		t.Helper()
		if w.Code != n || strings.Contains(w.Body.String(), checkout) || strings.HasPrefix(w.Header().Get("Content-Type"), "image/") {
			t.Fatal(w.Code, w.Header(), w.Body.String())
		}
	}
	denied(ask("other", ""), http.StatusNotFound)
	denied(ask("", ""), http.StatusUnauthorized)
	denied(ask("owner", "?url=https://not-allowed.test/"), 400)
	for _, state := range []string{"paid", "review", "closed", "creating"} {
		db.Model(&a).Update("state", state)
		denied(ask("owner", ""), 409)
	}
	db.Model(&a).Updates(map[string]any{"state": "pending", "checkout_url": "https://different-host.example.test/checkout"})
	denied(ask("owner", ""), 409)
	db.Model(&a).Update("checkout_url", checkout)
	db.Model(&order).Update("expires_at", time.Now().Add(-time.Second))
	denied(ask("owner", ""), 409)
	db.Model(&order).Update("expires_at", time.Now().Add(time.Hour))
	denied(ask("owner", ""), 409) // changed order no longer matches frozen quote
}
