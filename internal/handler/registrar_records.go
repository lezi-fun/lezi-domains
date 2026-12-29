package handler

import (
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

// Stored sync flags refer to a previous authoritative state. For a missing
// child we can atomically restore supported, validated user data on CREATE;
// never PATCH a pre-existing child to reconcile these expectations.
func ensureRegistrarChildRecords(db *gorm.DB, pdns *powerdns.Client, d *models.Domain, ns []string) error {
	var rows []models.DNSRecord
	if e := db.Where("domain_id=? AND is_active=?", d.ID, true).Order("id").Find(&rows).Error; e != nil {
		return e
	}
	sets, ok := registrarRecordSets(d.FullDomain, rows)
	if !ok {
		return powerdns.ErrChildClaim
	}
	if e := pdns.CreateClaimedZone(d.FullDomain, ns, sets); e != nil {
		return e
	}
	if len(sets) == 0 {
		return nil
	}
	z, e := pdns.GetZone(d.FullDomain)
	if e != nil || !registrarSetsPresent(sets, z) {
		return powerdns.ErrChildClaim
	}
	return nil
}
func registrarRecordSets(domain string, rows []models.DNSRecord) ([]powerdns.RRset, bool) {
	var sets []powerdns.RRset
	index := map[[2]string]int{}
	for _, r := range rows {
		if r.TTL < 60 || r.TTL > 86400 || r.Content == "" || validateDNSRecord(r.Type, r.Content) != nil {
			return nil, false
		}
		name := strings.ToLower(ensureTrailingDot(buildRecordFQDN(r.Name, domain)))
		typ := r.Type
		v := normalizePowerDNSContent(typ, r.Content)
		switch typ {
		case "A", "AAAA", "TXT", "CNAME", "ALIAS", "MX", "NS", "SRV", "CAA":
		default:
			return nil, false
		}
		if typ == "MX" && r.Priority != nil {
			v = fmt.Sprintf("%d %s", *r.Priority, v)
		}
		// Never replay unknown LUA or arbitrary user programs. The only supported
		// generated LUA here is the same validated, literal hostname CNAME flattening.
		if typ == "CNAME" && isApexRecord(r.Name) {
			host := strings.TrimSuffix(r.Content, ".")
			if !isValidHostname(host) {
				return nil, false
			}
			typ = "LUA"
			v = fmt.Sprintf("CNAME \";return '%s.'\"", host)
		}
		k := [2]string{name, typ}
		i, ok := index[k]
		if !ok {
			i = len(sets)
			index[k] = i
			sets = append(sets, powerdns.RRset{Name: name, Type: typ, TTL: r.TTL})
		}
		if sets[i].TTL != r.TTL {
			return nil, false
		}
		sets[i].Records = append(sets[i].Records, powerdns.Record{Content: v})
	}
	return sets, true
}
func registrarSetsPresent(wanted []powerdns.RRset, z *powerdns.Zone) bool {
	live := map[[2]string]powerdns.RRset{}
	for _, s := range z.RRsets {
		k := [2]string{strings.ToLower(s.Name), s.Type}
		if _, ok := live[k]; ok {
			return false
		}
		live[k] = s
	}
	contents := func(records []powerdns.Record) []string {
		var out []string
		for _, r := range records {
			if r.Disabled {
				return nil
			}
			out = append(out, r.Content)
		}
		sort.Strings(out)
		return out
	}
	for _, s := range wanted {
		v, ok := live[[2]string{s.Name, s.Type}]
		if !ok || v.TTL != s.TTL || len(v.Records) != len(s.Records) {
			return false
		}
		a, b := contents(v.Records), contents(s.Records)
		if len(a) == 0 || len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
	}
	return true
}
