package plugins

import (
	"context"
	"encoding/json"
	"net/url"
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
