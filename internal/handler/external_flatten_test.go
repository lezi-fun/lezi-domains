package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

func flatReply(q dnsmessage.Message, terminal string, mode int) dnsmessage.Message {
	q.Response = true
	q.RecursionAvailable = true
	q.AuthenticData = true
	question := q.Questions[0]
	target := strings.TrimSuffix(question.Name.String(), ".")
	name := target
	if terminal != "" {
		name = terminal
		q.Answers = append(q.Answers, extTestAnswer(target, dnsmessage.TypeCNAME, &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(name + ".")}))
	}
	if mode == 8 || mode == 9 && question.Type == dnsmessage.TypeAAAA {
		rr := extTestAnswer("example.net", dnsmessage.TypeSOA, &dnsmessage.SOAResource{NS: dnsmessage.MustNewName("ns.example.net."), MBox: dnsmessage.MustNewName("admin.example.net."), MinTTL: 93})
		q.Authorities = []dnsmessage.Resource{rr}
		return q
	}
	var body dnsmessage.ResourceBody
	switch question.Type {
	case dnsmessage.TypeA:
		body = &dnsmessage.AResource{A: [4]byte{93, 184, 216, byte(40 + mode)}}
	case dnsmessage.TypeAAAA:
		var addr [16]byte
		copy(addr[:], net.ParseIP("2606:4700:4700::").To16())
		addr[15] = byte(40 + mode)
		body = &dnsmessage.AAAAResource{AAAA: addr}
	}
	rr := extTestAnswer(name, question.Type, body)
	rr.Header.TTL = 111
	q.Answers = append(q.Answers, rr)
	if mode == 3 && question.Type == dnsmessage.TypeA {
		q.Answers[len(q.Answers)-1].Body = &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}
	}
	if mode == 4 {
		q.ID++
	}
	if mode == 5 {
		q.RCode = dnsmessage.RCodeServerFailure
	}
	if mode == 6 {
		q.Answers[len(q.Answers)-1].Header.TTL = 0
	}
	return q
}
func TestSignedFlattenResolver(t *testing.T) {
	z := "managed.example.net"
	req, _ := extNormalize(z, ExternalRRset{Name: "@", Type: "ALIAS", TTL: 180, Values: []string{"target.example.net"}})
	for _, caseN := range []int{0, 3, 4, 5, 6, 7, 8, 9, 10, 11} {
		t.Run(fmt.Sprint(caseN), func(t *testing.T) {
			got, ttl, ad, e := resolveFlat(t.Context(), func(ctx context.Context, q dnsmessage.Message) (dnsmessage.Message, error) {
				if q.CheckingDisabled || !q.RecursionDesired || !q.AuthenticData || len(q.Additionals) != 1 {
					t.Error("query not constrained")
				}
				terminal := "edge.example.net"
				if caseN == 7 && q.Questions[0].Type == dnsmessage.TypeAAAA {
					terminal = "another.example.net"
				}
				if caseN == 10 {
					terminal = z
				}
				r := flatReply(q, terminal, caseN)
				if caseN == 11 {
					r.AuthenticData = false
				}
				return r, nil
			}, z, req)
			switch caseN {
			case 0:
				if e != nil || len(got) != 2 || ttl != 111 || !ad {
					t.Fatal(got, ttl, ad, e)
				}
			case 9:
				if e != nil || len(got) != 1 || ttl != 93 || got[0].Type != "A" {
					t.Fatal(got, ttl, e)
				}
			case 11:
				if e != nil || ad {
					t.Fatal(e, ad)
				}
			default:
				if e == nil {
					t.Fatal("unsafe response allowed", got)
				}
			}
		})
	}
	// Responses cannot supply glue, unapproved names, mismatched type or an
	// unbounded chain; NODATA requires a terminal SOA.
	for _, mode := range []string{"glue", "wrong-owner", "wrong-type", "chain", "duplicate", "no-soa", "truncated", "no-ra", "cd"} {
		_, _, _, e := resolveFlat(t.Context(), func(ctx context.Context, q dnsmessage.Message) (dnsmessage.Message, error) {
			r := flatReply(q, "", 0)
			switch mode {
			case "glue":
				r.Additionals = r.Answers
				r.Answers = nil
			case "wrong-owner":
				r.Answers[0].Header.Name = dnsmessage.MustNewName("other.example.net.")
			case "wrong-type":
				r.Answers[0].Body = &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(z + ".")}
			case "chain":
				r.Answers = nil
				name := strings.TrimSuffix(q.Questions[0].Name.String(), ".")
				for i := 0; i < 15; i++ {
					next := fmt.Sprintf("chain-%d.example.net", i)
					r.Answers = append(r.Answers, extTestAnswer(name, dnsmessage.TypeCNAME, &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(next + ".")}))
					name = next
				}
			case "duplicate":
				r.Answers = append(r.Answers, extTestAnswer(strings.TrimSuffix(q.Questions[0].Name.String(), "."), dnsmessage.TypeCNAME, &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName("other.example.net.")}))
			case "no-soa":
				r.Answers = nil
			case "truncated":
				r.Truncated = true
			case "no-ra":
				r.RecursionAvailable = false
			case "cd":
				r.CheckingDisabled = true
			}
			return r, nil
		}, z, req)
		if e == nil {
			t.Fatalf("unsafe response %s", mode)
		}
	}
}

func TestSignedFlattenDurableLifecycle(t *testing.T) {
	z := "signed.example.net"
	fq := z + "."
	row := models.ExternalDomain{Name: z, Marker: "flat-fixture", State: "ready"}
	pd := &extFixturePDNS{zones: map[string]powerdns.Zone{fq: {Name: fq, Kind: "Master", Account: row.Marker, DNSsec: true, APIRectify: true, RRsets: []powerdns.RRset{
		{Name: fq, Type: "NS", Records: []powerdns.Record{{Content: "ns1.example.net."}, {Content: "ns2.example.net."}}},
		{Name: fq, Type: "TXT", TTL: 120, Records: []powerdns.Record{{Content: `"keep"`}}},
	}}}}
	var presigned atomic.Bool
	var lostAck atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/metadata"):
			if presigned.Load() {
				json.NewEncoder(w).Encode([]map[string]any{{"kind": "PRESIGNED", "metadata": []string{"1"}}})
			} else {
				w.Write([]byte("[]"))
			}
			return
		case strings.HasSuffix(r.URL.Path, "/cryptokeys"):
			w.Write([]byte(`[{"keytype":"csk","active":true,"published":true}]`))
			return
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/zones/"):
			pd.mu.Lock()
			v := pd.zones[fq]
			pd.mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"name": v.Name, "account": v.Account, "kind": v.Kind, "dnssec": v.DNSsec, "api_rectify": v.APIRectify, "rrsets": v.RRsets})
			return
		case r.Method == "PATCH" && lostAck.Load():
			recorder := httptest.NewRecorder()
			pd.ServeHTTP(recorder, r)
			w.WriteHeader(502)
			return
		}
		pd.ServeHTTP(w, r)
	}))
	defer srv.Close()
	h := newAliasAPITest(t, srv.URL, &row)
	var mode atomic.Int32
	lookup := func(ctx context.Context, q dnsmessage.Message) (dnsmessage.Message, error) {
		m := int(mode.Load())
		if m == 99 {
			return dnsmessage.Message{}, errors.New("offline")
		}
		return flatReply(q, "edge.example.net", m), nil
	}
	h.handler.flattenLookup = lookup
	req := map[string]any{"name": "@", "type": "CNAME", "ttl": 120, "values": []string{"target.example.net"}}
	dbRow := func() models.ExternalDomain {
		t.Helper()
		var r models.ExternalDomain
		if e := h.handler.db.First(&r, row.ID).Error; e != nil {
			t.Fatal(e)
		}
		return r
	}
	state := func() *flatState {
		t.Helper()
		s, e := readFlat(dbRow())
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	data := func() map[string]any { return h.call(t, h.owner, "GET", nil, 200) }
	status := func() string { return data()["apex_flatten"].(map[string]any)["state"].(string) }
	setDue := func() {
		t.Helper()
		if e := h.handler.db.Model(&models.ExternalDomain{}).Where("id=?", row.ID).UpdateColumn("apex_flatten_due", time.Now().UTC().Add(-time.Second)).Error; e != nil {
			t.Fatal(e)
		}
	}
	restart := func() *ExternalDomainHandler {
		a := NewExternalDomainHandler(h.handler.db, h.cfg)
		a.flattenLookup = lookup
		return a
	}
	refresh := func() {
		t.Helper()
		setDue()
		if e := restart().refreshFlat(t.Context(), row.ID, time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
	}
	// A presigned or unknown signer never enters the materialization path.
	presigned.Store(true)
	h.call(t, h.owner, "POST", req, 422)
	presigned.Store(false)
	for _, m := range []int32{3, 8, 99} {
		mode.Store(m)
		h.call(t, h.owner, "POST", req, 422)
	}
	if state() != nil {
		t.Fatal("rejected lookup persisted intent")
	}
	mode.Store(0)
	dependency := models.ExternalDomain{Name: "edge.example.net", UserID: h.other, State: "ready", Marker: "dependency-fixture"}
	if e := h.handler.db.Create(&dependency).Error; e != nil {
		t.Fatal(e)
	}
	h.call(t, h.owner, "POST", req, 422)
	if e := h.handler.db.Delete(&dependency).Error; e != nil {
		t.Fatal(e)
	}

	mode.Store(0)
	// Manual addresses aren't converted or deleted without consent.
	manual := map[string]any{"name": "@", "type": "A", "ttl": 60, "values": []string{"93.184.216.12"}}
	h.call(t, h.owner, "POST", manual, 204)
	h.call(t, h.owner, "POST", req, 409)
	manual["revision"] = aliasRecord(t, data(), "A", "@")["revision"]
	h.call(t, h.owner, "DELETE", manual, 204)
	// A correct write stays confirmed despite losing the HTTP acknowledgement.
	lostAck.Store(true)
	h.call(t, h.owner, "POST", req, 204)
	lostAck.Store(false)
	if status() != "fresh" || state().Published[0].TTL != 111 {
		t.Fatal("unexpected state", data())
	}
	rev := aliasRecord(t, data(), "ALIAS", "@")["revision"]
	req["revision"] = rev
	h.call(t, h.other, "PUT", req, 404)
	h.call(t, h.owner, "POST", manual, 409)
	// Restart and refresh with changed address and one genuine NODATA family.
	mode.Store(9)
	refresh()
	if len(state().Published) != 1 || state().Published[0].Type != "A" || state().Published[0].TTL != 93 || aliasRecord(t, data(), "ALIAS", "@")["revision"] != rev {
		t.Fatal(state())
	}
	mode.Store(99)
	refresh()
	if status() != "stale" || len(state().Published) != 1 {
		t.Fatal("transient failure lost data")
	}
	// Simulate clock passage while preserving real owned RRset snapshot.
	s := state()
	s.LastOK = time.Now().UTC().Add(-25 * time.Hour)
	s.FreshUntil = s.LastOK.Add(time.Minute)
	now := time.Now().UTC().Add(-time.Second)
	if e := flatSave(h.handler.db, dbRow(), s, &now); e != nil {
		t.Fatal(e)
	}
	refresh()
	if status() != "expired" || len(state().Published) != 0 {
		t.Fatal("expired managed records not withdrawn")
	}
	if aliasRecord(t, data(), "TXT", "@")["values"].([]any)[0] != `"keep"` {
		t.Fatal("unrelated TXT lost")
	}
	mode.Store(1)
	refresh()
	if status() != "fresh" || len(state().Published) != 2 {
		t.Fatal("did not recover")
	}
	// Reject stale revision and protect an out-of-band record/comment mutation.
	bad := map[string]any{"name": "@", "type": "CNAME", "ttl": 123, "values": []string{"new.example.net"}, "revision": "stale"}
	h.call(t, h.owner, "PUT", bad, 409)
	pd.mu.Lock()
	v := pd.zones[fq]
	original := append([]powerdns.RRset{}, v.RRsets...)
	for i := range v.RRsets {
		if v.RRsets[i].Type == "AAAA" {
			v.RRsets[i].Comments = nil
		}
	}
	pd.zones[fq] = v
	pd.mu.Unlock()
	refresh()
	if status() != "conflict" {
		t.Fatal(data())
	}
	h.call(t, h.owner, "DELETE", req, 409)
	pd.mu.Lock()
	v.RRsets = original
	pd.zones[fq] = v
	pd.mu.Unlock()
	refresh()
	// Dropped actual mutation returns unknown, durable intent remains through
	// restart, and complete readback is required before acknowledgement.
	req["ttl"] = 130
	req["values"] = []string{"new.example.net"}
	pd.mu.Lock()
	pd.dropPatch = true
	pd.mu.Unlock()
	h.call(t, h.owner, "PUT", req, 502)
	if s := state(); !s.Writing || status() != "pending" {
		t.Fatal(s)
	}
	pd.mu.Lock()
	pd.dropPatch = false
	pd.mu.Unlock()
	refresh()
	if status() != "fresh" || aliasRecord(t, data(), "ALIAS", "@")["values"].([]any)[0] != "new.example.net." {
		t.Fatal(data())
	}
	h.call(t, h.owner, "DELETE", req, 409)
	req["revision"] = aliasRecord(t, data(), "ALIAS", "@")["revision"]
	// The real scheduler, not only a single manually invoked queue step,
	// picks up a due durable row on a fresh handler instance.
	mode.Store(2)
	setDue()
	schedulerCtx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); restart().StartHostedApexRefresh(schedulerCtx) }()
	deadline := time.Now().Add(5 * time.Second)
	updated := false
	for time.Now().Before(deadline) {
		if s := state(); s != nil && !s.Writing && len(s.Published) == 2 && s.Published[0].Values[0] == "93.184.216.42" {
			updated = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	stop()
	<-done
	if !updated {
		t.Fatal("scheduler did not refresh due journal")
	}
	h.cfg.PowerDNS.HostedApexAlias = "off"
	h.call(t, h.owner, "DELETE", req, 204)
	if state() != nil || dbRow().ApexFlattenDue != nil || len(data()["records"].([]any)) != 1 {
		t.Fatal("delete did not clear durable task")
	}
}
