package powerdns

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClaimedZoneRequiresMetadataApexAndReadback(t *testing.T) {
	const dom = "child.example.test"
	ns := []string{"ns1.example.test.", "ns2.example.test."}
	marker := "ldc-12345678901234567890123456789012"
	var current *Zone
	writes, recordReads, posts := 0, 0, 0
	drop, keepDelete := false, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/zones") {
			posts++
			var z Zone
			if json.NewDecoder(r.Body).Decode(&z) != nil || z.Account != marker || len(z.Nameservers) != 2 {
				t.Error("incomplete claimed create")
			}
			z.RRsets = append(z.RRsets, RRset{Name: dom + ".", Type: "NS", TTL: 3600, Records: []Record{{Content: ns[1]}, {Content: ns[0]}}})
			current = &z
			http.Error(w, "lost ACK", 502)
			return
		}
		if !strings.Contains(r.URL.Path, "/zones/"+dom+".") {
			t.Error("cross-zone route", r.URL)
			w.WriteHeader(403)
			return
		}
		if current == nil {
			http.NotFound(w, r)
			return
		}
		if r.Method == "GET" {
			z := *current
			if r.URL.Query().Get("rrsets") == "false" {
				z.RRsets = nil
			} else {
				recordReads++
			}
			json.NewEncoder(w).Encode(z)
			return
		}
		writes++
		switch r.Method {
		case "PATCH":
			var p Zone
			json.NewDecoder(r.Body).Decode(&p)
			if !drop {
				current.RRsets = append(current.RRsets, p.RRsets...)
			}
		case "DELETE":
			if !keepDelete {
				current = nil
			}
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	c, e := NewClient(srv.URL, "local").WithChildClaim(dom, marker, ns)
	if e != nil {
		t.Fatal(e)
	}
	data := []RRset{{Name: dom + ".", Type: "TXT", TTL: 120, Records: []Record{{Content: `"bootstrap"`}}}}
	if e := c.CreateClaimedZone(dom, ns, data); e != nil || posts != 1 {
		t.Fatal("create with lost ACK", posts, e)
	}
	if e := c.CreateClaimedZone(dom, ns, nil); e != nil || posts != 1 {
		t.Fatal("reissue", posts, e)
	}
	if _, e := c.GetZone("another.example.test"); !errors.Is(e, ErrChildClaim) {
		t.Fatal("cross-zone access", e)
	}
	orig := current.Account
	current.Account = "foreign"
	recordReads = 0
	for _, op := range []func() error{func() error { return c.SetRecords(dom, dom, "A", []RecordEntry{{Content: "192.0.2.1"}}, 60) }, func() error { return c.CreateClaimedZone(dom, ns, data) }, func() error { _, e := c.GetZone(dom); return e }, func() error { return c.DeleteZone(dom) }, func() error { return c.EnableDNSSEC(dom) }, func() error { return c.SetChildZoneSuspended(dom, true) }} {
		if e := op(); !errors.Is(e, ErrChildClaim) {
			t.Fatal("unowned access", e)
		}
	}
	if recordReads != 0 || writes != 0 || posts != 1 {
		t.Fatal("read or mutated another tenant", recordReads, writes, posts)
	}
	current.Account = orig
	current.RRsets[1].Records[0].Disabled = true
	if e := c.DeleteZone(dom); !errors.Is(e, ErrChildClaim) || writes != 0 {
		t.Fatal("disabled NS", e, writes)
	}
	current.RRsets[1].Records[0].Disabled = false
	if e := c.DeleteRRset(dom, dom, "NS"); !errors.Is(e, ErrChildClaim) || writes != 0 {
		t.Fatal("apex NS mutation", e)
	}
	drop = true
	if e := c.SetRecords(dom, dom, "A", []RecordEntry{{Content: "192.0.2.1"}}, 60); !errors.Is(e, ErrChildClaim) {
		t.Fatal("accepted missing record", e)
	}
	drop = false
	if e := c.SetRecords(dom, dom, "A", []RecordEntry{{Content: "192.0.2.1"}}, 60); e != nil {
		t.Fatal(e)
	}
	keepDelete = true
	if e := c.DeleteZone(dom); !errors.Is(e, ErrChildClaim) {
		t.Fatal("accepted spurious delete", e)
	}
	keepDelete = false
	if e := c.DeleteZone(dom); e != nil {
		t.Fatal(e)
	}
	if e := c.EnsureZone(dom, ns); !IsNotFound(e) || posts != 1 {
		t.Fatal("non-fulfillment recreated stale child", e)
	}
}
