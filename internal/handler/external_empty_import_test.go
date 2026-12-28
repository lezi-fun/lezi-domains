package handler

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/dns/dnsmessage"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

// The reproduced failing case is a stored preparing row with [] import plan,
// exact TXT proof, and a legacy 57-character account. The strict fixture models
// PowerDNS gmysql/gpgsql domains.account VARCHAR(40), not permissive SQLite.
func TestExternalEmptyImportRecovery(t *testing.T) {
	const name = "empty.fixture-zone.net"
	const legacyMarker = "feok-ext-" + "014d3a4f87ad9f99c2f10ccc5a781278239f3f20f157da51"
	for _, tc := range []struct {
		mode    string
		pending bool
	}{
		{"fresh", false}, {"legacy_absent", true}, {"lost_ack", true},
		{"definite_rejection", true}, {"unmarked", true}, {"wrong_marker", true},
		{"truncated_marker", true}, {"legacy_marked", true}, {"compact_marked", true},
		{"missing_soa", true}, {"wrong_ns", true}, {"expired_proof", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			db := newTestDB(t)
			if err := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.ExternalDomain{}, &models.ExternalDomainClaim{}, &models.SystemSetting{}); err != nil {
				t.Fatal(err)
			}
			owner := createTestUser(t, db, "empty-owner@example.org", true)
			other := createTestUser(t, db, "empty-other@example.org", true)
			if err := db.Create(&models.SystemSetting{SettingKey: extSetting, SettingValue: "true"}).Error; err != nil {
				t.Fatal(err)
			}
			compact := extCompactMarker(legacyMarker)
			z := models.ExternalDomain{UserID: owner.ID, Name: name, Marker: legacyMarker, State: "preparing", ImportPlan: "[]"}
			if tc.pending {
				if err := db.Create(&z).Error; err != nil {
					t.Fatal(err)
				}
			}
			pd := &extFixturePDNS{zones: map[string]powerdns.Zone{}}
			srv := httptest.NewServer(pd)
			defer srv.Close()
			ns := []string{"ns1.edge.net.", "ns2.edge.net."}
			protected := []powerdns.RRset{
				{Name: name + ".", Type: "SOA", TTL: 3600, Records: []powerdns.Record{{Content: "ns1.edge.net. hostmaster." + name + ". 2 10800 3600 604800 3600"}}},
				{Name: name + ".", Type: "NS", TTL: 3600, Records: []powerdns.Record{{Content: ns[0]}, {Content: ns[1]}}},
			}
			var account string
			existing := true
			switch tc.mode {
			case "unmarked":
				account = ""
			case "wrong_marker":
				account = "belongs-to-somebody-else"
			case "truncated_marker":
				account = legacyMarker[:40]
			case "legacy_marked":
				account = legacyMarker
			case "compact_marked":
				account = compact
			case "missing_soa":
				account = compact
				protected = protected[1:]
			case "wrong_ns":
				account = compact
				protected[1].Records[1].Content = "wrong.edge.net."
			default:
				existing = false
			}
			if existing {
				pd.zones[name+"."] = powerdns.Zone{Name: name + ".", Account: account, RRsets: protected}
			}
			if tc.mode == "lost_ack" {
				pd.createResponse = 500
			}
			if tc.mode == "definite_rejection" {
				pd.denyCreate = true
			}
			cfg := testConfig()
			cfg.PowerDNS.APIURL = srv.URL
			cfg.PowerDNS.APIKey = "fixture"
			cfg.DNS.DefaultNS1 = ns[0]
			cfg.DNS.DefaultNS2 = ns[1]
			h := NewExternalDomainHandler(db, cfg)
			token := ""
			h.lookup = func(_ context.Context, n string, typ dnsmessage.Type) ([]dnsmessage.Resource, error) {
				if n == "_lezi-verify."+name && typ == dnsmessage.TypeTXT && token != "" {
					return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.TXTResource{TXT: []string{token}})}, nil
				}
				return nil, nil
			}
			router := gin.New()
			h.Register(router.Group("/api", func(c *gin.Context) {
				uid := owner.ID
				if c.GetHeader("X-Test-Actor") == "other" {
					uid = other.ID
				}
				c.Set("user_id", uid)
			}))
			call := func(method, path string, arg any, status int, actor string) map[string]any {
				t.Helper()
				got, b := doJSON(router, method, "/api/external-domains"+path, arg, "X-Test-Actor", actor)
				if got != status {
					t.Fatalf("%s %s: %d, expected %d (%v)", method, path, got, status, b)
				}
				return b
			}
			q := call("POST", "/claims", gin.H{"name": name}, 201, "owner")
			token = q["txt_value"].(string)
			id := uint(q["id"].(float64))
			path := fmt.Sprintf("/claims/%d", id)
			call("POST", path+"/preview", nil, 404, "other")
			p := call("POST", path+"/preview", nil, 200, "owner")
			if r, ok := p["records"].([]any); !ok || len(r) != 0 {
				t.Fatal("not explicit empty array", p)
			}
			if tc.pending && (!strings.Contains(fmt.Sprint(p["warnings"]), "resume") || p["ds"] != "unknown") {
				t.Fatal("not recovered empty pending plan", p)
			}
			body := gin.H{"confirm_name": name, "revision": p["revision"], "selected": []string{}}
			if tc.mode == "expired_proof" {
				token = "changed"
			}
			status := 200
			switch tc.mode {
			case "unmarked", "wrong_marker", "truncated_marker", "expired_proof":
				status = 409
			case "missing_soa", "wrong_ns", "definite_rejection":
				status = 502
			}
			call("POST", path+"/confirm", body, status, "owner")
			db.Where("name=?", name).First(&z)
			if pd.patches != 0 {
				t.Fatal("empty import patched protected records")
			}
			if status != 200 {
				if z.State != "preparing" || z.ImportPlan != "[]" || pd.creates != 0 {
					t.Fatalf("not safely pending: state=%s plan=%s creates=%d", z.State, z.ImportPlan, pd.creates)
				}
				if tc.mode == "definite_rejection" {
					pd.denyCreate = false
					if e := db.Model(&models.ExternalDomainClaim{}).Where("id=?", id).Updates(map[string]any{"next_check": time.Now().Add(-time.Minute), "next_confirm": time.Now().Add(-time.Minute)}).Error; e != nil {
						t.Fatal(e)
					}
					p = call("POST", path+"/preview", nil, 200, "owner")
					body["revision"] = p["revision"]
					call("POST", path+"/confirm", body, 200, "owner")
					db.First(&z, z.ID)
					if z.State != "ready" || pd.creates != 1 || pd.postAttempts != 2 {
						t.Fatal("safe retry did not complete")
					}
				} else if pd.postAttempts != 0 {
					t.Fatal("wrote despite an occupied or unproven zone")
				}
				return
			}
			if z.State != "ready" || z.ImportPlan != "" || len(pd.zones) != 1 {
				t.Fatal("zone not ready")
			}
			if existing && (pd.creates != 0 || pd.postAttempts != 0) {
				t.Fatal("existing confirmed zone recreated")
			}
			if !existing && (pd.creates != 1 || pd.postAttempts != 1 || len(pd.zones[name+"."].Account) > 40) {
				t.Fatal("compact creation not confirmed exactly once")
			}
			if tc.pending && z.Marker != legacyMarker {
				t.Fatal("durable old marker changed")
			}
			res := call("GET", fmt.Sprintf("/%d/records", z.ID), nil, 200, "owner")
			if len(res["records"].([]any)) != 0 || len(res["nameservers"].([]any)) != 2 {
				t.Fatal("protected DNS metadata treated as editable", res)
			}
			call("GET", fmt.Sprintf("/%d/records", z.ID), nil, 404, "other")
		})
	}
}

func TestExternalCompactMarker(t *testing.T) {
	old := "feok-ext-" + strings.Repeat("a", 48)
	new := extCompactMarker(old)
	if len(new) > 40 || len(new) < 36 || new == old || new != extCompactMarker(old) || new != extCompactMarker(new) || new == extCompactMarker("feok-ext-"+strings.Repeat("b", 48)) {
		t.Fatal("unstable or incompatible marker")
	}
	z := models.ExternalDomain{Name: "test.net", Marker: old}
	for _, account := range []string{old, new} {
		if !extCheckZone(&powerdns.Zone{Name: "test.net.", Account: account}, z) {
			t.Fatal("legacy recovery lost")
		}
	}
	for _, account := range []string{"", old[:40], "unrelated"} {
		if extCheckZone(&powerdns.Zone{Name: "test.net.", Account: account}, z) {
			t.Fatal("accepted unowned mark")
		}
	}
	if extCheckZone(&powerdns.Zone{Name: "other.test.net.", Account: new}, z) {
		t.Fatal("accepted wrong name")
	}
}
