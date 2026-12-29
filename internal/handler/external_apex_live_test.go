package handler

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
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
	query := func(typ dnsmessage.Type) []dnsmessage.Resource {
		t.Helper()
		c, e := net.DialTimeout("udp", dnsAddr, 2*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		msg := dnsmessage.Message{Header: dnsmessage.Header{ID: 557}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(fq), Type: typ, Class: dnsmessage.ClassINET}}}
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
	if e := pd.EnableDNSSEC(z); e != nil {
		t.Fatal(e)
	}
	cap := h.call(t, h.owner, "GET", nil, 200)["apex_alias"].(map[string]any)
	if cap["reason"] != "signed" {
		t.Fatal("real signed zone not gated", cap)
	}
	h.call(t, h.owner, "POST", arg, 422)
	t.Log("real PowerDNS member API CRUD + UDP A, AAAA, SOA, NS, TXT, no apex CNAME; stale and other-owner deletes refused; signed zone refused")
}
