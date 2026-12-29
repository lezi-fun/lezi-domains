package handler

import (
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"opendomain/pkg/powerdns"
	"strings"
)

type extAliasCapability struct {
	Available bool   `json:"available"`
	Mode      string `json:"mode,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func (h *ExternalDomainHandler) apexAliasCapability(z *powerdns.Zone) extAliasCapability {
	mode := strings.ToLower(strings.TrimSpace(h.cfg.PowerDNS.HostedApexAlias))
	why := func(s string) extAliasCapability { return extAliasCapability{Reason: s} }
	if mode != "" && mode != "auto" && mode != "confirmed" {
		return why("disabled")
	}
	if z == nil || !z.DNSSECStatusKnown {
		return why("unknown")
	}
	if z.DNSsec {
		if h.signedFlattenReady(z) {
			return extAliasCapability{Available: true, Mode: "managed"}
		}
		return why("signed")
	} // Direct expanded ALIAS answers are never live-signed.
	switch strings.ToLower(z.Kind) {
	case "native", "master", "primary":
	default:
		return why("not_writable")
	}
	ready, transfers, err := h.pdns.AliasSettings()
	if err != nil {
		return why("unknown")
	}
	if !ready {
		return why("resolver")
	}
	// A native/shared database can serve several independent daemons without
	// enabling primary/secondary transfer settings. Never infer their
	// resolver configuration from this single API. NS names can be aliases
	// of one process; only the operator can attest that topology.
	ns := map[string]bool{}
	for _, s := range z.RRsets {
		if s.Type == "NS" && strings.EqualFold(s.Name, z.Name) {
			for _, r := range s.Records {
				if !r.Disabled && r.Content != "" {
					ns[strings.ToLower(r.Content)] = true
				}
			}
		}
	}
	if len(ns) == 0 {
		return why("unknown")
	}
	if (transfers || len(ns) > 1) && mode != "confirmed" {
		return why("secondaries")
	}
	return extAliasCapability{Available: true, Mode: "native"}
}
func (c extAliasCapability) description() string {
	switch c.Reason {
	case "signed":
		return "此区域已开启 DNSSEC，当前权威服务不能在线签署展开的地址。原有记录和签名保持不变。"
	case "resolver":
		return "权威服务未配置 ALIAS 展开或递归解析器。请联系管理员，或使用 A/AAAA。"
	case "secondaries":
		return "管理员尚未确认各权威节点都能展开根域别名。"
	case "disabled":
		return "管理员已停用根域别名。"
	default:
		return "未能确认权威服务支持根域别名，未修改记录。"
	}
}
func extAliasTarget(s string) (string, bool) {
	ascii, err := idna.Lookup.ToASCII(strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	fq, ok := extHost(ascii, false)
	if !ok {
		return "", false
	}
	labels := strings.Split(strings.TrimSuffix(fq, "."), ".")
	tld := labels[len(labels)-1]
	_, icann := publicsuffix.PublicSuffix(tld)
	if !icann || tld == "arpa" || tld == "onion" {
		return "", false
	}
	return fq, true
}
func extConflictingRecord(z string, zone *powerdns.Zone, want ExternalRRset) error {
	for _, s := range zone.RRsets {
		if !strings.EqualFold(s.Name, extFQ(want.Name, z)) || s.Type == want.Type {
			continue
		}
		if s.Type == "CNAME" || want.Type == "CNAME" {
			return extFail(409, "CNAME 不能与同名的其他记录并存。")
		}
		if want.Name != "@" {
			continue
		}
		addr := func(t string) bool { return t == "A" || t == "AAAA" || t == "LUA" || t == "DNAME" }
		if (want.Type == "ALIAS" && addr(s.Type)) || (s.Type == "ALIAS" && addr(want.Type)) {
			return extFail(409, "根域别名与现有地址或动态记录冲突。请核对并单独删除冲突记录；不会自动覆盖。")
		}
	}
	return nil
}

// Follow only the edges of the local zone, including wildcard owners and
// empty nonterminals. Cross-authority aliases are resolved by the configured
// recursive resolver; this is not a promise to predict their future contents.
func extAliasLoop(zone string, z *powerdns.Zone, want ExternalRRset) bool {
	apex := strings.ToLower(zone) + "."
	nodes := map[string]bool{apex: true}
	edges := map[string]string{}
	blocked := map[string]bool{}
	add := func(n, t string, values []powerdns.Record) {
		n = strings.ToLower(n)
		if n != apex && !strings.HasSuffix(n, "."+apex) {
			return
		}
		if n == extFQ(want.Name, zone) && t == want.Type {
			return
		}
		active := false
		for _, r := range values {
			if !r.Disabled {
				active = true
				break
			}
		}
		if !active {
			return
		}
		for p := n; ; {
			nodes[p] = true
			if p == apex {
				break
			}
			_, p, _ = strings.Cut(p, ".")
		}
		if t == "LUA" || t == "DNAME" {
			blocked[n] = true
		}
		if t == "CNAME" || t == "ALIAS" {
			for _, rr := range values {
				if !rr.Disabled {
					edges[n] = strings.ToLower(rr.Content)
					break
				}
			}
		}
	}
	for _, s := range z.RRsets {
		add(s.Name, s.Type, s.Records)
	}
	owner := extFQ(want.Name, zone)
	for p := owner; ; {
		nodes[p] = true
		if p == apex {
			break
		}
		_, p, _ = strings.Cut(p, ".")
	}
	edges[owner] = want.Values[0]
	target := edges[apex]
	if target == "" {
		return false
	}
	seen := map[string]bool{apex: true}
	for i := 0; i < 64; i++ {
		if target != apex && !strings.HasSuffix(target, "."+apex) {
			return false
		}
		if seen[target] {
			return true
		}
		seen[target] = true
		n := target
		if !nodes[n] {
			for !nodes[n] {
				_, n, _ = strings.Cut(n, ".")
				if blocked[n] {
					return true
				}
			}
			n = "*." + n
		}
		if blocked[n] {
			return true
		}
		target = edges[n]
		if target == "" {
			return false
		}
	}
	return true
}
