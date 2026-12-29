package handler

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

// Optional, fully local. No production endpoint, account or resolver is accepted.
// Exercises a member's HTTP routes, real 5.x authority, API and UDP/53 format.
// The pinned recursive fixture can answer only example.net. names.
func TestHostedApexAliasWire(t *testing.T) {
	binary := os.Getenv("TEST_PDNS_BINARY")
	if binary == "" {
		t.Skip("set TEST_PDNS_BINARY, TEST_PDNS_SQLITE_SCHEMA and TEST_PDNS_MODULE_DIR for disposable PowerDNS")
	}
	tmp := t.TempDir()
	resolver, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var edge atomic.Uint32
	edge.Store(41)
	resolverDone := make(chan struct{})
	go func() {
		defer close(resolverDone)
		buf := make([]byte, 4096)
		for {
			n, addr, err := resolver.ReadFrom(buf)
			if err != nil {
				return
			}
			var msg dnsmessage.Message
			if msg.Unpack(buf[:n]) != nil || len(msg.Questions) != 1 {
				continue
			}
			q := msg.Questions[0]
			msg.Header.Response = true
			msg.Header.RecursionAvailable = true
			msg.Answers = nil
			msg.Authorities = nil
			msg.Additionals = nil
			suffix := byte(edge.Load())
			switch strings.ToLower(q.Name.String()) {
			case "edge.example.net.":
			case "next.example.net.":
				suffix = 42
			default:
				msg.Header.RCode = dnsmessage.RCodeNameError
			}
			if msg.Header.RCode == dnsmessage.RCodeSuccess {
				var body dnsmessage.ResourceBody
				switch q.Type {
				case dnsmessage.TypeA:
					body = &dnsmessage.AResource{A: [4]byte{192, 0, 2, suffix}}
				case dnsmessage.TypeAAAA:
					var b [16]byte
					copy(b[:], net.ParseIP("2001:db8::").To16())
					b[15] = suffix
					body = &dnsmessage.AAAAResource{AAAA: b}
				}
				if body != nil {
					msg.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: dnsmessage.ClassINET, TTL: 1}, Body: body}}
				}
			}
			p, e := msg.Pack()
			if e == nil {
				_, _ = resolver.WriteTo(p, addr)
			}
		}
	}()
	defer func() { resolver.Close(); <-resolverDone }()
	db := filepath.Join(tmp, "zone.db")
	cmd := exec.Command("python3", "-c", "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.executescript(open(sys.argv[2]).read()); c.close()", db, os.Getenv("TEST_PDNS_SQLITE_SCHEMA"))
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("initial schema: %v %s", e, out)
	}
	port := func() int {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	apiPort, dnsPort := port(), port()
	dnsAddr := fmt.Sprintf("127.0.0.1:%d", dnsPort)
	conf := fmt.Sprintf("launch=gsqlite3\ngsqlite3-database=%s\ngsqlite3-dnssec=yes\nmodule-dir=%s\nsocket-dir=%s\nlocal-address=127.0.0.1\nlocal-port=%d\nwebserver=yes\nwebserver-address=127.0.0.1\nwebserver-port=%d\napi=yes\napi-key=fixture\nsecurity-poll-suffix=\nonly-notify=127.0.0.1/32\nresolver=%s\nexpand-alias=yes\ncache-ttl=0\nquery-cache-ttl=0\nnegquery-cache-ttl=0\n", db, os.Getenv("TEST_PDNS_MODULE_DIR"), tmp, dnsPort, apiPort, resolver.LocalAddr())
	if e := os.WriteFile(filepath.Join(tmp, "pdns.conf"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	cmd = exec.Command(binary, "--control-console=yes", "--config-dir="+tmp, "--guardian=no", "--daemon=no", "--disable-syslog=yes")
	stdin, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	defer stdin.Close()
	var log bytes.Buffer
	cmd.Stdout = &log
	cmd.Stderr = &log
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	base := fmt.Sprintf("http://127.0.0.1:%d", apiPort)
	pd := powerdns.NewClient(base, "fixture")
	var up bool
	for i := 0; i < 80; i++ {
		if pd.Ping(t.Context()) == nil {
			up = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !up {
		t.Fatal("test authority did not start")
	}
	z := "apex-wire.example.net"
	fq := z + "."
	row := models.ExternalDomain{Name: z, Marker: "hosted-test", State: "ready"}
	if e := pd.CreateExternalZone(z, row.Marker, []string{"ns1.example.net.", "ns2.example.net."}); e != nil {
		t.Fatal(e)
	}
	h := newAliasAPITest(t, base, &row)
	data := h.call(t, h.owner, "GET", nil, 200)
	if cap := data["apex_alias"].(map[string]any); cap["available"] != true {
		t.Fatalf("real authority unavailable: %+v", cap)
	}
	wireQuery := func(name string, typ dnsmessage.Type, do bool) []dnsmessage.Resource {
		t.Helper()
		c, e := net.DialTimeout("udp", dnsAddr, 2*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		msg := dnsmessage.Message{Header: dnsmessage.Header{ID: 557}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: typ, Class: dnsmessage.ClassINET}}}
		if do {
			var opt dnsmessage.ResourceHeader
			if e := opt.SetEDNS0(1232, 0, true); e != nil {
				t.Fatal(e)
			}
			msg.Additionals = []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}}
		}
		p, e := msg.Pack()
		if e != nil {
			t.Fatal(e)
		}
		if _, e = c.Write(p); e != nil {
			t.Fatal(e)
		}
		ans := make([]byte, 4096)
		n, e := c.Read(ans)
		if e != nil {
			t.Fatal(e)
		}
		var got dnsmessage.Message
		if got.Unpack(ans[:n]) != nil || !got.Response || got.ID != 557 || !got.Authoritative || got.RCode != dnsmessage.RCodeSuccess {
			t.Fatalf("bad authoritative wire answer %v: %+v", typ, got.Header)
		}
		return got.Answers
	}
	query := func(typ dnsmessage.Type) []dnsmessage.Resource { return wireQuery(fq, typ, false) }
	checkWire := func(suffix byte) {
		t.Helper()
		for _, typ := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
			answers := query(typ)
			if len(answers) != 1 || answers[0].Header.Name.String() != fq || answers[0].Header.Type != typ {
				t.Fatalf("flattened %v: %+v", typ, answers)
			}
			switch v := answers[0].Body.(type) {
			case *dnsmessage.AResource:
				if v.A != [4]byte{192, 0, 2, suffix} {
					t.Fatal(v)
				}
			case *dnsmessage.AAAAResource:
				if v.AAAA[15] != suffix || v.AAAA[0] != 0x20 {
					t.Fatal(v)
				}
			default:
				t.Fatal("not an address answer")
			}
		}
		if len(query(dnsmessage.TypeCNAME)) != 0 || len(query(dnsmessage.TypeNS)) != 2 || len(query(dnsmessage.TypeSOA)) != 1 || len(query(dnsmessage.TypeTXT)) != 1 {
			t.Fatal("CNAME appeared or authority/TXT lost")
		}
	}
	h.call(t, h.owner, "POST", map[string]any{"name": "@", "type": "TXT", "ttl": 300, "values": []string{`"preserve"`}}, 204)
	arg := map[string]any{"name": "@", "type": "CNAME", "ttl": 300, "values": []string{"edge.example.net"}}
	h.call(t, h.owner, "POST", arg, 204)
	// Two genuine simultaneous member requests start with the same observed
	// revision and distinct TTLs. Exactly one may replace the authoritative
	// RRset; the other must refresh, not overwrite it.
	original := aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), "ALIAS", "@")["revision"]
	type outcome struct{ code, ttl int }
	results := make(chan outcome, 2)
	start := make(chan struct{})
	for _, ttl := range []int{410, 420} {
		go func(ttl int) {
			<-start
			code, _ := doJSON(h.engine, "PUT", h.path, map[string]any{"name": "@", "type": "CNAME", "values": []string{"edge.example.net"}, "ttl": ttl, "revision": original}, "X-Test-UID", fmt.Sprint(h.owner))
			results <- outcome{code, ttl}
		}(ttl)
	}
	close(start)
	first, second := <-results, <-results
	if first.code != 204 {
		first, second = second, first
	}
	if first.code != 204 || second.code != 409 || aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), "ALIAS", "@")["ttl"] != float64(first.ttl) {
		t.Fatalf("concurrent edit: %+v %+v", first, second)
	}
	checkWire(41)
	// Move the upstream address without changing the FEOK record.
	edge.Store(43)
	time.Sleep(1100 * time.Millisecond)
	checkWire(43)
	a := aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), "ALIAS", "@")
	if a["values"].([]any)[0] != "edge.example.net." {
		t.Fatal(a)
	}
	arg["revision"] = a["revision"]
	arg["values"] = []string{"next.example.net."}
	h.call(t, h.owner, "PUT", arg, 204)
	checkWire(42)
	h.call(t, h.owner, "DELETE", arg, 409)
	arg["revision"] = aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), "ALIAS", "@")["revision"]
	h.call(t, h.other, "DELETE", arg, 404)
	h.call(t, h.owner, "DELETE", arg, 204)
	if len(query(dnsmessage.TypeA)) != 0 || len(query(dnsmessage.TypeAAAA)) != 0 || len(query(dnsmessage.TypeSOA)) != 1 || len(query(dnsmessage.TypeNS)) != 2 {
		t.Fatal("delete did not preserve authority or removed wrong data")
	}
	h.call(t, h.owner, "POST", map[string]any{"name": "@", "type": "CNAME", "ttl": 300, "values": []string{"edge.example.net."}}, 204)
	if e := pd.EnableDNSSEC(z); e != nil {
		t.Fatal(e)
	}

	h.handler.flattenLookup = func(ctx context.Context, q dnsmessage.Message) (dnsmessage.Message, error) {
		// Trusted validating resolver fixture, local and deterministic.
		q.Response = true
		q.RecursionAvailable = true
		q.AuthenticData = true
		question := q.Questions[0]
		suffix := byte(edge.Load())
		var body dnsmessage.ResourceBody
		switch question.Type {
		case dnsmessage.TypeA:
			body = &dnsmessage.AResource{A: [4]byte{93, 184, 216, suffix}}
		case dnsmessage.TypeAAAA:
			var b [16]byte
			copy(b[:], net.ParseIP("2606:4700:4700::").To16())
			b[15] = suffix
			body = &dnsmessage.AAAAResource{AAAA: b}
		}
		q.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: question.Name, Type: question.Type, Class: dnsmessage.ClassINET, TTL: 60}, Body: body}}
		return q, nil
	}
	cap := h.call(t, h.owner, "GET", nil, 200)["apex_alias"].(map[string]any)
	if cap["available"] != true || cap["mode"] != "managed" {
		t.Fatal("actual live-signing authority not detected", cap)
	}
	arg = map[string]any{"name": "@", "type": "CNAME", "ttl": 300, "values": []string{"edge.example.net."}, "revision": aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), "ALIAS", "@")["revision"]}
	h.call(t, h.owner, "PUT", arg, 204)
	actual, e := pd.GetZone(z)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range actual.RRsets {
		if r.Type == "ALIAS" {
			t.Fatal("signed zone contains native ALIAS")
		}
	}
	// Verify signatures cryptographically against actual DNSKEY wire RDATA.
	keys := wireQuery(fq, dnsmessage.Type(48), true)
	var key []byte
	for _, r := range keys {
		if r.Header.Type == dnsmessage.Type(48) {
			key = append([]byte{}, r.Body.(*dnsmessage.UnknownResource).Data...)
		}
	}
	if len(key) != 68 || key[3] != 13 {
		t.Fatal("no ECDSA P-256 DNSKEY", len(key))
	}
	checkSigned := func(suffix byte) {
		t.Helper()
		for _, typ := range []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA} {
			rr := wireQuery(fq, typ, true)
			verifyFlatWireSignature(t, fq, key, typ, rr)
			for _, r := range rr {
				switch a := r.Body.(type) {
				case *dnsmessage.AResource:
					if a.A[3] != suffix {
						t.Fatal(a)
					}
				case *dnsmessage.AAAAResource:
					if a.AAAA[15] != suffix {
						t.Fatal(a)
					}
				}
			}
		}
		if len(query(dnsmessage.TypeCNAME)) != 0 || len(query(dnsmessage.TypeNS)) != 2 || len(query(dnsmessage.TypeTXT)) != 1 {
			t.Fatal("authority lost or literal CNAME")
		}
	}
	checkSigned(43)
	// DNSKEY's digest must match the cryptographic DS supplied by PowerDNS.
	// Parent DS stays untouched in production; publish it only in a disposable
	// local example.net parent to also test the actual DS wire response.
	cryptoKeys, e := pd.GetCryptoKeys(z)
	if e != nil || len(cryptoKeys) != 1 || len(cryptoKeys[0].DS) == 0 {
		t.Fatal("DS missing", e)
	}
	if e = pd.CreateExternalZone("example.net", "fixture-parent", []string{"ns1.example.org.", "ns2.example.org."}); e != nil {
		t.Fatal(e)
	}
	if e = pd.EnableDNSSEC("example.net"); e != nil {
		t.Fatal(e)
	}
	ds := ""
	digest := sha256.Sum256(append(flatNameWire(fq), key...))
	for _, candidate := range cryptoKeys[0].DS {
		parts := strings.Fields(candidate)
		if len(parts) == 4 && parts[2] == "2" && strings.EqualFold(parts[3], hex.EncodeToString(digest[:])) {
			ds = candidate
			break
		}
	}
	if ds == "" {
		t.Fatal("DS does not match DNSKEY", cryptoKeys[0].DS)
	}
	if e = pd.ReplaceExternalSets("example.net", []powerdns.RRset{
		{Name: fq, Type: "NS", TTL: 60, ChangeType: "REPLACE", Records: []powerdns.Record{{Content: "ns1.example.net."}, {Content: "ns2.example.net."}}},
		{Name: fq, Type: "DS", TTL: 60, ChangeType: "REPLACE", Records: []powerdns.Record{{Content: ds}}},
	}); e != nil {
		t.Fatal(e)
	}
	gotDS := wireQuery(fq, dnsmessage.Type(43), true)
	foundDS := false
	for _, r := range gotDS {
		if r.Header.Type == dnsmessage.Type(43) {
			v := r.Body.(*dnsmessage.UnknownResource).Data
			foundDS = len(v) == 36 && bytes.Equal(v[4:], digest[:])
		}
	}
	if !foundDS {
		t.Fatal("parent DS not published over wire", gotDS)
	}
	stable := aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), "ALIAS", "@")["revision"]
	edge.Store(44)
	now := time.Now().UTC()
	if e = h.handler.db.Model(&models.ExternalDomain{}).Where("id=?", row.ID).UpdateColumn("apex_flatten_due", now.Add(-time.Second)).Error; e != nil {
		t.Fatal(e)
	}
	if e = h.handler.refreshFlat(t.Context(), row.ID, now); e != nil {
		t.Fatal(e)
	}
	checkSigned(44)
	view := h.call(t, h.owner, "GET", nil, 200)
	if aliasRecord(t, view, "ALIAS", "@")["revision"] != stable || view["apex_flatten"].(map[string]any)["state"] != "fresh" {
		t.Fatal(view)
	}
	signedResults := make(chan int, 2)
	gate := make(chan struct{})
	for _, target := range []string{"newa.example.net", "newb.example.net"} {
		go func(target string) {
			<-gate
			status, _ := doJSON(h.engine, "PUT", h.path, map[string]any{"name": "@", "type": "CNAME", "values": []string{target}, "ttl": 120, "revision": stable}, "X-Test-UID", fmt.Sprint(h.owner))
			signedResults <- status
		}(target)
	}
	close(gate)
	aCode, bCode := <-signedResults, <-signedResults
	if !(aCode == 204 && bCode == 409 || bCode == 204 && aCode == 409) {
		t.Fatalf("signed concurrent updates %d %d", aCode, bCode)
	}
	checkSigned(44)
	arg["revision"] = aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), "ALIAS", "@")["revision"]
	h.call(t, h.other, "DELETE", arg, 404)
	h.call(t, h.owner, "DELETE", arg, 204)
	if len(query(dnsmessage.TypeA)) != 0 || len(query(dnsmessage.TypeAAAA)) != 0 || len(query(dnsmessage.TypeTXT)) != 1 {
		t.Fatal("managed delete touched unrelated data")
	}
	t.Log("real PowerDNS DNSSEC: signed A+AAAA verified cryptographically before/after refresh, DNSKEY/DS digest matched, parent DS wire, no literal apex CNAME/ALIAS, owner and unrelated NS/SOA/TXT preserved")
}

func flatNameWire(n string) []byte {
	v := []byte{}
	for _, label := range strings.Split(strings.TrimSuffix(strings.ToLower(n), "."), ".") {
		v = append(v, byte(len(label)))
		v = append(v, []byte(label)...)
	}
	return append(v, 0)
}
func verifyFlatWireSignature(t *testing.T, name string, key []byte, typ dnsmessage.Type, rr []dnsmessage.Resource) {
	t.Helper()
	var sig []byte
	var data [][]byte
	for _, r := range rr {
		if r.Header.Type == dnsmessage.Type(46) {
			v := r.Body.(*dnsmessage.UnknownResource).Data
			if len(v) > 18 && binary.BigEndian.Uint16(v[:2]) == uint16(typ) {
				sig = v
			}
		}
		switch v := r.Body.(type) {
		case *dnsmessage.AResource:
			data = append(data, v.A[:])
		case *dnsmessage.AAAAResource:
			data = append(data, v.AAAA[:])
		}
	}
	signer := flatNameWire(name)
	n := 18 + len(signer)
	if len(sig) != n+64 || !bytes.Equal(sig[18:n], signer) || sig[2] != 13 || len(data) == 0 {
		t.Fatal("missing or malformed signed address RRset", rr)
	}
	now := uint32(time.Now().Unix())
	if binary.BigEndian.Uint32(sig[8:12]) < now || binary.BigEndian.Uint32(sig[12:16]) > now {
		t.Fatal("signature time invalid")
	}
	sort.Slice(data, func(i, j int) bool { return bytes.Compare(data[i], data[j]) < 0 })
	b := append([]byte{}, sig[:n]...)
	for _, rd := range data {
		b = append(b, signer...)
		b = binary.BigEndian.AppendUint16(b, uint16(typ))
		b = binary.BigEndian.AppendUint16(b, 1)
		b = append(b, sig[4:8]...)
		b = binary.BigEndian.AppendUint16(b, uint16(len(rd)))
		b = append(b, rd...)
	}
	hash := sha256.Sum256(b)
	pub := ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(key[4:36]), Y: new(big.Int).SetBytes(key[36:68])}
	if !ecdsa.Verify(&pub, hash[:], new(big.Int).SetBytes(sig[n:n+32]), new(big.Int).SetBytes(sig[n+32:])) {
		t.Fatal("RRSIG failed cryptographic verification")
	}
}
