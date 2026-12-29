package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

func TestManagedNameserversUseCurrentSettings(t *testing.T) {
	db, root := newQuotaTestDB(t)
	if err := db.AutoMigrate(&models.DomainScanSummary{}); err != nil {
		t.Fatal(err)
	}
	user := createTestUser(t, db, "owner@example.test", true)
	cfg := testConfig()
	cfg.DNS = config.DNSConfig{DefaultNS1: "alpha.ns.test", DefaultNS2: "bravo.ns.test", DefaultNS3: "charlie.ns.test", DefaultNS4: "delta.ns.test"}
	previous := `["alpha.ns.test","bravo.ns.test","charlie.ns.test"]`
	current := cfg.DNS.DefaultNameservers()
	d := models.Domain{UserID: user.ID, RootDomainID: root.ID, Subdomain: "test", FullDomain: "test.loc.cc", UseDefaultNameservers: true, Nameservers: previous, Status: "active", ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.Use(withUser(user.ID))
	r.GET("/domains", NewDomainHandler(db, cfg).ListMyDomains)
	check := func(want []string) {
		t.Helper()
		code, data := doJSON(r, "GET", "/domains", nil)
		if code != 200 {
			t.Fatal(code)
		}
		var got []string
		item := data["domains"].([]any)[0].(map[string]any)
		if err := json.Unmarshal([]byte(item["nameservers"].(string)), &got); err != nil || !slices.Equal(got, want) {
			t.Fatal("wrong NS list", got, err)
		}
	}
	check(current)
	if err := db.Model(root).Updates(map[string]any{"dns_plugin_id": "provider", "nameservers": `["one.provider.test","two.provider.test","three.provider.test","four.provider.test"]`}).Error; err != nil {
		t.Fatal(err)
	}
	check([]string{"one.provider.test", "two.provider.test", "three.provider.test", "four.provider.test"})
	if err := db.Model(&d).Update("use_default_nameservers", false).Error; err != nil {
		t.Fatal(err)
	}
	check(current[:3])
}

func TestAutomaticDSPublication(t *testing.T) {
	db, root := newQuotaTestDB(t)
	u := createTestUser(t, db, "dnssec@example.test", true)
	d := models.Domain{UserID: u.ID, RootDomainID: root.ID, Subdomain: "signed", FullDomain: "signed.loc.cc", Status: "active", UseDefaultNameservers: true, RegisteredAt: time.Now(), ExpiresAt: time.Now().AddDate(1, 0, 0)}
	if err := db.Create(&d).Error; err != nil {
		t.Fatal(err)
	}

	const base = "/api/v1/servers/localhost/zones"
	const child = "signed.loc.cc."
	const parent = "loc.cc."
	var mu sync.Mutex
	var enabled bool
	var ds []powerdns.Record
	var delegation []powerdns.Record
	attempts := 0
	keyDS := []string{"1234 13 2 ABCDEF"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, base)
		send := func(v any) {
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Error(err)
			}
		}
		switch r.Method + " " + path {
		case "GET ":
			// A stale discovery list must not revive signing after disable.
			send([]powerdns.Zone{{Name: child, DNSsec: true}, {Name: "unrelated.test.", DNSsec: true}})
		case "GET /" + child:
			send(powerdns.Zone{Name: child, DNSsec: enabled, APIRectify: true})
		case "GET /" + child + "/cryptokeys":
			keys := []powerdns.CryptoKey{}
			if enabled {
				keys = append(keys, powerdns.CryptoKey{ID: 3, Active: true, Published: true, DS: keyDS})
			}
			send(keys)
		case "POST /" + child + "/cryptokeys":
			enabled = true
			w.WriteHeader(201)
		case "PUT /" + child:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["dnssec"] == false {
				if len(ds) != 0 {
					t.Error("removed keys before DS")
				}
				enabled = false
			}
			w.WriteHeader(204)
		case "PUT /" + child + "/rectify":
			w.WriteHeader(204)
		case "GET /" + parent:
			send(powerdns.Zone{Name: parent, DNSsec: true, APIRectify: true, RRsets: []powerdns.RRset{
				{Name: child, Type: "DS", Records: ds}, {Name: child, Type: "NS", Records: delegation},
			}})
		case "PATCH /" + parent:
			var patch powerdns.Zone
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				t.Error(err)
			}
			for _, rr := range patch.RRsets {
				if rr.Name != child {
					t.Error("unexpected child", rr.Name)
				}
				switch rr.Type {
				case "NS":
					delegation = rr.Records
				case "DS":
					if rr.ChangeType == "DELETE" {
						ds = nil
						continue
					}
					attempts++
					if attempts == 1 {
						http.Error(w, "unavailable", 503)
						return
					}
					ds = rr.Records
				}
			}
			w.WriteHeader(204)
		default:
			t.Error(r.Method, path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := testConfig()
	cfg.PowerDNS.APIURL = srv.URL
	cfg.DNS = config.DNSConfig{DefaultNS1: "ns1.example.com", DefaultNS2: "ns2.example.com"}
	h := NewDomainHandler(db, cfg)
	r := gin.New()
	r.Use(withUser(u.ID))
	r.POST("/:id/enable", h.EnableDomainDNSSEC)
	r.POST("/:id/disable", h.DisableDomainDNSSEC)
	r.GET("/:id/status", h.GetDomainDNSSEC)
	code, data := doJSON(r, "POST", "/1/enable", nil)
	if code != 202 || data["ds_pending"] != true || data["enabled"] != true {
		t.Fatal(code, data)
	}
	check := func(n int, valid bool) {
		t.Helper()
		code, data := doJSON(r, "GET", "/1/status", nil)
		mu.Lock()
		defer mu.Unlock()
		if code != 200 || data["chain_valid"] != valid || attempts != n {
			t.Fatalf("%d %+v attempts=%d want %d", code, data, attempts, n)
		}
	}
	syncNow := func() {
		t.Helper()
		if err := h.syncSignedDomains(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	check(1, false) // status is read-only
	syncNow()
	check(2, true)
	syncNow()
	check(2, true)
	mu.Lock()
	keyDS = append(keyDS, "5678 13 2 FFEE")
	mu.Unlock()
	syncNow()
	check(3, true)
	mu.Lock()
	if len(ds) != 2 {
		t.Error("new key was not added")
	}
	keyDS = []string{"7890 13 2 ABCD"}
	delegation = nil // externally changed delegation: no automated DS write
	mu.Unlock()
	syncNow()
	check(3, false)
	if code, data = doJSON(r, "POST", "/1/disable", nil); code != 200 {
		t.Fatal(code, data)
	}
	syncNow()
	check(3, false)
}

func TestAutomaticDSScope(t *testing.T) {
	base := models.Domain{Status: "active", UseDefaultNameservers: true, FullDomain: "host.site.test", Subdomain: "host", ExpiresAt: time.Now().Add(time.Hour)}
	for _, change := range []func(*models.Domain){
		func(d *models.Domain) { d.UseDefaultNameservers = false }, func(d *models.Domain) { d.Status = "suspended" },
		func(d *models.Domain) { d.RootDomain.ParentPluginID = "cloud" }, func(d *models.Domain) { d.RootDomain.Provider = "noxc" },
		func(d *models.Domain) { d.ExpiresAt = time.Now().Add(-time.Minute) }, func(d *models.Domain) { v := models.DNSCleanupUnconfirmed; d.DNSSyncError = &v },
	} {
		d := base
		d.RootDomain = &models.RootDomain{IsActive: true, Domain: "site.test"}
		if !canAutoPublishDS(&d) {
			t.Fatal("local active registration skipped")
		}
		change(&d)
		if canAutoPublishDS(&d) {
			t.Fatal("ineligible registration accepted")
		}
	}
	keys := []powerdns.CryptoKey{{Active: true, Published: true, DS: []string{"123 13 2 ABCD"}}, {Active: false, Published: true, DS: []string{"retired"}}}
	if ok, missing := dsCoverage(keys, []powerdns.Record{{Content: " 123  13  2 abcd "}}); !ok || missing {
		t.Fatal("presentation change rewrote DS")
	}
	if ok, missing := dsCoverage(keys, []powerdns.Record{{Content: "123 13 2 ABCD", Disabled: true}}); ok || !missing {
		t.Fatal("disabled DS counts as published")
	}
}
