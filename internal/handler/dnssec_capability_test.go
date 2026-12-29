package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
	"opendomain/plugins"
)

func TestDNSSECCapabilityGuard(t *testing.T) {
	db, root := newQuotaTestDB(t)
	if err := db.AutoMigrate(&plugins.Record{}); err != nil {
		t.Fatal(err)
	}
	u := createTestUser(t, db, "owner-dnssec@example.test", true)
	d := models.Domain{UserID: u.ID, RootDomainID: root.ID, Subdomain: "child", FullDomain: "child.loc.cc", Status: "active", UseDefaultNameservers: true, RegisteredAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	signed, parentMissing := false, false
	reads, writes := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes++
			if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/child.loc.cc.") {
				signed = false
			}
			w.WriteHeader(204)
			return
		}
		reads++
		if strings.HasSuffix(r.URL.Path, "/cryptokeys") {
			_ = json.NewEncoder(w).Encode([]powerdns.CryptoKey{})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/loc.cc.") && parentMissing {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(powerdns.Zone{Name: r.URL.Path, DNSsec: strings.HasSuffix(r.URL.Path, "/child.loc.cc.") && signed, Kind: "Master"})
	}))
	defer srv.Close()
	cfg := testConfig()
	cfg.PowerDNS.APIURL = srv.URL
	cfg.DNS = config.DNSConfig{DefaultNS1: "ns1.example.test", DefaultNS2: "ns2.example.test"}
	h := NewDomainHandler(db, cfg)
	r := gin.New()
	r.Use(withUser(u.ID))
	r.GET("/member/:id", h.GetDomainDNSSEC)
	r.POST("/member/:id/enable", h.EnableDomainDNSSEC)
	r.POST("/member/:id/disable", h.DisableDomainDNSSEC)
	r.GET("/root/:id", h.GetRootDomainDNSSEC)
	r.POST("/root/:id/enable", h.EnableRootDomainDNSSEC)
	check := func(path string, support, enable bool) {
		t.Helper()
		code, data := doJSON(r, "GET", path, nil)
		if code != 200 || data["supported"] != support || data["can_enable"] != enable {
			t.Fatalf("%s %d %+v", path, code, data)
		}
	}
	reject := func(path string) {
		t.Helper()
		n := writes
		code, data := doJSON(r, "POST", path, nil)
		if code != 400 || writes != n {
			t.Fatalf("%s accepted or mutated %d %+v writes %d", path, code, data, writes)
		}
	}
	check("/member/1", true, true)
	check("/root/1", true, true)
	// A parent missing or unreadable must not trigger any child signing.
	parentMissing = true
	check("/member/1", true, false)
	reject("/member/1/enable")
	parentMissing = false
	// Root/domain custom NS and status must not activate.
	db.Model(&d).Update("use_default_nameservers", false)
	check("/member/1", false, false)
	reject("/member/1/enable")
	db.Model(&d).Update("use_default_nameservers", true)
	db.Model(root).Update("use_default_nameservers", false)
	check("/root/1", false, false)
	reject("/root/1/enable")
	check("/member/1", false, false)
	reject("/member/1/enable")
	db.Model(root).Update("use_default_nameservers", true)
	db.Model(&d).Update("status", "suspended")
	check("/member/1", true, false)
	reject("/member/1/enable")
	db.Model(&d).Update("status", "active")
	// Native cloud parent can still host local authoritative child, but cannot publish DS.
	db.Model(root).Update("parent_plugin_id", "cloudflare")
	check("/member/1", false, false)
	reject("/member/1/enable")
	reject("/root/1/enable")
	// Existing signed child remains visible/disableable even though new activation is forbidden.
	signed = true
	code, data := doJSON(r, "GET", "/member/1", nil)
	if code != 200 || data["enabled"] != true || data["can_enable"] != false || data["external_parent"] != true {
		t.Fatal(code, data)
	}
	code, data = doJSON(r, "POST", "/member/1/disable", nil)
	if code != 200 || data["enabled"] != false {
		t.Fatal(code, data)
	}
	// Native and WASM/unavailable registry bindings cannot bypass gate with a direct POST.
	db.Model(root).Update("parent_plugin_id", "")
	for _, provider := range []string{"zerexa", "noxc", "freedns"} {
		db.Model(root).Update("provider", provider)
		before := reads
		reject("/member/1/enable")
		reject("/root/1/enable")
		if reads != before {
			t.Fatal("unsupported provider was contacted")
		}
	}
	db.Model(root).Update("provider", "local")
	db.Model(root).Update("dns_plugin_id", "undeclared")
	before := reads
	reject("/member/1/enable")
	reject("/root/1/enable")
	if reads != before {
		t.Fatal("missing plugin was contacted")
	}
}
