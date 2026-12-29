package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"opendomain/pkg/powerdns"
	"testing"
	"time"

	"opendomain/internal/models"
)

func TestRegistrarChildGenerationAndReadOnlyDelegation(t *testing.T) {
	db, cfg, p := testBackend(t, "registrar")
	cfg.DNS.DefaultNS1 = "a.example.net"
	cfg.DNS.DefaultNS2 = "b.example.net"
	cfg.DNS.DefaultNS3 = "c.example.net"
	cfg.DNS.DefaultNS4 = "d.example.net"
	rd := &models.RootDomain{ID: 2, Provider: p.Manifest.ID, Domain: "example.net", Nameservers: `["old.example.net","b.example.net"]`, UseDefaultNameservers: true}
	if e := FreezeRegistrationDefaults(cfg, rd, "typed"); e != nil || rd.Nameservers != `["a.example.net","b.example.net","c.example.net","d.example.net"]` {
		t.Fatal(e, rd.Nameservers)
	}
	d := &models.Domain{ID: 7, UserID: 42, Subdomain: "child", FullDomain: "child.example.net", RootDomainID: 2, RootDomain: rd, RegisteredAt: time.Now().UTC().Truncate(time.Microsecond)}
	m, e := RegistrarChildMarker(db, cfg, d)
	if e != nil || len(m) != 36 {
		t.Fatal(m, e)
	}
	d.UserID++
	m2, _ := RegistrarChildMarker(db, cfg, d)
	if m != m2 {
		t.Fatal("mutable account determines claim")
	}
	d.UserID--
	d.RegisteredAt = d.RegisteredAt.Add(time.Microsecond)
	m2, _ = RegistrarChildMarker(db, cfg, d)
	if m == m2 {
		t.Fatal("reissued registration adopted old claim")
	}
	ns := DefaultNS(cfg, rd)
	old := upstreamRequest
	defer func() { upstreamRequest = old }()
	s := registrarState{Owner: ownerRef(p.Manifest.ID, 42), Domain: d.FullDomain, Revision: "v2", State: "active", Nameservers: ns}
	upstreamRequest = func(ctx context.Context, endpoint, method, auth, ct string, q url.Values, body []byte) (json.RawMessage, error) {
		if method != "GET" || q.Get("domain") != d.FullDomain {
			t.Fatal("unexpected upstream write/lookup")
		}
		return goodBody(s)
	}
	if e := ConfirmRegistrarDelegation(db, cfg, d, ns); e != nil {
		t.Fatal(e)
	}
	s.Owner = ownerRef(p.Manifest.ID, 43)
	if e := ConfirmRegistrarDelegation(db, cfg, d, ns); e == nil {
		t.Fatal("foreign owner")
	}
	s.Owner = ownerRef(p.Manifest.ID, 42)
	s.Nameservers = ns[:3]
	if e := ConfirmRegistrarDelegation(db, cfg, d, ns); e == nil {
		t.Fatal("missing NS")
	}
}

func TestQueuedRegistrarSuspendNeverAppliesToNewGenerationOrRestoredState(t *testing.T) {
	db, cfg, p := testBackend(t, "registrar")
	if e := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}); e != nil {
		t.Fatal(e)
	}
	cfg.DNS.DefaultNS1 = "ns1.example.test"
	cfg.DNS.DefaultNS2 = "ns2.example.test"
	rd := &models.RootDomain{Domain: "example.net", Provider: p.Manifest.ID, UseDefaultNameservers: true}
	if e := db.Create(rd).Error; e != nil {
		t.Fatal(e)
	}
	d := &models.Domain{FullDomain: "child.example.net", Subdomain: "child", RootDomainID: rd.ID, UserID: 7, RegisteredAt: time.Now().UTC().Truncate(time.Microsecond), ExpiresAt: time.Now().Add(time.Hour), Status: "active"}
	if e := db.Create(d).Error; e != nil {
		t.Fatal(e)
	}
	if e := db.Preload("RootDomain").First(d, d.ID).Error; e != nil {
		t.Fatal(e)
	}
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; t.Error("unexpected authority access") }))
	defer srv.Close()
	c, e := DNSForDomain(db, cfg, d, powerdns.NewClient(srv.URL, "test-only"))
	if e != nil {
		t.Fatal(e)
	}
	old := upstreamRequest
	defer func() { upstreamRequest = old }()
	upstreamRequest = func(context.Context, string, string, string, string, url.Values, []byte) (json.RawMessage, error) {
		t.Fatal("unexpected registrar access")
		return nil, ErrBackendUnknown
	}
	if e := SetSuspended(db, cfg, c, d, true); e == nil {
		t.Fatal("old queued action after restoration")
	}
	prior := *d
	if e := db.Model(d).Updates(map[string]any{"registered_at": d.RegisteredAt.Add(time.Second), "status": "suspended"}).Error; e != nil {
		t.Fatal(e)
	}
	if e := SetSuspended(db, cfg, c, &prior, true); e == nil || called {
		t.Fatal("acted on replacement registration", e)
	}
}
