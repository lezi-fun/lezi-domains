package handler

import (
	"archive/zip"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins/wasmplugin"
)

const checkoutEmptySchema = `{"type":"object","properties":{},"additionalProperties":false}`
const checkoutFields = `{"type":"object","properties":{"pool":{"type":"string","title":"NS pool","enum":["blue","green"]},"apex":{"type":"string","title":"Apex A record (provider input)","minLength":1,"maxLength":15,"format":"ipv4"}},"required":["pool","apex"],"additionalProperties":false}`

// The existing TinyGo policy examines "pool":"green". Keep all persistent
// config empty so selecting the domain-specific input alone explains output.
func checkoutFixture(t *testing.T) []byte {
	t.Helper()
	a, err := zip.OpenReader("../../plugins/wasmplugin/examples/zone-policy/dist/zone-policy.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var module []byte
	for _, f := range a.File {
		if f.Name == "plugin.wasm" {
			r, e := f.Open()
			if e != nil {
				t.Fatal(e)
			}
			module, e = io.ReadAll(r)
			r.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	manifest := []byte(`{"schema_version":2,"id":"checkout-ns","name":"Checkout NS","runtime":"wasm","version":"1.0.0","host_api":"2.0.0","entrypoint":"plugin.wasm","capabilities":["dns.nameservers"],"config":{"admin":"config.schema.json","user":"user-config.schema.json"},"domain_input":` + checkoutFields + `}`)
	raw, err := wasmplugin.PackRaw(module, manifest, []byte(checkoutEmptySchema), []byte(checkoutEmptySchema))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func checkoutTestSetup(t *testing.T) (*gorm.DB, *config.Config, *models.User, *models.RootDomain, string) {
	t.Helper()
	db := newTestDB(t)
	if err := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.Order{}, &models.Payment{}, &models.Coupon{}, &models.CouponUsage{}, &wasmstore.PackageRecord{}, &wasmstore.PersonalRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("checkout", 4)
	u := createTestUser(t, db, "checkout@example.test", true)
	rd := &models.RootDomain{Domain: "site.test", Nameservers: `["ns1.site.test","ns2.site.test"]`, Provider: "local", PricePerYear: func() *float64 { n := 1.0; return &n }()}
	if err := db.Create(rd).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(rd).Update("is_free", false).Error; err != nil {
		t.Fatal(err)
	}
	id, hash, err := wasmstore.Install(db, checkoutFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if err = wasmstore.SetState(db, cfg, id, nil, &yes); err != nil {
		t.Fatal(err)
	}
	if err = wasmstore.SaveConfig(db, cfg, id, "user", u.ID, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	return db, cfg, u, rd, hash
}
func TestCheckoutNameserversInputsAndSnapshot(t *testing.T) {
	db, cfg, u, rd, hash := checkoutTestSetup(t)
	other := createTestUser(t, db, "another@example.test", true)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		id := u.ID
		if c.GetHeader("Other") == "1" {
			id = other.ID
		}
		c.Set("user_id", id)
	})
	h := NewOrderHandler(db, cfg)
	r.POST("/preview", h.PreviewNameservers)
	r.POST("/orders", h.CreateOrder)
	do := func(path string, s *models.InitialNSSelection, label string, want int, other bool) map[string]any {
		t.Helper()
		b, e := json.Marshal(gin.H{"subdomain": label, "root_domain_id": rd.ID, "years": 1, "initial_ns": s})
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest("POST", path, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		if other {
			req.Header.Set("Other", "1")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %d expected %d: %s", path, w.Code, want, w.Body.String())
		}
		var data map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &data)
		return data
	}
	green := []string{"green1.example.net", "green2.example.net"}
	blue := []string{"blue1.example.net", "blue2.example.net"}
	s := &models.InitialNSSelection{ID: "checkout-ns", Digest: hash, Input: json.RawMessage(`{"pool":"green","apex":"192.0.2.9"}`), Nameservers: green}
	do("/preview", s, "skill", 200, false)
	do("/preview", s, "skill", 409, true)
	invalid := *s
	invalid.Input = json.RawMessage(`{"pool":"green"}`)
	do("/preview", &invalid, "skill", 409, false)
	do("/orders", &invalid, "skill", 409, false)
	invalid = *s
	invalid.Input = json.RawMessage(`{"pool":"green","apex":"192.0.2.9","extra":"a"}`)
	do("/preview", &invalid, "skill", 409, false)
	invalid = *s
	invalid.Input = json.RawMessage(`{"pool":"green","apex":"garbage"}`)
	do("/preview", &invalid, "skill", 409, false)
	invalid = *s
	invalid.Digest = strings.Repeat("a", 64)
	do("/orders", &invalid, "skill", 409, false)
	invalid = *s
	invalid.Nameservers = blue
	do("/orders", &invalid, "skill", 409, false)
	var count int64
	db.Model(&models.Order{}).Count(&count)
	if count != 0 {
		t.Fatal("unexpected order on invalid preview")
	}
	if err := db.Create(&models.Domain{UserID: other.ID, RootDomainID: rd.ID, Subdomain: "held", FullDomain: "held.site.test", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	do("/preview", s, "held", 409, false)
	do("/orders", s, "skill", 201, false)
	var order models.Order
	if err := db.Where("full_domain=?", "skill.site.test").First(&order).Error; err != nil {
		t.Fatal(err)
	}
	if order.InitialNameservers != `["green1.example.net","green2.example.net"]` {
		t.Fatal(order.InitialNameservers)
	}
	// A paid order is an explicit DNS snapshot, not a queued plugin invocation.
	no := false
	if err := wasmstore.SetState(db, cfg, s.ID, nil, &no); err != nil {
		t.Fatal(err)
	}
	do("/orders", s, "newname", 409, false)
	if err := db.Transaction(func(tx *gorm.DB) error { return NewPaymentHandler(db, cfg).createDomainFromOrder(tx, &order) }); err != nil {
		t.Fatal(err)
	}
	var domain models.Domain
	if err := db.First(&domain, *order.DomainID).Error; err != nil {
		t.Fatal(err)
	}
	if domain.UserID != u.ID || domain.UseDefaultNameservers || domain.Nameservers != `["green1.example.net","green2.example.net"]` {
		t.Fatalf("wrong DNS on completion: %s %t", domain.Nameservers, domain.UseDefaultNameservers)
	}
	// Historical order behavior and paid callback snapshot remain independently covered.
	order2 := models.Order{OrderNumber: "second", UserID: u.ID, RootDomainID: rd.ID, Subdomain: "paidtest", FullDomain: "paidtest.site.test", Status: "pending", Years: 1, InitialNameservers: `["blue1.example.net","blue2.example.net"]`, ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&order2).Error; err != nil {
		t.Fatal(err)
	}
	pay := models.Payment{OrderID: order2.ID}
	if err := db.Create(&pay).Error; err != nil {
		t.Fatal(err)
	}
	if err := NewPaymentHandler(db, cfg).processSuccessfulPayment(&pay, &order2, &models.NodelocCallbackRequest{TransactionID: "fixture"}, time.Now(), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	var paid models.Domain
	if err := db.Where("full_domain=?", "paidtest.site.test").First(&paid).Error; err != nil {
		t.Fatal(err)
	}
	if paid.UseDefaultNameservers || paid.Nameservers != order2.InitialNameservers {
		t.Fatal("paid callback ignored snapshot")
	}
}

func TestCheckoutDefaultChoiceNotSilentlyRebound(t *testing.T) {
	db, cfg, u, rd, hash := checkoutTestSetup(t)
	cfg.DNS.DefaultNS1 = "green1.example.net"
	cfg.DNS.DefaultNS2 = "green2.example.net"
	s := &models.InitialNSSelection{ID: "checkout-ns", Digest: hash, Input: json.RawMessage(`{"pool":"green","apex":"192.0.2.1"}`), Nameservers: []string{"green1.example.net", "green2.example.net"}}
	err := db.Transaction(func(tx *gorm.DB) error { _, err := initialNSSnapshot(tx, cfg, rd.ID, u.ID, "skill", s); return err })
	if err != errInitialNS {
		t.Fatalf("plugin default should require explicit site-managed choice: %v", err)
	}
}
