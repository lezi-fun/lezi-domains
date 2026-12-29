package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/dns/dnsmessage"
	"gorm.io/gorm"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

func removalFixtureDNS(target, scenario string) delegationAsk {
	expected := []string{"ns1.edge.net", "ns2.edge.net"}
	replacement := []string{"a." + target, "b." + target}
	parent := "net"
	if strings.HasPrefix(target, "lab.") {
		parent = "fixture.net"
	}
	return func(_ context.Context, ip netip.Addr, n string, typ dnsmessage.Type) (dnsmessage.Message, error) {
		switch ip.String() {
		case "198.41.0.4", "192.33.4.12", "170.247.170.2", "2001:503:ba3e::2:30":
			if typ == dnsmessage.TypeSOA && n == "" {
				return probeAA(probeSOA("", 1)), nil
			}
			if n == target && typ == dnsmessage.TypeNS {
				return probeReferral(parent, []string{"ns1." + parent, "ns2." + parent}, []string{"11.0.0.1", "11.0.0.2"}), nil
			}
		case "11.0.0.1", "11.0.0.2":
			if scenario == "timeout" && ip.String() == "11.0.0.2" {
				break
			}
			if typ == dnsmessage.TypeSOA && n == parent {
				return probeAA(probeSOA(parent, 2)), nil
			}
			if n != target {
				break
			}
			if typ == extDS {
				if scenario == "ds" {
					return probeAA(probeRR(target, extDS, &dnsmessage.UnknownResource{Type: extDS, Data: []byte{1}})), nil
				}
				if scenario == "ds_unknown" {
					return dnsmessage.Message{}, nil
				}
				if scenario == "nxdomain" {
					m := probeNegative(parent)
					m.RCode = dnsmessage.RCodeNameError
					return m, nil
				}
				return probeNegative(parent), nil
			}
			if typ == dnsmessage.TypeNS {
				switch scenario {
				case "attached":
					return probeReferral(target, expected, nil), nil
				case "partial":
					return probeReferral(target, []string{expected[0], replacement[0]}, nil), nil
				case "disagree":
					if ip.String() == "11.0.0.2" {
						return probeReferral(target, expected, nil), nil
					}
					return probeNegative(parent), nil
				case "switched", "replacement_bad":
					return probeReferral(target, replacement, []string{"12.0.0.1", "12.0.0.2"}), nil
				case "cohosted":
					return probeAA(probeNS(target, expected[0])), nil
				case "nxdomain":
					m := probeNegative(parent)
					m.RCode = dnsmessage.RCodeNameError
					return m, nil
				default:
					return probeNegative(parent), nil
				}
			}
		case "12.0.0.1", "12.0.0.2":
			if n != target {
				break
			}
			if typ == dnsmessage.TypeSOA {
				return probeAA(probeSOA(target, 19)), nil
			}
			if typ == dnsmessage.TypeNS {
				if scenario == "replacement_bad" {
					return probeAA(probeNS(target, expected[0]), probeNS(target, expected[1])), nil
				}
				return probeAA(probeNS(target, replacement[0]), probeNS(target, replacement[1])), nil
			}
		}
		return dnsmessage.Message{}, errors.New("offline fixture")
	}
}
func TestExternalRemovalFreshAuthoritativeEvidence(t *testing.T) {
	for _, target := range []string{"fixture.net", "lab.fixture.net"} {
		for scenario, reason := range map[string]string{"detached": "", "nxdomain": "", "switched": "", "attached": "still_delegated", "partial": "still_delegated", "disagree": "still_delegated", "timeout": "parent_unreachable", "cohosted": "parent_unconfirmed", "ds": "parent_ds", "ds_unknown": "ds_unconfirmed", "replacement_bad": "replacement_unconfirmed"} {
			t.Run(target+"/"+scenario, func(t *testing.T) {
				p := delegationProbe{ask: removalFixtureDNS(target, scenario), roots: delegationRoots, lookup: func(context.Context, string, dnsmessage.Type) ([]dnsmessage.Resource, error) {
					return nil, errors.New("unexpected recursive query")
				}}
				v := p.detached(context.Background(), target, []string{"ns1.edge.net", "ns2.edge.net"})
				if v.Reason != reason || (v.State == "detached") != (reason == "") {
					t.Fatalf("got %+v want reason %q", v, reason)
				}
			})
		}
	}
}

func TestExternalRemovalHTTP(t *testing.T) {
	for _, scenario := range []string{"detached", "switched", "attached", "ds", "timeout", "foreign", "stale", "wrong_owner", "wrong_name", "no_ttl", "lost_ack", "pending_absence", "pending_present", "foreign_on_retry", "managed_alias", "managed_pending", "managed_conflict", "managed_pending_absence"} {
		t.Run(scenario, func(t *testing.T) {
			db := newTestDB(t)
			if e := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.ExternalDomain{}, &models.ExternalDomainClaim{}, &models.ExternalDomainRemoval{}, &models.SystemSetting{}); e != nil {
				t.Fatal(e)
			}
			own := createTestUser(t, db, "remove-own@example.org", true)
			other := createTestUser(t, db, "remove-other@example.org", true)
			name := "fixture.net"
			mk := extCompactMarker("test-marker")
			z := models.ExternalDomain{UserID: own.ID, Name: name, Marker: mk, State: "ready", ImportPlan: ""}
			if e := db.Create(&z).Error; e != nil {
				t.Fatal(e)
			}
			// Independently owned registered domain with colliding numeric ID must be untouched:
			reg := models.Domain{UserID: other.ID, Subdomain: "registered", FullDomain: "registered.unrelated.net", Status: "active"}
			if e := db.Create(&reg).Error; e != nil {
				t.Fatal(e)
			}
			pd := &extFixturePDNS{zones: map[string]powerdns.Zone{}}
			srv := httptest.NewServer(pd)
			defer srv.Close()
			cfg := testConfig()
			cfg.PowerDNS.APIURL = srv.URL
			cfg.PowerDNS.APIKey = "fixture"
			cfg.DNS.DefaultNS1 = "ns1.edge.net"
			cfg.DNS.DefaultNS2 = "ns2.edge.net"
			h := NewExternalDomainHandler(db, cfg)
			now := time.Now().UTC()
			h.removalLimiter.now = func() time.Time { return now }
			dnsScenario := scenario
			h.delegationAsk = func(ctx context.Context, ip netip.Addr, n string, typ dnsmessage.Type) (dnsmessage.Message, error) {
				return removalFixtureDNS(name, dnsScenario)(ctx, ip, n, typ)
			}
			h.lookup = func(context.Context, string, dnsmessage.Type) ([]dnsmessage.Resource, error) {
				return nil, errors.New("network unavailable fixture")
			}
			if e := h.pdns.CreateExternalZone(name, mk, []string{"ns1.edge.net.", "ns2.edge.net."}); e != nil {
				t.Fatal(e)
			}
			if scenario == "switched" {
				v := pd.zones[name+"."]
				v.RRsets = append(v.RRsets, powerdns.RRset{Name: name + ".", Type: "ALIAS", TTL: 300, Records: []powerdns.Record{{Content: "edge.fixture.org."}}})
				pd.zones[name+"."] = v
			}
			if strings.HasPrefix(scenario, "managed_") {
				intent, ok := extNormalize(name, ExternalRRset{Name: "@", Type: "ALIAS", TTL: 120, Values: []string{"target.example.org."}})
				if !ok {
					t.Fatal("invalid fixture intent")
				}
				intent.Revision = strings.Repeat("a", 48)
				addr, _ := extNormalize(name, ExternalRRset{Name: "@", Type: "A", TTL: 120, Values: []string{"93.184.216.42"}})
				managed := flatManaged([]ExternalRRset{addr}, intent.Revision)
				s := &flatState{Intent: intent, Published: managed, LastOK: now, FreshUntil: now.Add(time.Minute)}
				if scenario == "managed_pending" {
					s.Writing = true
					s.Pending = managed
					s.PendingOK = now
					s.PendingTTL = 120
				}
				if e := flatSave(db, z, s, &now); e != nil {
					t.Fatal(e)
				}
				if e := h.pdns.ReplaceExternalSets(name, flatPatch(name, nil, managed)); e != nil {
					t.Fatal(e)
				}
				if scenario == "managed_conflict" {
					v := pd.zones[name+"."]
					for i := range v.RRsets {
						if v.RRsets[i].Type == "A" {
							v.RRsets[i].Comments = nil
						}
					}
					pd.zones[name+"."] = v
				}
			}
			base := "/api/external-domains/" + strconv.Itoa(int(z.ID))
			r := gin.New()
			h.Register(r.Group("/api", func(c *gin.Context) { n, _ := strconv.Atoi(c.GetHeader("X-Test-UID")); c.Set("user_id", uint(n)) }))
			call := func(uid uint, m, p string, b any, want int) map[string]any {
				t.Helper()
				code, out := doJSON(r, m, p, b, "X-Test-UID", fmt.Sprint(uid))
				if code != want {
					t.Fatalf("%s %s -> %d want %d: %v", m, p, code, want, out)
				}
				return out
			}
			call(other.ID, "GET", base+"/removal-info", nil, 404)
			if scenario == "managed_pending" || scenario == "managed_conflict" {
				call(own.ID, "GET", base+"/removal-info", nil, 409)
				call(own.ID, "DELETE", base, gin.H{"confirm_name": name, "revision": strings.Repeat("a", 64), "waited_for_ttl": true}, 409)
				if pd.deleteAttempts != 0 {
					t.Fatal("unsafe removal")
				}
				return
			}
			view := call(own.ID, "GET", base+"/removal-info", nil, 200)
			if strings.HasPrefix(scenario, "managed_") {
				alias, ok := view["managed_apex_alias"].(map[string]any)
				if !ok || alias["values"].([]any)[0] != "target.example.org." || alias["revision"] != nil {
					t.Fatal("missing safe alias backup", view)
				}
			}
			if view["name"] != name || view["zone_present"] != true || view["rrsets"] == nil || view["marker"] != nil || view["account"] != nil {
				t.Fatal(view)
			}
			if scenario == "switched" {
				found := false
				for _, rr := range view["rrsets"].([]any) {
					r := rr.(map[string]any)
					if r["type"] == "ALIAS" {
						found = true
					}
				}
				if !found {
					t.Fatal("ALIAS missing from removal backup")
				}
			}
			arg := gin.H{"confirm_name": name, "revision": view["revision"], "waited_for_ttl": true}
			user, want := own.ID, 200
			switch scenario {
			case "attached", "ds", "timeout":
				want = 409
			case "foreign":
				v := pd.zones[name+"."]
				v.Account = "foreign"
				pd.zones[name+"."] = v
				want = 409
			case "stale":
				v := pd.zones[name+"."]
				v.RRsets = append(v.RRsets, powerdns.RRset{Name: name + ".", Type: "TXT", TTL: 300, Records: []powerdns.Record{{Content: `"new"`}}})
				pd.zones[name+"."] = v
				want = 409
			case "wrong_owner":
				user = other.ID
				want = 404
			case "wrong_name":
				arg["confirm_name"] = "other.net"
				want = 400
			case "no_ttl":
				arg["waited_for_ttl"] = false
				want = 400
			case "lost_ack":
				pd.deleteStatus = 502
			case "pending_absence", "managed_pending_absence":
				pd.deleteStatus = 502
				pd.readUncertainAfterDelete = true
				want = 502
			case "pending_present", "foreign_on_retry":
				pd.deleteStatus = 502
				pd.retainOnDelete = true
				want = 502
			}
			out := call(user, "DELETE", base, arg, want)
			if want != 200 {
				var saved models.ExternalDomain
				if e := db.First(&saved, z.ID).Error; e != nil {
					t.Fatal("ownership reservation lost", e)
				}
				if want == 502 {
					if saved.State != "deleting" || saved.RemovalRevision != arg["revision"] || saved.RemovalStartedAt == nil || pd.deleteAttempts != 1 {
						t.Fatal(saved.State, pd.deleteAttempts)
					}
					call(own.ID, "GET", base+"/records", nil, 404)
					if scenario == "managed_pending_absence" {
						if saved.ApexFlatten == "" || saved.ApexFlattenDue == nil {
							t.Fatal("lost durable intent before authority removal confirmed")
						}
						var due int64
						if e := db.Model(&models.ExternalDomain{}).Where("state=? AND apex_flatten_due<=?", "ready", now.Add(time.Minute)).Count(&due).Error; e != nil || due != 0 {
							t.Fatal("deleting zone still in refresh queue", due, e)
						}
					}

					pd.readUncertain = false
					pd.readUncertainAfterDelete = false
					pd.retainOnDelete = false
					pd.deleteStatus = 0
					now = now.Add(30 * time.Second)
					if scenario == "foreign_on_retry" {
						v := pd.zones[name+"."]
						v.Account = "foreign"
						pd.zones[name+"."] = v
						call(own.ID, "GET", base+"/removal-info", nil, 409)
						call(own.ID, "DELETE", base, arg, 409)
						if pd.deleteAttempts != 1 {
							t.Fatal("foreign zone mutation")
						}
						return
					}
					// Unknown absence is never sufficient without new authoritative proof.
					info := call(own.ID, "GET", base+"/removal-info", nil, 200)
					arg["revision"] = info["revision"]
					dnsScenario = "attached"
					call(own.ID, "DELETE", base, arg, 409)
					now = now.Add(30 * time.Second)
					dnsScenario = "detached"
					out = call(own.ID, "DELETE", base, arg, 200)
				} else {
					if saved.State != "ready" || pd.deleteAttempts != 0 {
						t.Fatal(saved.State, pd.deleteAttempts)
					}
					return
				}
			}
			if out["removed"] != true {
				t.Fatal(out)
			}
			if e := db.First(&models.ExternalDomain{}, z.ID).Error; !errors.Is(e, gorm.ErrRecordNotFound) {
				t.Fatal(e)
			}
			if _, ok := pd.zones[name+"."]; ok {
				t.Fatal("zone still exists")
			}
			if strings.HasPrefix(scenario, "managed_") {
				var remaining int64
				if e := db.Model(&models.ExternalDomain{}).Where("apex_flatten<>? OR apex_flatten_due IS NOT NULL", "").Count(&remaining).Error; e != nil || remaining != 0 {
					t.Fatal("orphaned refresh queue")
				}
			}
			if e := db.First(&models.Domain{}, reg.ID).Error; e != nil {
				t.Fatal("registered row lost", e)
			}
			// Receipt is owner scoped; confirmed retries do not repeat authority writes.
			attempts := pd.deleteAttempts
			call(own.ID, "DELETE", base, arg, 200)
			call(own.ID, "GET", base+"/removal-info", nil, 200)
			call(other.ID, "DELETE", base, arg, 404)
			if pd.deleteAttempts != attempts {
				t.Fatal("replayed deletion")
			}
			// The namespace is released for a new independent TXT proof.
			if e := db.Create(&models.SystemSetting{SettingKey: extSetting, SettingValue: "true"}).Error; e != nil {
				t.Fatal(e)
			}
			call(own.ID, "POST", "/api/external-domains/claims", gin.H{"name": name}, 201)
		})
	}
}
