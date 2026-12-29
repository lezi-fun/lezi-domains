package powerdns

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"testing"
	"time"
)

// Optional test, always creates a fresh SQLite file, private API key and two
// loopback listeners. Never accepts an existing authority, account or API URL.
func TestRegistrarChildDisposablePDNS(t *testing.T) {
	binary := os.Getenv("TEST_PDNS_BINARY")
	if binary == "" {
		t.Skip("needs a locally installed PowerDNS and gsqlite3 module")
	}
	module, schema := os.Getenv("TEST_PDNS_MODULE_DIR"), os.Getenv("TEST_PDNS_SQLITE_SCHEMA")
	tmp := t.TempDir()
	db := filepath.Join(tmp, "dns.sqlite")
	cmd := exec.Command("python3", "-c", "import sqlite3,sys; db=sqlite3.connect(sys.argv[1]); db.executescript(open(sys.argv[2]).read()); db.close()", db, schema)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("build empty fixture: %s %v", out, e)
	}
	port := func() int {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	api, dns := port(), port()
	var keyBytes [24]byte
	rand.Read(keyBytes[:])
	key := hex.EncodeToString(keyBytes[:])
	conf := fmt.Sprintf("launch=gsqlite3\ngsqlite3-database=%s\ngsqlite3-dnssec=yes\nmodule-dir=%s\nsocket-dir=%s\nlocal-address=127.0.0.1\nlocal-port=%d\nwebserver=yes\nwebserver-address=127.0.0.1\nwebserver-port=%d\napi=yes\napi-key=%s\nonly-notify=127.0.0.1/32\nsecurity-poll-suffix=\n", db, module, tmp, dns, api, key)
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
	base := NewClient(fmt.Sprintf("http://127.0.0.1:%d", api), key)
	var up bool
	for i := 0; i < 80; i++ {
		if base.Ping(t.Context()) == nil {
			up = true
			break
		}
		time.Sleep(60 * time.Millisecond)
	}
	if !up {
		t.Fatal("temporary authority did not start")
	}
	dom := "record-bootstrap.example.test"
	ns := []string{"ns1.example.test.", "ns2.example.test.", "ns3.example.test.", "ns4.example.test."}
	marker := "ldc-11111111111111111111111111111111"
	c, e := base.WithChildClaim(dom, marker, ns)
	if e != nil {
		t.Fatal(e)
	}
	initial := []RRset{{Name: dom + ".", Type: "A", TTL: 3600, Records: []Record{{Content: "192.0.2.20"}}}, {Name: dom + ".", Type: "AAAA", TTL: 3600, Records: []Record{{Content: "2001:db8::7"}}}, {Name: dom + ".", Type: "TXT", TTL: 3600, Records: []Record{{Content: `"key=sample"`}}}}
	if e := c.CreateClaimedZone(dom, ns, initial); e != nil {
		t.Fatal("atomic bootstrap", e)
	}
	zone, e := c.GetZone(dom)
	if e != nil {
		t.Fatal(e)
	}
	found := map[string]bool{}
	for _, r := range zone.RRsets {
		if r.Name != dom+"." {
			continue
		}
		switch r.Type {
		case "SOA":
			found["SOA"] = len(r.Records) == 1 && !r.Records[0].Disabled
		case "NS":
			found["NS"] = len(r.Records) == 4
		}
		for _, want := range initial {
			if r.Type == want.Type && r.TTL == want.TTL && sameClaimRecords(r.Records, want.Records) {
				found[r.Type] = true
			}
		}
	}
	for _, typ := range []string{"SOA", "NS", "A", "AAAA", "TXT"} {
		if !found[typ] {
			t.Fatalf("missing bootstrap %s: %+v", typ, zone.RRsets)
		}
	}
	// Verify the DNS listener, not just the control API. All resolver dials
	// are pinned to the disposable authoritative listener.
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", strconv.Itoa(dns)))
	}}
	ips, err := resolver.LookupNetIP(t.Context(), "ip", dom+".")
	if err != nil {
		t.Fatal(err)
	}
	var addresses []string
	for _, ip := range ips {
		addresses = append(addresses, ip.Unmap().String())
	}
	sort.Strings(addresses)
	if !slices.Equal(addresses, []string{"192.0.2.20", "2001:db8::7"}) {
		t.Fatal("wire address answers", addresses)
	}
	txt, err := resolver.LookupTXT(t.Context(), dom+".")
	if err != nil || !slices.Equal(txt, []string{"key=sample"}) {
		t.Fatal("wire TXT", txt, err)
	}
	authorities, err := resolver.LookupNS(t.Context(), dom+".")
	if err != nil {
		t.Fatal(err)
	}
	var targets []string
	for _, target := range authorities {
		targets = append(targets, target.Host)
	}
	sort.Strings(targets)
	if !slices.Equal(targets, ns) {
		t.Fatal("wire NS", targets)
	}
	if zone.Account != marker {
		t.Fatal("account truncation")
	}
	if e := c.SetRecords(dom, "www."+dom, "A", []RecordEntry{{Content: "192.0.2.99"}}, 120); e != nil {
		t.Fatal(e)
	}
	if e := c.DeleteRRset(dom, "www."+dom, "A"); e != nil {
		t.Fatal(e)
	}
	other, _ := base.WithChildClaim(dom, "ldc-22222222222222222222222222222222", ns)
	if e := other.DeleteZone(dom); e == nil {
		t.Fatal("foreign generation deleted child")
	}
	if e := c.DeleteZone(dom); e != nil {
		t.Fatal(e)
	}
}
