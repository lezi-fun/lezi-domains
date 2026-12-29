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
			if err != nil || ip.Zone() != "" || ip.Is4In6() || (k == "apex_ipv4") != ip.Is4() {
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
