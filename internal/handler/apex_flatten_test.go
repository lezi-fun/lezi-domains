package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

func TestNormalizeApexMode(t *testing.T) {
	if got := normalizeApexMode("CNAME", "@", "", true); got != "flatten" {
		t.Fatalf("new apex CNAME default = %q, want flatten", got)
	}
	if got := normalizeApexMode("CNAME", "@", "lua", true); got != "lua" {
		t.Fatalf("explicit lua = %q", got)
	}
	if got := normalizeApexMode("CNAME", "@", "", false); got != "" {
		t.Fatalf("legacy record mode = %q, want empty (lua)", got)
	}
	if got := normalizeApexMode("CNAME", "www", "flatten", true); got != "" {
		t.Fatalf("non-apex mode = %q, want empty", got)
	}
	if got := normalizeApexMode("A", "@", "flatten", true); got != "" {
		t.Fatalf("A record mode = %q, want empty", got)
	}
}

func TestBuildApexFlattenPatchWritesMarkedSets(t *testing.T) {
	zone := &powerdns.Zone{RRsets: []powerdns.RRset{
		{Name: "x.feok.uk.", Type: "NS"},
		{Name: "x.feok.uk.", Type: "LUA"},
	}}
	sets := []ExternalRRset{
		{Name: "@", Type: "A", TTL: 300, Values: []string{"203.0.113.10"}},
		{Name: "@", Type: "AAAA", TTL: 300, Values: []string{"2001:db8::1"}},
	}
	patch, err := buildApexFlattenPatch(zone, "x.feok.uk", 42, sets)
	if err != nil {
		t.Fatal(err)
	}
	var sawA, sawAAAA, sawLuaDelete bool
	for _, r := range patch {
		switch {
		case r.Type == "A" && r.ChangeType == "REPLACE" && r.TTL == 300 &&
			len(r.Comments) == 1 && r.Comments[0].Content == "feok-apex-flatten:record-42":
			sawA = true
		case r.Type == "AAAA" && r.ChangeType == "REPLACE":
			sawAAAA = true
		case r.Type == "LUA" && r.ChangeType == "DELETE":
			sawLuaDelete = true
		}
	}
	if !sawA || !sawAAAA || !sawLuaDelete {
		t.Fatalf("patch = %+v", patch)
	}
}

func TestBuildApexFlattenPatchRefusesManualAddresses(t *testing.T) {
	zone := &powerdns.Zone{RRsets: []powerdns.RRset{
		{Name: "x.feok.uk.", Type: "A", Records: []powerdns.Record{{Content: "198.51.100.1"}}},
	}}
	sets := []ExternalRRset{{Name: "@", Type: "A", TTL: 300, Values: []string{"203.0.113.10"}}}
	if _, err := buildApexFlattenPatch(zone, "x.feok.uk", 42, sets); err == nil {
		t.Fatal("expected conflict error for manual apex A")
	}
}

func TestBuildApexFlattenPatchDeletesVanishedFamily(t *testing.T) {
	zone := &powerdns.Zone{RRsets: []powerdns.RRset{
		{Name: "x.feok.uk.", Type: "A", Comments: []powerdns.Comment{{Content: "feok-apex-flatten:record-42", Account: "feok"}}},
		{Name: "x.feok.uk.", Type: "AAAA", Comments: []powerdns.Comment{{Content: "feok-apex-flatten:record-42", Account: "feok"}}},
	}}
	sets := []ExternalRRset{{Name: "@", Type: "A", TTL: 300, Values: []string{"203.0.113.99"}}}
	patch, err := buildApexFlattenPatch(zone, "x.feok.uk", 42, sets)
	if err != nil {
		t.Fatal(err)
	}
	var replaced, deleted bool
	for _, r := range patch {
		if r.Type == "A" && r.ChangeType == "REPLACE" && r.Records[0].Content == "203.0.113.99" {
			replaced = true
		}
		if r.Type == "AAAA" && r.ChangeType == "DELETE" {
			deleted = true
		}
	}
	if !replaced || !deleted {
		t.Fatalf("patch = %+v", patch)
	}
}

// 解析失败时不向 PowerDNS 写任何东西，保留上次地址。
func TestSyncApexFlattenResolveFailureKeepsOldAddresses(t *testing.T) {
	patched := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			patched = true
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"name": "x.feok.uk.", "rrsets": []interface{}{}})
	}))
	defer srv.Close()

	old := apexFlattenResolve
	apexFlattenResolve = func(ctx context.Context, zone, target string) ([]ExternalRRset, error) {
		return nil, errors.New("boom")
	}
	defer func() { apexFlattenResolve = old }()

	h := &DNSHandler{}
	record := &models.DNSRecord{ID: 42, Name: "@", Type: "CNAME", Content: "target.example.net", ApexMode: "flatten"}
	domain := &models.Domain{FullDomain: "x.feok.uk"}
	pdns := powerdns.NewClient(srv.URL, "test-key")
	err := h.syncApexFlatten(record, domain, pdns)
	if err == nil || !strings.Contains(err.Error(), "保留上次地址") {
		t.Fatalf("err = %v", err)
	}
	if patched {
		t.Fatal("resolve failure must not patch PowerDNS")
	}
}

func TestSyncApexFlattenWritesResolvedAddresses(t *testing.T) {
	var patchBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPatch {
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			patchBody = string(buf[:n])
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"name": "x.feok.uk.", "rrsets": []interface{}{}})
	}))
	defer srv.Close()

	old := apexFlattenResolve
	apexFlattenResolve = func(ctx context.Context, zone, target string) ([]ExternalRRset, error) {
		if target != "target.example.net." {
			t.Errorf("target = %q", target)
		}
		return []ExternalRRset{{Name: "@", Type: "A", TTL: 300, Values: []string{"203.0.113.10"}}}, nil
	}
	defer func() { apexFlattenResolve = old }()

	h := &DNSHandler{}
	record := &models.DNSRecord{ID: 42, Name: "@", Type: "CNAME", Content: "target.example.net", ApexMode: "flatten"}
	domain := &models.Domain{FullDomain: "x.feok.uk"}
	pdns := powerdns.NewClient(srv.URL, "test-key")
	if err := h.syncApexFlatten(record, domain, pdns); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patchBody, "203.0.113.10") || !strings.Contains(patchBody, "feok-apex-flatten:record-42") {
		t.Fatalf("patch body = %s", patchBody)
	}
}
