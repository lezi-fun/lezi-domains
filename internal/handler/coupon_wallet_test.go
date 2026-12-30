package handler

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"opendomain/internal/models"
)

type walletFixture struct {
	db            *gorm.DB
	h             *OrderHandler
	router, other *gin.Engine
	u, v          *models.User
	root          *models.RootDomain
	domain        *models.Domain
}

func newWalletFixture(t *testing.T, pg bool) *walletFixture {
	t.Helper()
	var db *gorm.DB
	if pg {
		dsn := os.Getenv("FEOK_COUPON_TEST_PG")
		if dsn == "" {
			t.Skip("set FEOK_COUPON_TEST_PG to a freshly migrated disposable loopback database")
		}
		u, e := url.Parse(dsn)
		if e != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/wallet_test") {
			t.Fatal("refusing non-test PostgreSQL database")
		}
		db, e = gorm.Open(postgres.Open(dsn))
		if e != nil {
			t.Fatal(e)
		}
	} else {
		db = newTestDB(t)
		if e := db.AutoMigrate(&models.Coupon{}, &models.CouponUsage{}, &models.CouponClaim{}, &models.OrderCouponLine{}, &models.RootDomain{}, &models.Domain{}, &models.Order{}, &models.Payment{}, &adapterRoute{}, &adapterAttempt{}); e != nil {
			t.Fatal(e)
		}
	}
	now := time.Now().UTC()
	u := createTestUser(t, db, fmt.Sprintf("wallet-a-%d@example.test", now.UnixNano()), true)
	v := createTestUser(t, db, fmt.Sprintf("wallet-b-%d@example.test", now.UnixNano()), true)
	price := 100.00
	root := &models.RootDomain{Domain: fmt.Sprintf("w%d.example.test", now.UnixNano()), Provider: "local", Nameservers: "[]", IsActive: true, UseDefaultNameservers: true, PricePerYear: &price}
	if e := db.Create(root).Error; e != nil {
		t.Fatal(e)
	}
	db.Model(root).Update("is_free", false)
	root.IsFree = false
	domain := &models.Domain{UserID: u.ID, RootDomainID: root.ID, Subdomain: "mine", FullDomain: "mine." + root.Domain, Status: "active", RegisteredAt: now, ExpiresAt: now.AddDate(1, 0, 0), Nameservers: "[]"}
	if e := db.Create(domain).Error; e != nil {
		t.Fatal(e)
	}
	cfg := testConfig()
	h := NewOrderHandler(db, cfg)
	cs := NewCouponHandler(db, cfg)
	dh := NewDomainHandler(db, cfg)
	pay := NewPaymentHandler(db, cfg)
	engine := func(owner *models.User) *gin.Engine {
		g := gin.New()
		g.Use(withUser(owner.ID))
		g.POST("/api/coupons/redeem", cs.Redeem)
		g.GET("/api/coupons/wallet", cs.Wallet)
		g.GET("/api/coupons/my-usage", cs.GetMyCouponUsage)
		g.POST("/api/orders/calculate", h.CalculatePrice)
		g.POST("/api/orders", h.CreateOrder)
		g.POST("/api/orders/:id/cancel", h.CancelOrder)
		g.POST("/api/payments/:orderId/complete-free", pay.CompleteFreeOrder)
		g.GET("/api/payments/:orderId/methods", pay.AdapterMethods)
		g.POST("/api/domains/:id/renew", dh.RenewDomain)
		g.GET("/api/admin/coupons", cs.ListCoupons)
		g.POST("/api/admin/coupons", cs.CreateCoupon)
		g.PUT("/api/admin/coupons/:id", cs.UpdateCoupon)
		g.GET("/api/public/root-domains", func(c *gin.Context) { c.JSON(200, gin.H{"root_domains": []*models.RootDomain{root}}) })
		g.GET("/api/user/profile", func(c *gin.Context) {
			c.JSON(200, gin.H{"id": owner.ID, "username": "Synthetic QA", "email_verified": true, "is_admin": true})
		})
		g.GET("/api/domains", func(c *gin.Context) {
			var ds []models.Domain
			db.Preload("RootDomain").Where("user_id=?", owner.ID).Find(&ds)
			c.JSON(200, gin.H{"domains": ds})
		})
		return g
	}
	return &walletFixture{db, h, engine(u), engine(v), u, v, root, domain}
}
func (f *walletFixture) campaign(t *testing.T, code, kind string, value float64, maxUses int, r models.CouponRules) models.Coupon {
	t.Helper()
	c := models.Coupon{Code: code, DiscountType: kind, DiscountValue: &value, MaxUses: maxUses, QuotaIncrease: 2, IsReusable: true, Rules: &r, ValidFrom: time.Now().UTC().Add(-time.Hour), IsActive: true}
	if e := f.db.Create(&c).Error; e != nil {
		t.Fatal(e)
	}
	return c
}
func checkHTTP(t *testing.T, h http.Handler, v, p string, b any, expected int) map[string]any {
	t.Helper()
	status, body := doJSON(h, v, p, b)
	if status != expected {
		t.Fatalf("%s %s: got %d %v, want %d", v, p, status, body, expected)
	}
	return body
}
func (f *walletFixture) reg(ids ...uint) gin.H {
	return gin.H{"root_domain_id": f.root.ID, "subdomain": "sample", "years": 1, "coupon_ids": ids}
}
func walletCount(t *testing.T, g *gin.Engine, code string) (used, reserved, left int) {
	t.Helper()
	r := checkHTTP(t, g, "GET", "/api/coupons/wallet", nil, 200)
	for _, a := range r["coupons"].([]any) {
		c := a.(map[string]any)
		if c["code"] == code {
			n := -1
			if c["remaining"] != nil {
				n = int(c["remaining"].(float64))
			}
			return int(c["used"].(float64)), int(c["reserved"].(float64)), n
		}
	}
	t.Fatalf("missing wallet coupon %s", code)
	return
}
func TestWalletCheckoutContract(t *testing.T) {
	f := newWalletFixture(t, false)
	a := f.campaign(t, "SAVE25", "percentage", 25, 0, models.CouponRules{Stackable: true, PerUser: 2})
	b := f.campaign(t, "FIVE", "fixed", 5, 0, models.CouponRules{Stackable: true, PerUser: 1, Scene: "registration", Suffixes: []string{f.root.Domain}, Providers: []string{"local"}})
	ex := f.campaign(t, "ALONE", "fixed", 100, 0, models.CouponRules{PerUser: 1})
	for _, x := range []models.Coupon{a, b, ex} {
		checkHTTP(t, f.router, "POST", "/api/coupons/redeem", gin.H{"code": strings.ToLower(x.Code)}, 200)
	}
	checkHTTP(t, f.other, "POST", "/api/orders", f.reg(a.ID), 400)
	for _, ids := range [][]uint{{a.ID, a.ID}, {a.ID, ex.ID}} {
		checkHTTP(t, f.router, "POST", "/api/orders/calculate", f.reg(ids...), 400)
	}
	req := f.reg(b.ID, a.ID)
	quote := checkHTTP(t, f.router, "POST", "/api/orders/calculate", req, 200)
	if quote["final_price"] != 70.0 {
		t.Fatal(quote)
	}
	req["expected_final_minor"] = 6999
	checkHTTP(t, f.router, "POST", "/api/orders", req, 400)
	req["request_key"] = "stable-click-wallet-1234"
	req["expected_final_minor"] = 7000
	one := checkHTTP(t, f.router, "POST", "/api/orders", req, 201)["order"].(map[string]any)
	two := checkHTTP(t, f.router, "POST", "/api/orders", req, 200)["order"].(map[string]any)
	if one["id"] != two["id"] {
		t.Fatal("click replay created another order")
	}
	if u, r, l := walletCount(t, f.router, "FIVE"); u != 0 || r != 1 || l != 0 {
		t.Fatalf("counts %d/%d/%d", u, r, l)
	}
	checkHTTP(t, f.router, "POST", "/api/orders", f.reg(b.ID), 400)
	checkHTTP(t, f.router, "POST", fmt.Sprintf("/api/orders/%d/cancel", uint(one["id"].(float64))), nil, 200)
	if u, r, l := walletCount(t, f.router, "FIVE"); u != 0 || r != 0 || l != 1 {
		t.Fatalf("cancel counts %d/%d/%d", u, r, l)
	}
	renew := fmt.Sprintf("/api/domains/%d/renew", f.domain.ID)
	foreign := gin.H{"years": 1, "coupon_ids": []uint{b.ID}}
	checkHTTP(t, f.router, "POST", renew, foreign, 400)
	r := gin.H{"years": 1, "coupon_ids": []uint{ex.ID}, "request_key": "renew-replay-000001"}
	done := checkHTTP(t, f.router, "POST", renew, r, 200)
	again := checkHTTP(t, f.router, "POST", renew, r, 200)
	if done["order_id"] != again["order_id"] || done["requires_payment"] != false || done["status"] != "paid" {
		t.Fatal(done, again)
	}
	var d models.Domain
	f.db.Take(&d, f.domain.ID)
	if !d.ExpiresAt.Equal(f.domain.ExpiresAt.AddDate(1, 0, 0)) {
		t.Fatal("duplicate or missing renewal")
	}
	if u, r, l := walletCount(t, f.router, "ALONE"); u != 1 || r != 0 || l != 0 {
		t.Fatalf("paid counts %d/%d/%d", u, r, l)
	}
}
func TestWalletPostgresContention(t *testing.T) {
	f := newWalletFixture(t, true)
	x := f.campaign(t, "RACEFIN", "fixed", 10, 1, models.CouponRules{PerUser: 1})
	for _, g := range []*gin.Engine{f.router, f.other} {
		checkHTTP(t, g, "POST", "/api/coupons/redeem", gin.H{"code": x.Code}, 200)
	}
	var wg sync.WaitGroup
	codes := make(chan int, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := f.router
			if i%2 == 1 {
				r = f.other
			}
			b := f.reg(x.ID)
			b["subdomain"] = fmt.Sprintf("r%02d", i)
			s, _ := doJSON(r, "POST", "/api/orders", b)
			codes <- s
		}(i)
	}
	wg.Wait()
	close(codes)
	ok := 0
	for s := range codes {
		if s == 201 {
			ok++
		} else if s != 400 {
			t.Fatal("unexpected response", s)
		}
	}
	if ok != 1 {
		t.Fatal("wins", ok)
	}
	var order models.Order
	if e := f.db.Where("wallet_checkout=?", true).Order("id desc").Take(&order).Error; e != nil {
		t.Fatal(e)
	}
	f.db.Model(&order).Update("expires_at", time.Now().UTC().Add(-time.Minute))
	if e := f.h.SweepWallet(t.Context()); e != nil {
		t.Fatal(e)
	}
	if u, r, l := walletCount(t, f.router, "RACEFIN"); u != 0 || r != 0 || l != 1 {
		t.Fatal(u, r, l)
	}
	if e := f.db.Take(&order, order.ID).Error; e != nil || order.Status != "expired" {
		t.Fatal(order.Status, e)
	}
	// A lost/uncertain provider response is not proof of cancellation; retain the claim.
	b := f.reg(x.ID)
	b["subdomain"] = "openpay"
	p := checkHTTP(t, f.router, "POST", "/api/orders", b, 201)["order"].(map[string]any)
	id := uint(p["id"].(float64))
	f.db.Create(&adapterRoute{OrderID: id, Method: "nodeloc"})
	f.db.Model(&models.Order{}).Where("id=?", id).Update("expires_at", time.Now().UTC().Add(-time.Minute))
	if e := f.h.SweepWallet(t.Context()); e != nil {
		t.Fatal(e)
	}
	if _, r, l := walletCount(t, f.router, "RACEFIN"); r != 1 || l != 0 {
		t.Fatal(r, l)
	}
	checkHTTP(t, f.router, "POST", fmt.Sprintf("/api/orders/%d/cancel", id), nil, 400)
	q := f.campaign(t, "QUOTA-ONE", "quota_increase", 1, 100, models.CouponRules{})
	q.QuotaIncrease = 2
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, _ := doJSON(f.router, "POST", "/api/coupons/redeem", gin.H{"code": q.Code})
			if s != 200 {
				t.Errorf("quota status %d", s)
			}
		}()
	}
	wg.Wait()
	var u models.User
	f.db.Take(&u, f.u.ID)
	if u.DomainQuota != f.u.DomainQuota+2 {
		t.Fatalf("quota granted %d times", u.DomainQuota-f.u.DomainQuota)
	}
}
func TestWalletBrowserFixture(t *testing.T) {
	if os.Getenv("FEOK_WALLET_BROWSER") != "1" {
		t.Skip("local browser fixture")
	}
	f := newWalletFixture(t, false)
	for _, x := range []struct {
		code, k string
		v       float64
		r       models.CouponRules
	}{{"SUMMER20", "percentage", 20, models.CouponRules{Stackable: true, PerUser: 3}}, {"WELCOME5", "fixed", 5, models.CouponRules{Stackable: true, PerUser: 2, Scene: "registration"}}, {"SOLO", "fixed", 30, models.CouponRules{PerUser: 1}}} {
		f.campaign(t, x.code, x.k, x.v, 0, x.r)
	}
	f.router.GET("/fixture", func(c *gin.Context) { c.JSON(200, gin.H{"root": f.root, "domain": f.domain}) })
	srv := &http.Server{Addr: "127.0.0.1:55647", Handler: f.router, ReadHeaderTimeout: 5 * time.Second}
	time.AfterFunc(3*time.Minute, func() { srv.Close() })
	if e := srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		t.Fatal(e)
	}
}

type walletTestTransport func(*http.Request) (*http.Response, error)

func (fn walletTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestWalletNativePaymentAndFreeCompletion(t *testing.T) {
	f := newWalletFixture(t, false)
	cfg := testConfig()
	cfg.Payment.NodelocPaymentID = "synthetic-wallet"
	cfg.Payment.NodelocSecretKey = "test-only-not-a-merchant-key"
	h := NewPaymentHandler(f.db, cfg)
	h.pdns = nil
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	h.nativeClient = &http.Client{Transport: walletTestTransport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) != 1 {
			t.Error("a second native charge was started")
		}
		if e := r.ParseForm(); e != nil || r.Form.Get("amount") != "90" {
			t.Errorf("bad native order price %v %v", r.Form, e)
		}
		close(started)
		<-release
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"payment_url":"https://pay.example.test/fixture","transaction_id":"wallet-paid"}`))}, nil
	})}
	g := gin.New()
	g.Use(withUser(f.u.ID))
	g.POST("/start/:orderId", h.InitiatePayment)
	g.GET("/callback", h.HandleCallback)
	g.POST("/complete/:orderId", h.CompleteFreeOrder)
	save := f.campaign(t, "WALLET-NATIVE", "fixed", 10, 0, models.CouponRules{PerUser: 2})
	checkHTTP(t, f.router, "POST", "/api/coupons/redeem", gin.H{"code": save.Code}, 200)
	order := checkHTTP(t, f.router, "POST", "/api/orders", f.reg(save.ID), 201)["order"].(map[string]any)
	id := uint(order["id"].(float64))
	path := fmt.Sprintf("/start/%d", id)
	done := make(chan int, 1)
	go func() { s, _ := doJSON(g, "POST", path, nil); done <- s }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("mock gateway not reached")
	}
	checkHTTP(t, g, "POST", path, nil, 409)
	close(release)
	if s := <-done; s != 200 {
		t.Fatal(s)
	}
	checkHTTP(t, g, "POST", path, nil, 200)
	callback := func(status string, amount string) int {
		values := map[string]string{"transaction_id": "wallet-paid", "status": status, "amount": amount, "external_reference": order["order_number"].(string)}
		q := url.Values{}
		for k, v := range values {
			q.Set(k, v)
		}
		q.Set("signature", h.generateSignature(values))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", "/callback?"+q.Encode(), nil))
		return w.Code
	}
	if s := callback("completed", "9"); s != 400 {
		t.Fatal("wrong amount", s)
	}
	if u, r, l := walletCount(t, f.router, save.Code); u != 0 || r != 1 || l != 1 {
		t.Fatal(u, r, l)
	}
	for i := 0; i < 2; i++ {
		if s := callback("completed", "90"); s != 302 {
			t.Fatal("valid native callback", s)
		}
	}
	if u, r, l := walletCount(t, f.router, save.Code); u != 1 || r != 0 || l != 1 {
		t.Fatal(u, r, l)
	}
	free := f.campaign(t, "FREE-FIRST", "fixed", 120, 0, models.CouponRules{PerUser: 1})
	checkHTTP(t, f.router, "POST", "/api/coupons/redeem", gin.H{"code": free.Code}, 200)
	req := f.reg(free.ID)
	req["subdomain"] = "othertest"
	z := checkHTTP(t, f.router, "POST", "/api/orders", req, 201)["order"].(map[string]any)
	if z["final_price"] != 0.0 {
		t.Fatal(z)
	}
	for i := 0; i < 2; i++ {
		checkHTTP(t, g, "POST", fmt.Sprintf("/complete/%d", uint(z["id"].(float64))), nil, 200)
	}
	if u, r, l := walletCount(t, f.router, free.Code); u != 1 || r != 0 || l != 0 {
		t.Fatal(u, r, l)
	}
}
