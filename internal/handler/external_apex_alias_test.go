package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

type aliasAPITest struct {
	engine       *gin.Engine
	handler      *ExternalDomainHandler
	cfg          *config.Config
	path         string
	owner, other uint
}

func newAliasAPITest(t *testing.T, base string, row *models.ExternalDomain) aliasAPITest {
	t.Helper()
	db := newTestDB(t)
	if e := db.AutoMigrate(&models.ExternalDomain{}); e != nil {
		t.Fatal(e)
	}
	owner := createTestUser(t, db, "owner@fixture.example", true)
	other := createTestUser(t, db, "other@fixture.example", true)
	row.UserID = owner.ID
	if e := db.Create(row).Error; e != nil {
		t.Fatal(e)
	}
	cfg := testConfig()
	cfg.PowerDNS.APIURL = base
	cfg.PowerDNS.APIKey = "fixture"
	cfg.PowerDNS.HostedApexAlias = "confirmed"
	engine := gin.New()
	group := engine.Group("/api", func(c *gin.Context) {
		if c.GetHeader("X-Test-UID") == fmt.Sprint(owner.ID) {
			c.Set("user_id", owner.ID)
		} else {
			c.Set("user_id", other.ID)
		}
	})
	h := NewExternalDomainHandler(db, cfg)
	h.Register(group)
	return aliasAPITest{engine, h, cfg, fmt.Sprintf("/api/external-domains/%d/records", row.ID), owner.ID, other.ID}
}
func (a aliasAPITest) call(t *testing.T, user uint, method string, body any, want int) map[string]any {
	t.Helper()
	code, res := doJSON(a.engine, method, a.path, body, "X-Test-UID", fmt.Sprint(user))
	if code != want {
		t.Fatalf("%s: got %d %+v, want %d", method, code, res, want)
	}
	return res
}
func aliasRecord(t *testing.T, data map[string]any, typ, name string) map[string]any {
	t.Helper()
	for _, r := range data["records"].([]any) {
		v := r.(map[string]any)
		if v["name"] == name && v["type"] == typ {
			return v
		}
	}
	t.Fatalf("missing %s %s", typ, name)
	return nil
}
func TestHostedApexAliasLifecycle(t *testing.T) {
	z := "site.example.net"
	fq := z + "."
	row := models.ExternalDomain{Name: z, Marker: "feok-external-fixture", State: "ready"}
	// Provider omission of dnssec is a distinct fail-closed state. Emit an
	// explicit false for a genuine unsigned zone (our POST struct omits it).
	pd := &extFixturePDNS{zones: map[string]powerdns.Zone{fq: {Name: fq, Account: row.Marker, Kind: "Master", RRsets: []powerdns.RRset{{Name: fq, Type: "SOA"}, {Name: fq, Type: "NS", Records: []powerdns.Record{{Content: "ns1.example.net."}, {Content: "ns2.example.net."}}}, {Name: fq, Type: "TXT", TTL: 120, Records: []powerdns.Record{{Content: `"keep me"`}}}}}}}
	expand := "yes"
	resolver := "127.0.0.1:5353"
	primary := "no"
	known := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/config") {
			json.NewEncoder(w).Encode([]map[string]string{{"name": "expand-alias", "value": expand}, {"name": "resolver", "value": resolver}, {"name": "primary", "value": primary}})
			return
		}
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/zones/") {
			pd.mu.Lock()
			zone := pd.zones[fq]
			pd.mu.Unlock()
			out := map[string]any{"name": zone.Name, "kind": zone.Kind, "account": zone.Account, "rrsets": zone.RRsets}
			if known {
				out["dnssec"] = zone.DNSsec
			}
			json.NewEncoder(w).Encode(out)
			return
		}
		pd.ServeHTTP(w, r)
	}))
	defer srv.Close()
	h := newAliasAPITest(t, srv.URL, &row)
	cap := func(want string) {
		t.Helper()
		c := h.call(t, h.owner, "GET", nil, 200)["apex_alias"].(map[string]any)
		if (want == "") != (c["available"] == true) || (want != "" && c["reason"] != want) {
			t.Fatalf("cap=%+v, want=%s", c, want)
		}
	}
	req := func(n, typ, v string) map[string]any {
		return map[string]any{"name": n, "type": typ, "values": []string{v}, "ttl": 300}
	}
	alias := req("@", "CNAME", "Edge.Example.Org")
	cap("")
	h.call(t, h.other, "POST", alias, 404)
	h.call(t, h.owner, "POST", alias, 204)
	get := func(typ, name string) map[string]any {
		return aliasRecord(t, h.call(t, h.owner, "GET", nil, 200), typ, name)
	}
	v := get("ALIAS", "@")
	if v["values"].([]any)[0] != "edge.example.org." || v["ttl"] != 300.0 {
		t.Fatal(v)
	}
	zoneSnapshot := pd.zones[fq]
	if _, state := extFind(z, &zoneSnapshot, "@", "CNAME"); state != "missing" {
		t.Fatal("literal CNAME at apex")
	}
	get("TXT", "@")
	h.call(t, h.owner, "POST", alias, 409)
	h.call(t, h.owner, "POST", req("@", "A", "192.0.2.1"), 409)
	h.call(t, h.owner, "POST", req("@", "AAAA", "2001:db8::1"), 409)
	orig := v["revision"].(string)
	alias["revision"] = orig
	alias["values"] = []string{"www." + z}
	h.call(t, h.owner, "PUT", alias, 204)
	// A provider can acknowledge a write but return the old RRset. Do not
	// tell the user it was saved; the client must refresh before retrying.
	current := get("ALIAS", "@")
	attempt := req("@", "CNAME", "uncommitted.example.net")
	attempt["revision"] = current["revision"]
	pd.dropPatch = true
	h.call(t, h.owner, "PUT", attempt, 502)
	pd.dropPatch = false
	if read := get("ALIAS", "@"); read["revision"] != current["revision"] {
		t.Fatal("provider did not preserve the old rule")
	}
	h.call(t, h.owner, "PUT", alias, 409)
	h.call(t, h.owner, "DELETE", alias, 409)
	h.call(t, h.owner, "POST", req("www", "CNAME", z), 422)
	h.call(t, h.owner, "POST", req("*", "CNAME", z), 422)
	h.call(t, h.owner, "POST", req("www", "CNAME", "cdn.example.org"), 204)
	h.call(t, h.owner, "POST", req("www", "TXT", "a"), 422)
	vv := get("ALIAS", "@")
	alias["revision"] = vv["revision"]
	alias["values"] = []string{z}
	h.call(t, h.owner, "PUT", alias, 422)
	n := pd.writes
	for _, x := range []string{"http://bad.net", "127.0.0.1", "*.x.net", "localonly", "host.internal", "bad..net", "evil/host.net", "@", "."} {
		alias["values"] = []string{x}
		h.call(t, h.owner, "PUT", alias, 422)
	}
	alias["values"] = []string{"a.cdn.net", "b.cdn.net"}
	h.call(t, h.owner, "PUT", alias, 422)
	alias["values"] = []string{"other.example.org"}
	alias["ttl"] = 0
	h.call(t, h.owner, "PUT", alias, 422)
	alias["ttl"] = 600
	h.call(t, h.owner, "POST", req("foo", "ALIAS", "other.net"), 422)
	rr := pd.zones[fq]
	rr.DNSsec = true
	pd.zones[fq] = rr
	cap("signed")
	h.call(t, h.owner, "PUT", alias, 422)
	rr.DNSsec = false
	pd.zones[fq] = rr
	h.cfg.PowerDNS.HostedApexAlias = "auto"
	cap("secondaries") // multi-host native/shared-DB deployment, no NOTIFY.
	primary = "yes"
	cap("secondaries")
	h.call(t, h.owner, "PUT", alias, 422)
	h.cfg.PowerDNS.HostedApexAlias = "confirmed"
	cap("")
	expand = "no"
	cap("resolver")
	h.call(t, h.owner, "PUT", alias, 422)
	expand = "yes"
	resolver = ""
	cap("resolver")
	resolver = "127.0.0.1:5353"
	known = false
	cap("unknown")
	h.call(t, h.owner, "PUT", alias, 422)
	known = true
	if n != pd.writes {
		t.Fatal("wrote a forbidden change")
	}
	h.cfg.PowerDNS.HostedApexAlias = "off"
	cap("disabled")
	rr.Account = "someone-else"
	pd.zones[fq] = rr
	h.call(t, h.owner, "DELETE", alias, 409)
	rr.Account = row.Marker
	pd.zones[fq] = rr
	h.call(t, h.other, "DELETE", alias, 404)
	h.call(t, h.owner, "DELETE", alias, 204)
	h.call(t, h.owner, "POST", req("@", "A", "192.0.2.1"), 204)
	h.cfg.PowerDNS.HostedApexAlias = "confirmed"
	h.call(t, h.owner, "POST", req("@", "ALIAS", "other.example.org"), 409)
	get("TXT", "@")
	get("A", "@")
	get("CNAME", "www")
}

func TestHostedApexAliasValidation(t *testing.T) {
	r := ExternalRRset{Name: "@", Type: "ALIAS", TTL: 120, Values: []string{"CDN.BÜCHER.DE."}}
	n, ok := extNormalize("fixture.net", r)
	if !ok || n.Values[0] != "cdn.xn--bcher-kva.de." {
		t.Fatal(n, ok)
	}
	for _, v := range []string{"foo.local", "127.0.0.1", "metadata.test", "home.arpa", "a.onion", "user@a.net", "*", "x.net:443", "%0A.localhost"} {
		r.Values = []string{v}
		if _, ok := extNormalize("fixture.net", r); ok {
			t.Errorf("accepted invalid target %q", v)
		}
	}
	z := &powerdns.Zone{RRsets: []powerdns.RRset{{Name: "alias.fixture.net.", Type: "CNAME", Records: []powerdns.Record{{Content: "fixture.net."}}}}}
	r.Values = []string{"alias.fixture.net."}
	if !extAliasLoop("fixture.net", z, r) {
		t.Fatal("alias chain back to apex")
	}
	r.Values = []string{"other.net."}
	if extAliasLoop("fixture.net", z, r) {
		t.Fatal("external target should not trigger an in-zone cycle")
	}
	r.Values = []string{"missing.fixture.net."}
	z.RRsets = append(z.RRsets, powerdns.RRset{Name: "*.fixture.net.", Type: "CNAME", Records: []powerdns.Record{{Content: "fixture.net."}}})
	if !extAliasLoop("fixture.net", z, r) {
		t.Fatal("wildcard points back to apex")
	}
	// A closer existing empty nonterminal masks the ancestor wildcard.
	z.RRsets = append(z.RRsets, powerdns.RRset{Name: "y.child.fixture.net.", Type: "TXT", Records: []powerdns.Record{{Content: `"x"`}}})
	r.Values = []string{"x.child.fixture.net."}
	if extAliasLoop("fixture.net", z, r) {
		t.Fatal("wildcard incorrectly crossed a closest encloser")
	}
}
