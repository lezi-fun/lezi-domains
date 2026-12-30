package handler

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"opendomain/internal/models"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func probeRR(owner string, t dnsmessage.Type, body dnsmessage.ResourceBody) dnsmessage.Resource {
	name, err := dnsmessage.NewName(owner + ".")
	if err != nil {
		panic(err)
	}
	return dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: name, Type: t, Class: dnsmessage.ClassINET, TTL: 300}, Body: body}
}
func probeNS(owner, host string) dnsmessage.Resource {
	return probeRR(owner, dnsmessage.TypeNS, &dnsmessage.NSResource{NS: dnsmessage.MustNewName(host + ".")})
}
func probeSOA(owner string, serial uint32) dnsmessage.Resource {
	return probeRR(owner, dnsmessage.TypeSOA, &dnsmessage.SOAResource{NS: dnsmessage.MustNewName("ns.fixture.test."), MBox: dnsmessage.MustNewName("hostmaster.fixture.test."), Serial: serial})
}
func probeAddr(owner, ip string) dnsmessage.Resource {
	return probeRR(owner, dnsmessage.TypeA, &dnsmessage.AResource{A: netip.MustParseAddr(ip).As4()})
}
func probeReferral(owner string, hosts []string, ips []string) dnsmessage.Message {
	m := dnsmessage.Message{Header: dnsmessage.Header{Response: true}}
	for i, n := range hosts {
		m.Authorities = append(m.Authorities, probeNS(owner, n))
		if len(ips) > i {
			m.Additionals = append(m.Additionals, probeAddr(n, ips[i]))
		}
	}
	return m
}
func probeAA(rows ...dnsmessage.Resource) dnsmessage.Message {
	return dnsmessage.Message{Header: dnsmessage.Header{Response: true, Authoritative: true}, Answers: rows}
}
func probeNegative(parent string) dnsmessage.Message {
	return dnsmessage.Message{Header: dnsmessage.Header{Response: true, Authoritative: true}, Authorities: []dnsmessage.Resource{probeSOA(parent, 42)}}
}

func TestExternalDelegationAuthoritativeProbe(t *testing.T) {
	for _, target := range []string{"sample.test", "child.site.test"} {
		for _, tc := range []struct{ scenario, state, reason string }{
			{"healthy", "healthy", ""},
			{"missing", "needs_attention", "parent_missing"},
			{"mismatch", "needs_attention", "parent_mismatch"},
			{"inconsistent_parent", "needs_attention", "parent_mismatch"},
			{"parent_dead", "unknown", "parent_unreachable"},
			{"ds", "needs_attention", "parent_ds"},
			{"ds_unverified", "unknown", "parent_unreachable"},
			{"child_dead", "unknown", "child_unreachable"},
			{"child_lame", "unknown", "child_unreachable"},
			{"child_mismatch", "needs_attention", "child_mismatch"},
			{"serial", "needs_attention", "child_serial_mismatch"},
			{"cohosted", "unknown", "parent_unconfirmed"},
			{"private", "unknown", "child_unreachable"},
		} {
			t.Run(target+"/"+tc.scenario, func(t *testing.T) {
				parent := "test"
				if strings.HasPrefix(target, "child.") {
					parent = "site.test"
				}
				expected := []string{"alpha.feok.uk", "bravo.feok.uk"}
				parentHosts := []string{"ns1." + parent, "ns2." + parent}
				parentIPs := []string{"11.0.0.1", "11.0.0.2"}
				var checked atomic.Int32
				lookup := func(ctx context.Context, name string, typ dnsmessage.Type) ([]dnsmessage.Resource, error) {
					if typ != dnsmessage.TypeA {
						return nil, nil
					}
					if name == expected[0] {
						if tc.scenario == "private" {
							return []dnsmessage.Resource{probeAddr(name, "127.0.0.1")}, nil
						}
						return []dnsmessage.Resource{probeAddr(name, "12.0.0.1")}, nil
					}
					if name == expected[1] {
						return []dnsmessage.Resource{probeAddr(name, "12.0.0.2")}, nil
					}
					return nil, fmt.Errorf("unexpected address lookup for %s", name)
				}
				ask := func(ctx context.Context, ip netip.Addr, n string, typ dnsmessage.Type) (dnsmessage.Message, error) {
					assert := func(want string) {
						if n != want {
							t.Errorf("%s %s question %s want %s", ip, typ, n, want)
						}
					}
					switch ip.String() {
					case "198.41.0.4":
						if typ == dnsmessage.TypeSOA {
							assert("")
							return probeAA(probeSOA("", 1)), nil
						}
						assert(target)
						if parent == "test" {
							return probeReferral(parent, parentHosts, parentIPs), nil
						}
						return probeReferral("test", []string{"a.test"}, []string{"13.0.0.1"}), nil
					case "13.0.0.1":
						if typ == dnsmessage.TypeSOA {
							assert("test")
							return probeAA(probeSOA("test", 1)), nil
						}
						assert(target)
						return probeReferral(parent, parentHosts, parentIPs), nil
					case parentIPs[0], parentIPs[1]:
						if tc.scenario == "parent_dead" && ip.String() == parentIPs[1] {
							return dnsmessage.Message{}, errors.New("offline")
						}
						if typ == dnsmessage.TypeSOA {
							assert(parent)
							return probeAA(probeSOA(parent, 1)), nil
						}
						assert(target)
						if typ == extDS {
							checked.Add(1)
							if tc.scenario == "ds" && ip.String() == parentIPs[1] {
								return probeAA(probeRR(target, extDS, &dnsmessage.UnknownResource{Type: extDS, Data: []byte{1, 2, 3}})), nil
							}
							if tc.scenario == "ds_unverified" && ip.String() == parentIPs[1] {
								return dnsmessage.Message{Header: dnsmessage.Header{Response: true}}, nil
							}
							return probeNegative(parent), nil
						}
						if tc.scenario == "missing" {
							return probeNegative(parent), nil
						}
						if tc.scenario == "cohosted" {
							return probeAA(probeNS(target, expected[0]), probeNS(target, expected[1])), nil
						}
						names := expected
						if tc.scenario == "mismatch" || tc.scenario == "inconsistent_parent" && ip.String() == parentIPs[1] {
							names = []string{expected[0], "old.example.net"}
						}
						// Deliberately false, out-of-bailiwick glue must not
						// override public address resolution for feok.uk.
						return probeReferral(target, names, []string{"14.0.0.1", "14.0.0.2"}), nil
					case "12.0.0.1", "12.0.0.2":
						assert(target)
						if tc.scenario == "child_dead" && ip.String() == "12.0.0.2" {
							return dnsmessage.Message{}, errors.New("offline")
						}
						if tc.scenario == "child_lame" && ip.String() == "12.0.0.2" {
							return dnsmessage.Message{Header: dnsmessage.Header{Response: true}}, nil
						}
						if typ == dnsmessage.TypeSOA {
							serial := uint32(123)
							if tc.scenario == "serial" && ip.String() == "12.0.0.2" {
								serial = 122
							}
							return probeAA(probeSOA(target, serial)), nil
						}
						if tc.scenario == "child_mismatch" {
							return probeAA(probeNS(target, expected[0])), nil
						}
						return probeAA(probeNS(target, expected[0]), probeNS(target, expected[1])), nil
					default:
						t.Errorf("unexpected IP %s", ip)
						return dnsmessage.Message{}, errors.New("untrusted address")
					}
				}
				checker := delegationProbe{ask: ask, lookup: lookup, roots: []netip.Addr{netip.MustParseAddr("198.41.0.4")}}
				got := checker.check(context.Background(), target, expected)
				if got.State != tc.state || got.Reason != tc.reason {
					t.Fatalf("got %+v want %s/%s", got, tc.state, tc.reason)
				}
				if got.State == "healthy" && checked.Load() != 2 {
					t.Fatal("healthy before every parent DS check")
				}
			})
		}
	}
}
func TestExternalDelegationPublicAddressPolicy(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "100.64.0.1", "169.254.169.254", "192.0.2.1", "198.18.0.1", "203.0.113.1", "240.0.0.1", "::ffff:8.8.8.8", "::1", "fe80::1", "fd00::1", "64:ff9b::a00:1", "2002:a00:1::1", "2001:db8::1", "2001::1"} {
		ip := netip.MustParseAddr(s)
		if delegationPublic(ip) {
			t.Errorf("accepted %s", s)
		}
		if _, err := delegationWireAsk(context.Background(), ip, "fixture.test", dnsmessage.TypeSOA); err == nil {
			t.Fatal("wire queried blocked address")
		}
	}
	if !delegationPublic(netip.MustParseAddr("8.8.8.8")) || !delegationPublic(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatal("public addresses rejected")
	}
}
func TestExternalDelegationCacheIsolation(t *testing.T) {
	cache := newDelegationHealthCache()
	now := time.Now()
	cache.now = func() time.Time { return now }
	runs := 0
	probe := func() delegationHealth {
		runs++
		return delegationHealth{State: "healthy", Expected: []string{"ns.example.net"}}
	}
	initial := cache.run(context.Background(), "owner1/zone1", 1, false, probe)
	if initial.State != "healthy" || initial.CheckedAt == nil || runs != 1 {
		t.Fatal(initial, runs)
	}
	if x := cache.run(context.Background(), "owner1/zone1", 1, false, probe); x.State != "healthy" || runs != 1 {
		t.Fatal(x, runs)
	}
	if x := cache.run(context.Background(), "owner1/zone2", 1, false, probe); x.Reason != "busy" || runs != 1 {
		t.Fatal(x, runs)
	}
	now = now.Add(4 * time.Second)
	if x := cache.run(context.Background(), "owner2/zone1", 2, false, func() delegationHealth {
		runs++
		return delegationHealth{State: "unknown", Reason: "parent_unreachable"}
	}); x.State != "unknown" || x.CheckedAt == nil || runs != 2 {
		t.Fatal(x, runs)
	}
	now = now.AddDate(0, 1, 1)
	if x := cache.run(context.Background(), "owner1/zone1", 1, false, func() delegationHealth {
		runs++
		return delegationHealth{State: "needs_attention", Reason: "parent_mismatch"}
	}); x.State != "needs_attention" || runs != 3 {
		t.Fatal(x, runs)
	}
	now = now.Add(4 * time.Second)
	checking := func() delegationHealth {
		x := cache.run(context.Background(), "owner3/zone1", 3, false, probe)
		if x.State != "checking" || runs != 3 {
			t.Fatal("duplicate DNS check", x, runs)
		}
		return delegationHealth{State: "unknown"}
	}
	cache.run(context.Background(), "owner3/zone1", 3, false, checking)
}

func TestExternalDelegationWireTCP(t *testing.T) {
	for _, fault := range []string{"ok", "id", "question", "truncated"} {
		t.Run(fault, func(t *testing.T) {
			dial := func(ctx context.Context, network, address string) (net.Conn, error) {
				if network != "tcp" || address != "8.8.8.8:53" {
					t.Fatalf("unexpected socket %s %s", network, address)
				}
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					prefix := make([]byte, 2)
					if _, err := io.ReadFull(server, prefix); err != nil {
						t.Error(err)
						return
					}
					body := make([]byte, binary.BigEndian.Uint16(prefix))
					if _, err := io.ReadFull(server, body); err != nil {
						t.Error(err)
						return
					}
					var q dnsmessage.Message
					if q.Unpack(body) != nil || q.RecursionDesired || q.Response || len(q.Questions) != 1 || q.Questions[0].Type != extDS || delegationName(q.Questions[0].Name) != "fixture.test" {
						t.Error("wrong question", q)
						return
					}
					ans := probeNegative("test")
					ans.ID = q.ID
					ans.Questions = q.Questions
					switch fault {
					case "id":
						ans.ID++
					case "question":
						ans.Questions[0].Type = dnsmessage.TypeA
					case "truncated":
						ans.Truncated = true
					}
					raw, err := ans.Pack()
					if err != nil {
						t.Error(err)
						return
					}
					binary.BigEndian.PutUint16(prefix, uint16(len(raw)))
					if _, err := server.Write(append(prefix, raw...)); err != nil {
						t.Error(err)
					}
				}()
				return client, nil
			}
			_, err := delegationWireExchange(context.Background(), netip.MustParseAddr("8.8.8.8"), "fixture.test", extDS, dial)
			if (err == nil) != (fault == "ok") {
				t.Fatal(fault, err)
			}
		})
	}
}

func TestStoredDelegationHealthMonthlyThrottle(t *testing.T) {
	checked := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	z := models.ExternalDomain{
		DelegationCheckedAt: &checked, DelegationState: "healthy",
		DelegationExpected: `["alpha.feok.uk","bravo.feok.uk"]`,
	}
	// Within one month: served from storage, next check is one month out.
	stored, ok := storedDelegationHealth(z, checked.AddDate(0, 0, 29))
	if !ok || !stored.FromCache || stored.State != "healthy" ||
		!stored.NextCheckAt.Equal(checked.AddDate(0, 1, 0)) || len(stored.Expected) != 2 {
		t.Fatal(stored, ok)
	}
	// At/after one month: must probe again.
	if _, ok := storedDelegationHealth(z, checked.AddDate(0, 1, 0)); ok {
		t.Fatal("expired result still served")
	}
	// Never checked: must probe.
	if _, ok := storedDelegationHealth(models.ExternalDomain{}, checked); ok {
		t.Fatal("empty result served")
	}
}
