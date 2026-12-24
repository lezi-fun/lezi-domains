package plugins

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/models"
)

// Exercise a separately installed plugin with its own stored key through
// both Noxc APIs. The test transport connects only to this local TLS stub.
func TestUploadedNoxcDriver(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sql.Close()
	sql.SetMaxOpenConns(1)
	if err = db.AutoMigrate(&Record{}); err != nil {
		t.Fatal(err)
	}
	m := builtins["noxc"]
	m.ID = "other"
	m.Suffixes = []string{"other.test"}
	cfg := &config.Config{PluginEncryptionKey: strings.Repeat("x", 40)}
	cfg.Noxc.APIKey = "do-not-inherit"
	if err := Install(db, m); err != nil {
		t.Fatal(err)
	}
	if err := SetEnabled(db, cfg, m.ID, true); err != ErrDisabled {
		t.Fatal("uploaded plugin inherited built-in configuration")
	}
	s := Settings{BaseURL: "https://api.example.org", APIKey: "separate-key"}
	if err := Configure(db, cfg, m.ID, s); err != nil {
		t.Fatal(err)
	}
	if err := SetEnabled(db, cfg, m.ID, true); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer separate-key" || r.Host != "api.example.org" {
			t.Error("wrong plugin credentials or host")
		}
		switch r.URL.Path {
		case "/api/partner/v1/check":
			w.WriteHeader(403)
			w.Write([]byte(`{"success":false,"partnerKeyMismatch":true}`))
		case "/api/open/v1/check":
			if r.URL.Query().Get("label") == "priced" {
				w.Write([]byte(`{"success":true,"available":true,"enough":false,"cost":15,"pay":15}`))
			} else {
				w.Write([]byte(`{"success":true,"available":true,"enough":true,"cost":0,"pay":0,"nlOnly":true}`))
			}
		case "/api/partner/v1/domains":
			w.Write([]byte(`{"success":true,"items":[{"fqdn":"demo.other.test","status":"pending"}]}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	old := publicTransport
	defer func() { publicTransport = old }()
	stub := srv.Client().Transport.(*http.Transport).Clone()
	stub.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	stub.TLSClientConfig.ServerName = "example.com"
	publicTransport = stub
	rd := &models.RootDomain{Domain: "other.test", Provider: "other"}
	if ok, err := Check(t.Context(), db, cfg, rd, "demo", true); err != nil || !ok {
		t.Fatalf("open fallback: %v", err)
	}
	if ok, err := Check(t.Context(), db, cfg, rd, "priced", true); ok || err == nil || !strings.Contains(err.Error(), "points") {
		t.Fatalf("points: %v", err)
	}
	err = Register(db, cfg, rd, 42, "demo", false)
	if pending, rejected := ReviewStatus(err); !pending || rejected {
		t.Fatalf("review: %v", err)
	}
	if err := db.Model(&Record{}).Where("id = ?", m.ID).Update("base_url", "https://other.example.org").Error; err != nil {
		t.Fatal(err)
	}
	if p, err := Get(db, cfg, m.ID); err != nil || p.Configured || p.Enabled || p.Source != "locked" {
		t.Fatal("key transferred to another destination")
	}
}

func TestProviderErrorsRedactResponseBodies(t *testing.T) {
	err := upstreamError(errors.New("remote returned sensitive details"))
	if err == nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatal("upstream error leaked or was swallowed")
	}
}
