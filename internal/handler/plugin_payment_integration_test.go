package handler

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"opendomain/internal/models"
	wire "opendomain/internal/paymentwire"
	"opendomain/internal/wasmstore"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPluginPaymentLifecycle(t *testing.T) {
	var db *gorm.DB
	var err error
	if dsn := os.Getenv("LEZI_PAYMENT_TEST_PG"); dsn != "" {
		db, err = gorm.Open(postgres.Open(dsn))
		if err != nil {
			t.Fatal(err)
		}
	} else {
		db = newTestDB(t)
		if err = db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.Order{}, &models.Payment{}, &models.Coupon{}, &models.CouponUsage{}, &models.CouponClaim{}, &models.OrderCouponLine{}, &wasmstore.PackageRecord{}, &adapterMerchant{}, &adapterRoute{}, &adapterAttempt{}, &adapterReceipt{}); err != nil {
			t.Fatal(err)
		}
		sql, _ := db.DB()
		sql.SetMaxOpenConns(1)
	}
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("vault", 8)
	cfg.FrontendURL = "https://portal.example.org"
	key := strings.Repeat("first-merchant#", 3)
	nextkey := strings.Repeat("second-merchant#", 3)
	bundle, err := os.ReadFile("../../plugins/wasmplugin/examples/backend-adapter/payment.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(bundle)
	hexDigest := hex.EncodeToString(digest[:])
	if err = db.Create(&wasmstore.PackageRecord{ID: "demo-payment", Digest: hexDigest, Bundle: bundle, Manifest: "{}", AdminSchema: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	one := createTestUser(t, db, "pay-a@example.test", true)
	other := createTestUser(t, db, "pay-b@example.test", true)
	root := models.RootDomain{Domain: "pay.example.test", IsActive: true, Provider: "local", Nameservers: "[]"}
	if err = db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	discount := 1.0
	testCoupon := models.Coupon{Code: "ADAPTER-WALLET", DiscountType: "fixed", DiscountValue: &discount, IsReusable: true, IsActive: true, ValidFrom: time.Now().UTC().Add(-time.Hour), Rules: &models.CouponRules{PerUser: 2}}
	if e := db.Create(&testCoupon).Error; e != nil {
		t.Fatal(e)
	}
	if e := db.Create(&models.CouponClaim{UserID: one.ID, CouponID: testCoupon.ID, ClaimedAt: time.Now().UTC()}).Error; e != nil {
		t.Fatal(e)
	}
	makeOrder := func(label string, d *uint) models.Order {
		t.Helper()
		o := models.Order{OrderNumber: "ORDER-" + label, UserID: one.ID, Subdomain: label, FullDomain: label + "." + root.Domain, RootDomainID: root.ID, Years: 1, FinalPrice: 2, BasePrice: 2, Status: "pending", ExpiresAt: time.Now().UTC().Add(time.Hour).Truncate(time.Second), DomainID: d}
		if label == "alpha" || label == "late" {
			o.BasePrice = 3
			if e := db.Transaction(func(tx *gorm.DB) error {
				return createWalletOrder(tx, &o, []uint{testCoupon.ID}, &root, "registration", nil)
			}); e != nil {
				t.Fatal(e)
			}
			return o
		}
		if e := db.Create(&o).Error; e != nil {
			t.Fatal(e)
		}
		return o
	}
	h := NewPaymentHandler(db, cfg)
	h.pdns = nil // never perform DNS I/O.
	var creates atomic.Int64
	var verifies atomic.Int64
	var mu sync.Mutex
	last := map[string]wire.Message{}
	status := "pending"
	amountDelta := int64(0)
	lose := false
	fixedTxn := ""
	tamper := false
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		raw, _ := io.ReadAll(r.Body)
		if bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte(nextkey)) || r.Header.Get("Authorization") != "" {
			t.Error("credential disclosed")
		}
		a := strings.TrimPrefix(r.URL.Path, "/v1/")
		var en wire.Envelope
		var m wire.Message
		signing := key
		if wire.Decode(raw, &en) != nil || en.Read(&m) != nil {
			http.Error(w, "bad envelope", 400)
			return
		}
		if !en.Verify(key, a+".request") {
			signing = nextkey
		}
		if !en.Verify(signing, a+".request") {
			http.Error(w, "bad signature", 403)
			return
		}
		if a == "create" {
			creates.Add(1)
			cb := "https://portal.example.org/api/plugins/demo-payment/payment/callback"
			if m.Order == "ORDER-guest" {
				cb = "https://portal.example.org/api/plugins/demo-guestpay/payment/callback?reference=" + m.Reference
			}
			if m.Callback != cb || !strings.HasPrefix(m.Return, "https://portal.example.org/payment/processing?order_id=") {
				t.Error("callback/return not trusted origin")
			}
			last[m.Order] = m
			if lose {
				http.Error(w, "synthetic response lost", 503)
				return
			}
		} else {
			verifies.Add(1)
		}
		m.Status = status
		if a == "create" {
			m.Status = "pending"
		}
		m.Transaction = "trx-" + m.Order
		if fixedTxn != "" {
			m.Transaction = fixedTxn
		}
		m.Checkout = "https://api.example.net/checkout/" + m.Reference
		if a == "verify" {
			m.Amount += amountDelta
		}
		if tamper {
			signing = "different-test-provider-key-not-for-this-config"
		}
		b, e := wire.Sign(signing, a+".response", m)
		if e != nil {
			t.Error(e)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	}))
	defer up.Close()
	h.adapterTransport = func(ctx context.Context, endpoint, verb, auth, kind string, q url.Values, b []byte) (json.RawMessage, error) {
		u, _ := url.Parse(endpoint)
		if u.Host != "api.example.net" || auth != "" || verb != "POST" {
			return nil, errAdapter
		}
		r, e := http.NewRequestWithContext(ctx, verb, up.URL+u.Path, bytes.NewReader(b))
		if e != nil {
			return nil, e
		}
		res, e := up.Client().Do(r)
		if e != nil {
			return nil, e
		}
		defer res.Body.Close()
		body, e := io.ReadAll(res.Body)
		if e != nil || res.StatusCode != 200 {
			return nil, errAdapter
		}
		return json.Marshal(map[string]any{"status": res.StatusCode, "body": json.RawMessage(body)})
	}
	g := gin.New()
	g.Use(func(c *gin.Context) {
		u := one.ID
		if c.GetHeader("X-Fixture-Owner") == "other" {
			u = other.ID
		}
		c.Set("user_id", u)
	})
	g.GET("/p/:orderId/methods", h.AdapterMethods)
	g.POST("/p/:orderId/start", h.AdapterInitiate)
	g.POST("/p/:orderId/query", h.AdapterQuery)
	g.POST("/c/:id", h.AdapterCallback)
	g.POST("/cfg", h.AdapterAdminSave)
	g.GET("/cfg", h.AdapterAdminList)
	g.POST("/cfg/:id/off", h.AdapterAdminDisable)
	type result struct {
		code int
		body string
	}
	request := func(verb, path string, raw []byte, foreign bool) result {
		r := httptest.NewRequest(verb, path, bytes.NewReader(raw))
		if foreign {
			r.Header.Set("X-Fixture-Owner", "other")
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return result{w.Code, w.Body.String()}
	}
	jsonb := func(v any) []byte { b, _ := json.Marshal(v); return b }
	expect := func(r result, code int, str string) {
		t.Helper()
		if r.code != code || !strings.Contains(r.body, str) {
			t.Fatalf("got HTTP %d %s; want %d containing %q", r.code, r.body, code, str)
		}
	}
	methodPlugin, methodDigest := "demo-payment", hexDigest
	cfgID := func(k string) uint {
		t.Helper()
		b := jsonb(gin.H{"plugin_id": methodPlugin, "digest": methodDigest, "merchant": "cash-tests", "title": "Sample pay", "currency": "CNY", "rate_num": 25, "rate_den": 2, "secret": k})
		res := request("POST", "/cfg", b, false)
		expect(res, 201, "Sample pay")
		if strings.Contains(res.body, k) || strings.Contains(res.body, "encrypted") {
			t.Fatal("vault disclosure")
		}
		var m adapterMerchant
		if json.Unmarshal([]byte(res.body), &m) != nil || m.ID == 0 {
			t.Fatal("missing method id")
		}
		return m.ID
	}
	path := func(o models.Order, s string) string { return fmt.Sprintf("/p/%d/%s", o.ID, s) }
	quote := func(i uint) []byte { return jsonb(gin.H{"method_id": i, "amount_minor": 25, "currency": "CNY"}) }
	callback := func(o models.Order, k, txn string) result {
		mu.Lock()
		v := last[o.OrderNumber]
		mu.Unlock()
		v.Transaction = txn
		if v.Transaction == "" {
			v.Transaction = "trx-" + o.OrderNumber
		}
		v.Status = "paid"
		b, _ := wire.Sign(k, "callback", v)
		return request("POST", "/c/demo-payment", b, false)
	}
	setStatus := func(s string) { mu.Lock(); status = s; mu.Unlock() }
	id := cfgID(key)
	o := makeOrder("alpha", nil)
	expect(request("GET", path(o, "methods"), nil, false), 200, `"amount_minor":25`)
	expect(request("GET", path(o, "methods"), nil, true), 404, "Order not found")
	expect(request("POST", path(o, "start"), jsonb(gin.H{"method_id": id, "amount_minor": 24, "currency": "CNY"}), false), 409, "reload")
	var ch = make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() { ch <- request("POST", path(o, "start"), quote(id), false) }()
	}
	for i := 0; i < 2; i++ {
		r := <-ch
		expect(r, 200, `"currency":"CNY"`)
	}
	if creates.Load() != 1 {
		t.Fatal("duplicate charge initiation")
	}
	stats := verifies.Load()
	expect(callback(o, nextkey, ""), 400, "Invalid")
	if verifies.Load() != stats {
		t.Fatal("unverified notification triggered query")
	}
	expect(request("POST", fmt.Sprintf("/cfg/%d/off", id), nil, false), 204, "")
	newID := cfgID(nextkey)
	if newID == id {
		t.Fatal("configuration overwritten")
	}
	if strings.Contains(request("GET", "/cfg", nil, false).body, key) {
		t.Fatal("admin secret replay")
	}
	setStatus("paid")
	mu.Lock()
	tamper = true
	mu.Unlock()
	expect(callback(o, key, ""), 502, "Unable")
	mu.Lock()
	tamper = false
	mu.Unlock()
	expect(callback(o, key, ""), 204, "")
	expect(callback(o, key, ""), 204, "")
	res := request("GET", path(o, "methods"), nil, false)
	expect(res, 200, `"state":"paid"`)
	expect(res, 200, `"dns_synced":false`)
	var count int64
	if e := db.Model(&models.Domain{}).Where("full_domain=?", o.FullDomain).Count(&count).Error; e != nil || count != 1 {
		t.Fatal("not provisioned exactly once", count, e)
	}
	if e := db.Model(&models.Payment{}).Where("order_id=?", o.ID).Count(&count).Error; e != nil || count != 1 {
		t.Fatal("not credited exactly once", count, e)
	}
	var firstLine models.OrderCouponLine
	if e := db.Where("order_id=?", o.ID).Take(&firstLine).Error; e != nil || firstLine.State != "used" || firstLine.DiscountMinor != 100 {
		t.Fatal("repeat verified callback did not settle exactly once", firstLine, e)
	}
	var uses int64
	if e := db.Model(&models.CouponUsage{}).Where("coupon_id=?", testCoupon.ID).Count(&uses).Error; e != nil || uses != 1 {
		t.Fatal(uses, e)
	}
	t.Run("lost-create-reconciles-without-resend", func(t *testing.T) {
		u := makeOrder("lost", nil)
		mu.Lock()
		lose = true
		mu.Unlock()
		expect(request("POST", path(u, "start"), quote(newID), false), 200, `"state":"pending"`)
		expect(request("POST", path(u, "start"), quote(newID), false), 200, `"state":"pending"`)
		mu.Lock()
		lose = false
		mu.Unlock()
		expect(callback(u, nextkey, ""), 204, "")
		expect(request("GET", path(u, "methods"), nil, false), 200, `"state":"paid"`)
		if creates.Load() != 2 {
			t.Fatal(creates.Load())
		}
	})
	t.Run("provider-amount-does-not-match", func(t *testing.T) {
		u := makeOrder("wrong", nil)
		expect(request("POST", path(u, "start"), quote(newID), false), 200, "pending")
		mu.Lock()
		amountDelta = 1
		mu.Unlock()
		expect(callback(u, nextkey, ""), 204, "")
		mu.Lock()
		amountDelta = 0
		mu.Unlock()
		expect(request("GET", path(u, "methods"), nil, false), 200, `"state":"review"`)
		if db.Model(&models.Domain{}).Where("full_domain=?", u.FullDomain).Count(&count).Error != nil || count != 0 {
			t.Fatal("wrong amount provisioned")
		}
	})
	t.Run("late-payment-after-closed", func(t *testing.T) {
		u := makeOrder("late", nil)
		expect(request("POST", path(u, "start"), quote(newID), false), 200, "pending")
		setStatus("closed")
		expect(callback(u, nextkey, ""), 204, "")
		setStatus("paid")
		expect(callback(u, nextkey, ""), 204, "")
		r := request("GET", path(u, "methods"), nil, false)
		expect(r, 200, `"state":"review"`)
		expect(r, 200, `"funds_received":true`)
		var line models.OrderCouponLine
		if e := db.Where("order_id=?", u.ID).Take(&line).Error; e != nil || line.State != "released" {
			t.Fatal("late callback consumed released coupon", line, e)
		}

	})
	t.Run("duplicate-provider-transaction", func(t *testing.T) {
		u := makeOrder("repeat", nil)
		mu.Lock()
		fixedTxn = "trx-" + o.OrderNumber
		mu.Unlock()
		expect(request("POST", path(u, "start"), quote(newID), false), 200, "pending")
		expect(callback(u, nextkey, "trx-"+o.OrderNumber), 204, "")
		mu.Lock()
		fixedTxn = ""
		mu.Unlock()
		expect(request("GET", path(u, "methods"), nil, false), 200, `"state":"review"`)
	})
	t.Run("renewal-and-transfer", func(t *testing.T) {
		var d models.Domain
		if db.Where("full_domain=?", o.FullDomain).Take(&d).Error != nil {
			t.Fatal("missing domain")
		}
		for i := 0; i < 2; i++ {
			u := makeOrder(fmt.Sprintf("renew%d", i), &d.ID)
			if e := db.Model(&u).Updates(map[string]any{"full_domain": d.FullDomain, "subdomain": d.Subdomain}).Error; e != nil {
				t.Fatal(e)
			}
			expect(request("POST", path(u, "start"), quote(newID), false), 200, "pending")
			if i == 1 {
				if e := db.Model(&d).Update("user_id", other.ID).Error; e != nil {
					t.Fatal(e)
				}
			}
			expect(callback(u, nextkey, ""), 204, "")
			r := request("GET", path(u, "methods"), nil, false)
			if i == 1 {
				expect(r, 200, `"state":"review"`)
			} else {
				expect(r, 200, `"state":"paid"`)
				var updated models.Domain
				db.Take(&updated, d.ID)
				if !updated.ExpiresAt.Equal(d.ExpiresAt.AddDate(1, 0, 0)) {
					t.Fatal("renewal term incorrect")
				}
				d = updated
			}
		}
	})
	t.Run("guest-verification-is-a-hint", func(t *testing.T) {
		raw, e := os.ReadFile("testdata/payment_callback/adapter.testfixture")
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(raw)
		methodDigest = hex.EncodeToString(sum[:])
		methodPlugin = "demo-guestpay"
		if e = db.Create(&wasmstore.PackageRecord{ID: methodPlugin, Digest: methodDigest, Bundle: raw, Manifest: "{}", AdminSchema: "{}"}).Error; e != nil {
			t.Fatal(e)
		}
		method := cfgID(key)
		u := makeOrder("guest", nil)
		mu.Lock()
		fixedTxn = "fixture-guest-tx"
		mu.Unlock()
		expect(request("POST", path(u, "start"), quote(method), false), 200, "pending")
		mu.Lock()
		reference := last[u.OrderNumber].Reference
		mu.Unlock()
		notice := []byte("provider_format=ok&txn=fixture-guest-tx")
		submit := func(sig string, raw []byte) result {
			req := httptest.NewRequest("POST", "/c/demo-guestpay?reference="+reference, bytes.NewReader(raw))
			req.Header.Set("X-Lezi-Callback-Signature", sig)
			req.Header.Set("Authorization", "Bearer private-fixture")
			req.AddCookie(&http.Cookie{Name: "session", Value: "private-fixture"})
			w := httptest.NewRecorder()
			g.ServeHTTP(w, req)
			return result{w.Code, w.Body.String()}
		}
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(notice)
		sig := hex.EncodeToString(mac.Sum(nil))
		n := verifies.Load()
		expect(submit("bad-signature", notice), 400, "Invalid notification")
		expect(submit(sig, []byte("altered")), 400, "Invalid notification")
		expect(submit(sig, bytes.Repeat([]byte{'X'}, 8193)), 400, "Invalid notification")
		if n != verifies.Load() {
			t.Fatal("unverified guest callbacks initiated queries")
		}
		setStatus("pending")
		expect(submit(sig, notice), 204, "")
		expect(request("GET", path(u, "methods"), nil, false), 200, `"state":"pending"`)
		setStatus("paid")
		mu.Lock()
		tamper = true
		mu.Unlock()
		expect(submit(sig, notice), 502, "Unable")
		mu.Lock()
		tamper = false
		mu.Unlock()
		expect(request("GET", path(u, "methods"), nil, false), 200, `"state":"pending"`)
		expect(submit(sig, notice), 204, "")
		expect(submit(sig, notice), 204, "")
		expect(request("GET", path(u, "methods"), nil, false), 200, `"state":"paid"`)
	})

}
