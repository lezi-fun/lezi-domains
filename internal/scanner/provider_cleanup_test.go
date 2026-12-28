package scanner

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
	"opendomain/plugins"
)

func TestScannerRetainsDomainWhenProviderCleanupCannotBeConfirmed(t *testing.T) {
	for _, which := range []string{"abuse", "offline", "ssl", "success"} {
		t.Run(which, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			sq, _ := db.DB()
			sq.SetMaxOpenConns(1)
			t.Cleanup(func() { sq.Close() })
			if err := db.AutoMigrate(&models.User{}, &models.RootDomain{}, &models.Domain{}, &models.DNSRecord{}, &plugins.Record{}); err != nil {
				t.Fatal(err)
			}
			root := models.RootDomain{Domain: "unit.test", Provider: "noxc"}
			if err := db.Create(&root).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&plugins.Record{ID: "noxc", Enabled: true}).Error; err != nil {
				t.Fatal(err)
			}
			date := time.Now().AddDate(0, 0, -110)
			d := models.Domain{UserID: 1, RootDomainID: root.ID, Subdomain: "demo", FullDomain: "demo.unit.test", Status: "active", RegisteredAt: date, CreatedAt: date}
			health := models.DomainScanSummary{DNSStatus: "resolved", HTTPStatus: "online", SSLStatus: "valid"}
			switch which {
			case "abuse", "success":
				d.Status = "abuse"
				d.SuspendedAt = &date
			case "offline":
				d.FirstFailedAt = &date
				health.HTTPStatus = "offline"
			case "ssl":
				d.FirstSSLFailedAt = &date
				health.SSLStatus = "invalid"
			}
			if err := db.Create(&d).Error; err != nil {
				t.Fatal(err)
			}
			rec := models.DNSRecord{DomainID: d.ID, Name: "@", Type: "A", Content: "192.0.2.1", TTL: 60, IsActive: true}
			if err := db.Create(&rec).Error; err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" && r.URL.Path == "/api/partner/v1/nameservers" {
					requests.Add(1)
					if which == "success" {
						fmt.Fprint(w, `{"success":true}`)
						return
					}
					http.Error(w, "private-provider-marker", 503)
					return
				}
				if which == "success" && r.Method == "DELETE" && strings.Contains(r.URL.Path, "/zones/demo.unit.test.") {
					w.WriteHeader(204)
					return
				}
				t.Errorf("unexpected %s %s", r.Method, r.URL)
				w.WriteHeader(404)
			}))
			defer srv.Close()
			cfg := &config.Config{}
			cfg.Noxc.APIKey = "test"
			cfg.Noxc.BaseURL = srv.URL
			s := &Scanner{db: db, cfg: cfg, pdns: powerdns.NewClient(srv.URL, "test")}
			s.handleAutoActions(d.ID, "safe", "clean", health)
			var retained models.Domain
			if which == "success" {
				if e := db.First(&retained, d.ID).Error; !errors.Is(e, gorm.ErrRecordNotFound) || requests.Load() != 1 {
					t.Fatalf("expected confirmed delete: %v", e)
				}
				return
			}
			if err := db.First(&retained, d.ID).Error; err != nil || retained.DNSSyncError == nil || *retained.DNSSyncError != models.DNSCleanupUnconfirmed || retained.DNSSynced {
				t.Fatalf("domain removed or not flagged %+v %v", retained, err)
			}
			if err := db.First(&rec, rec.ID).Error; err != nil {
				t.Fatal("lost record", err)
			}
			s.handleAutoActions(d.ID, "safe", "clean", health)
			if requests.Load() != 1 {
				t.Fatal("unknown release replayed", requests.Load())
			}
		})
	}
}
