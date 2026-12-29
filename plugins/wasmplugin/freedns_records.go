package wasmplugin

import (
	"encoding/json"
	"net/netip"
	"strings"
	"unicode"
)

type FreeDNSRecord struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	TTL   int    `json:"ttl"`
}

// FreeDNS requires an address or a CNAME. A delegated child apex also has SOA
// and NS, so a literal CNAME cannot safely survive delegation. Never invent an
// address/target just to satisfy the registry. Accept TXT only alongside A/AAAA.
// Mirror the registry's public-address requirement here, before an order is
// taken. These are record *values*, never socket destinations.
var freeDNSReserved = func() []netip.Prefix {
	var out []netip.Prefix
	for _, n := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "::/96", "2001:db8::/32", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(n))
	}
	return out
}()

func freeDNSPublic(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.Is4In6() || ip.Zone() != "" {
		return false
	}
	for _, p := range freeDNSReserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}
func FreeDNSRecords(raw json.RawMessage) ([]FreeDNSRecord, bool) {
	v, ok := readJSON(raw, MaxConfigSize)
	obj, okObj := v.(map[string]any)
	if !ok || !okObj || !only(obj, "apex_ipv4", "apex_ipv6", "apex_txt") {
		return nil, false
	}
	var rows []FreeDNSRecord
	for _, k := range []string{"apex_ipv4", "apex_ipv6", "apex_txt"} {
		x, present := obj[k]
		if !present {
			continue
		}
		s, ok := x.(string)
		if !ok {
			return nil, false
		}
		if s == "" {
			continue
		}
		if strings.TrimSpace(s) != s || len(s) > 255 || strings.IndexFunc(s, unicode.IsControl) != -1 {
			return nil, false
		}
		typ := "TXT"
		if k != "apex_txt" {
			ip, err := netip.ParseAddr(s)
			if err != nil || !freeDNSPublic(ip) || (k == "apex_ipv4") != ip.Is4() {
				return nil, false
			}
			s = ip.String()
			typ = "AAAA"
			if ip.Is4() {
				typ = "A"
			}
		} else if len(rows) == 0 {
			return nil, false
		}
		rows = append(rows, FreeDNSRecord{"@", typ, s, 3600})
	}
	return rows, len(rows) > 0
}
