package handler

import (
	"archive/zip"
	"io"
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
func TestCheckoutInheritsDefaultNameservers(t *testing.T) {
	db, cfg, u, rd, hash := checkoutTestSetup(t)
	r := gin.New()
	r.Use(withUser(u.ID))
	r.POST("/orders", NewOrderHandler(db, cfg).CreateOrder)
	r.POST("/domains", NewDomainHandler(db, cfg).RegisterDomain)
	// An otherwise valid older client must refresh instead of ordering with
	// an unexpected delegation. No plugin runs before registration.
	for _, path := range []string{"/orders", "/domains"} {
		code, body := doJSON(r, "POST", path, gin.H{
			"subdomain": "skill", "root_domain_id": rd.ID, "years": 1,
			"initial_ns": gin.H{"id": "checkout-ns", "digest": hash, "input": gin.H{"pool": "green", "apex": "192.0.2.9"}, "nameservers": []string{"green1.example.net", "green2.example.net"}},
		})
		if code != 409 || body["code"] != "default_nameservers_only" {
			t.Fatalf("stale request %s %d %v", path, code, body)
		}
	}
	for _, row := range []any{&models.Order{}, &models.Domain{}} {
		var count int64
		if err := db.Model(row).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("stale checkout left data", err)
		}
	}
	if code, body := doJSON(r, "POST", "/orders", gin.H{"subdomain": "skill", "root_domain_id": rd.ID, "years": 1}); code != 201 {
		t.Fatal(code, body)
	}
	var order models.Order
	if err := db.Where("full_domain=?", "skill.site.test").First(&order).Error; err != nil || order.InitialNameservers != "" {
		t.Fatal("new order overrode DNS", err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return NewPaymentHandler(db, cfg).createDomainFromOrder(tx, &order) }); err != nil {
		t.Fatal(err)
	}
	var domain models.Domain
	if err := db.First(&domain, *order.DomainID).Error; err != nil || domain.UserID != u.ID || !domain.UseDefaultNameservers || domain.Nameservers != rd.Nameservers {
		t.Fatal("paid registration did not use defaults", err)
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

func TestFreeRegistrationInheritsDefaultNameservers(t *testing.T) {
	db, root := newQuotaTestDB(t)
	u := createTestUser(t, db, "newname@example.test", true, func(u *models.User) { u.DomainQuota = 3 })
	router := quotaRouter(NewDomainHandler(db, testConfig()), u.ID)
	code, body := doJSON(router, "POST", "/api/domains", gin.H{"subdomain": "fresh", "root_domain_id": root.ID})
	if code != 200 {
		t.Fatal(code, body)
	}
	var domain models.Domain
	if err := db.Where("full_domain = ?", "fresh."+root.Domain).First(&domain).Error; err != nil || domain.UserID != u.ID || !domain.UseDefaultNameservers || domain.Nameservers != root.Nameservers {
		t.Fatal("free registration did not use defaults", err)
	}
}
