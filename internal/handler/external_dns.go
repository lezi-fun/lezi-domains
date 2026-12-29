package handler

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"opendomain/pkg/powerdns"
)

const extMaxSets = 100
const extMaxValues = 48

type ExternalRRset struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	TTL      int      `json:"ttl"`
	Values   []string `json:"values"`
	Revision string   `json:"revision,omitempty"`
}
type externalPreview struct {
	Records  []ExternalRRset `json:"records"`
	Warnings []string        `json:"warnings"`
	DS       string          `json:"ds"` // present | none_found | unknown, not a signing assertion
}

var extInvalid = errors.New("invalid DNS value")
var extLabel = regexp.MustCompile("^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$")
var extCAATag = regexp.MustCompile("^[a-zA-Z0-9]{1,15}$")

func extToken() (string, error) {
	var b [24]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

// PowerDNS gmysql and gpgsql both allow at most 40 characters in domains.account.
// Retain the full persisted legacy token, and deterministically derive a compact
// equivalent (168 bits) for a retry. The transform must not depend on mutable
// settings, or a crash after POST could strand an owned authoritative zone.
func extCompactMarker(marker string) string {
	const legacyPrefix = "feok-ext-"
	if !strings.HasPrefix(marker, legacyPrefix) || len(marker) != len(legacyPrefix)+48 {
		return marker
	}
	if _, err := hex.DecodeString(strings.TrimPrefix(marker, legacyPrefix)); err != nil {
		return marker
	}
	sum := sha256.Sum256([]byte("external-zone-account-v2:" + marker))
	return "feok-ext2-" + base64.RawURLEncoding.EncodeToString(sum[:21])
}
func extHash(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func extName(s string) (string, bool) {
	// Keep the entire requested zone, never reduce a child to its registrable parent.
	// Normalize once so TXT challenges, reservations and authoritative zones all
	// refer to the same ASCII DNS name (including internationalized labels).
	s, err := idna.Lookup.ToASCII(strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	s = strings.ToLower(strings.TrimSuffix(s, "."))
	if len(s) > 220 || net.ParseIP(s) != nil || !nameserverHostnameRe.MatchString(s) {
		return "", false
	}
	suffix, icann := publicsuffix.PublicSuffix(s)
	apex, err := publicsuffix.EffectiveTLDPlusOne(s)
	// A tenant URL under a private PSL suffix is not evidence of a delegatable
	// zone. Keep the existing exclusion of private/unknown and special-use suffixes.
	if err != nil || !icann || s == suffix || strings.HasSuffix(s, ".arpa") || strings.HasSuffix(s, ".onion") {
		return "", false
	}
	// Bound the ancestor-zone metadata checks at confirmation time.
	if strings.Count(s, ".")-strings.Count(apex, ".") > 12 {
		return "", false
	}
	switch apex {
	case "example.com", "example.net", "example.org":
		return "", false
	}
	return s, true
}

// The UI must not infer this from the number of labels (e.g. example.co.uk).
func extDelegation(name string) string {
	if apex, err := publicsuffix.EffectiveTLDPlusOne(name); err == nil && apex != name {
		return "parent_dns"
	}
	return "registrar"
}

// Ancestors below the public suffix, nearest first. Do not consult unrelated zones.
func extParents(name string) []string {
	apex, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return nil
	}
	var parents []string
	for name != apex {
		_, rest, ok := strings.Cut(name, ".")
		if !ok {
			break
		}
		parents = append(parents, rest)
		name = rest
	}
	return parents
}
func extOwner(s, zone string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "@" {
		return s, true
	}
	if len(s)+len(zone) > 251 || s == "" || strings.HasSuffix(s, ".") {
		return "", false
	}
	for i, label := range strings.Split(s, ".") {
		if i == 0 && label == "*" {
			continue
		}
		if !extLabel.MatchString(label) {
			return "", false
		}
	}
	if s == "_lezi-verify" || strings.HasSuffix(s, "._lezi-verify") {
		return "", false
	}
	return s, true
}
func extFQ(s, z string) string {
	if s == "@" {
		return z + "."
	}
	return s + "." + z + "."
}
func extHost(s string, allowRoot bool) (string, bool) {
	if allowRoot && s == "." {
		return s, true
	}
	s = strings.ToLower(strings.TrimSuffix(s, "."))
	if len(s) > 253 || net.ParseIP(s) != nil || !nameserverHostnameRe.MatchString(s) {
		return "", false
	}
	return s + ".", true
}
func extQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 32 || c > 126:
			fmt.Fprintf(&b, "\\%03d", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Parse quoted DNS master-file character-strings, preserving TXT chunk boundaries.
func extChars(s string) ([]string, bool) {
	s = strings.TrimSpace(s)
	var parts []string
	for len(s) > 0 {
		if s[0] != '"' {
			return nil, false
		}
		s = s[1:]
		var b strings.Builder
		closed := false
		for len(s) > 0 {
			v := s[0]
			s = s[1:]
			if v == '"' {
				closed = true
				break
			}
			if v == '\\' {
				if len(s) == 0 {
					return nil, false
				}
				if len(s) >= 3 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9' && s[2] >= '0' && s[2] <= '9' {
					n, _ := strconv.Atoi(s[:3])
					if n > 255 {
						return nil, false
					}
					v = byte(n)
					s = s[3:]
				} else {
					v = s[0]
					s = s[1:]
				}
			} else if v < 32 || v == 127 {
				return nil, false
			}
			b.WriteByte(v)
		}
		if !closed || b.Len() > 255 || len(parts) >= 16 {
			return nil, false
		}
		parts = append(parts, b.String())
		if s != "" && s[0] != ' ' {
			return nil, false
		}
		s = strings.TrimSpace(s)
	}
	return parts, len(parts) > 0
}
func extValue(t, s string) (string, bool) {
	if len(s) > 4096 || strings.ContainsAny(s, "\r\n\x00") {
		return "", false
	}
	s = strings.TrimSpace(s)
	uint16str := func(v string) (string, bool) {
		n, e := strconv.ParseUint(v, 10, 16)
		return strconv.FormatUint(n, 10), e == nil
	}
	switch t {
	case "A", "AAAA":
		ip := net.ParseIP(s)
		if ip == nil || ((t == "A") != (ip.To4() != nil)) {
			return "", false
		}
		return ip.String(), true
	case "ALIAS":
		return extAliasTarget(s)
	case "CNAME":
		return extHost(s, false)
	case "MX", "SRV":
		a := strings.Fields(s)
		n := 1
		if t == "SRV" {
			n = 3
		}
		if len(a) != n+1 {
			return "", false
		}
		for i := 0; i < n; i++ {
			var ok bool
			a[i], ok = uint16str(a[i])
			if !ok {
				return "", false
			}
		}
		host, ok := extHost(a[n], true)
		a[n] = host
		return strings.Join(a, " "), ok
	case "TXT":
		parts, ok := extChars(s)
		if !ok {
			return "", false
		}
		for i := range parts {
			parts[i] = extQuote(parts[i])
		}
		return strings.Join(parts, " "), true
	case "CAA":
		a := strings.SplitN(s, " ", 3)
		if len(a) != 3 || !extCAATag.MatchString(a[1]) {
			return "", false
		}
		f, err := strconv.ParseUint(a[0], 10, 8)
		v, ok := extChars(a[2])
		if err != nil || !ok || len(v) != 1 {
			return "", false
		}
		return fmt.Sprintf("%d %s %s", f, strings.ToLower(a[1]), extQuote(v[0])), true
	}
	return "", false
}
func extNormalize(zone string, r ExternalRRset) (ExternalRRset, bool) {
	name, ok := extOwner(r.Name, zone)
	if !ok || r.TTL < 1 || r.TTL > 2147483647 || len(r.Values) == 0 || len(r.Values) > extMaxValues {
		return r, false
	}
	r.Name = name
	r.Type = strings.ToUpper(r.Type)
	if r.Type == "CNAME" && (r.Name == "@" || len(r.Values) != 1) {
		return r, false
	}
	if r.Type == "ALIAS" && (r.Name != "@" || len(r.Values) != 1) {
		return r, false
	}
	vals := make([]string, 0, len(r.Values))
	for _, v := range r.Values {
		x, ok := extValue(r.Type, v)
		if !ok {
			return r, false
		}
		vals = append(vals, x)
	}
	sort.Strings(vals)
	r.Values = slices.Compact(vals)
	r.Revision = ""
	r.Revision = extHash(r)
	return r, true
}
func (r ExternalRRset) pdns(zone string) powerdns.RRset {
	s := powerdns.RRset{Name: extFQ(r.Name, zone), Type: r.Type, TTL: r.TTL, ChangeType: "REPLACE"}
	for _, v := range r.Values {
		s.Records = append(s.Records, powerdns.Record{Content: v})
	}
	return s
}

// Each query goes to a single fixed HTTPS public recursive resolver. We never
// contact a submitted hostname's HTTP server/authority, accept a resolver URL,
// request AXFR, or follow HTTP redirects.
type extLookup func(context.Context, string, dnsmessage.Type) ([]dnsmessage.Resource, error)

func extPublicLookup() extLookup {
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return extWireLookup(client)
}
func extWireLookup(client *http.Client) extLookup {
	return func(ctx context.Context, name string, t dnsmessage.Type) ([]dnsmessage.Resource, error) {
		qname, err := dnsmessage.NewName(name + ".")
		if err != nil {
			return nil, err
		}
		q := dnsmessage.Question{Name: qname, Type: t, Class: dnsmessage.ClassINET}
		m := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true}, Questions: []dnsmessage.Question{q}}
		packed, err := m.Pack()
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", "https://cloudflare-dns.com/dns-query", bytes.NewReader(packed))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/dns-message") {
			return nil, extInvalid
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, 65536))
		if err != nil || len(b) > 65535 {
			return nil, extInvalid
		}
		var ans dnsmessage.Message
		if ans.Unpack(b) != nil || !ans.Response || ans.Truncated || ans.ID != m.ID || len(ans.Questions) != 1 || ans.Questions[0] != q {
			return nil, extInvalid
		}
		if ans.RCode == dnsmessage.RCodeNameError {
			return nil, nil
		}
		if ans.RCode != dnsmessage.RCodeSuccess {
			return nil, extInvalid
		}
		return ans.Answers, nil
	}
}

const extCAA = dnsmessage.Type(257)
const extDS = dnsmessage.Type(43)

var extTypes = map[dnsmessage.Type]string{dnsmessage.TypeA: "A", dnsmessage.TypeAAAA: "AAAA", dnsmessage.TypeCNAME: "CNAME", dnsmessage.TypeMX: "MX", dnsmessage.TypeTXT: "TXT", dnsmessage.TypeSRV: "SRV", extCAA: "CAA"}

func extMatches(r dnsmessage.Resource, n string, t dnsmessage.Type) bool {
	return r.Header.Class == dnsmessage.ClassINET && r.Header.Type == t && strings.EqualFold(r.Header.Name.String(), n+".")
}
func extProve(ctx context.Context, q extLookup, name, token string) bool {
	label := "_lezi-verify." + name
	rr, err := q(ctx, label, dnsmessage.TypeTXT)
	if err != nil {
		return false
	}
	for _, r := range rr {
		if extMatches(r, label, dnsmessage.TypeTXT) {
			v, ok := r.Body.(*dnsmessage.TXTResource)
			if ok && strings.Join(v.TXT, "") == token {
				return true
			}
		}
	}
	return false
}
func extAnswer(r dnsmessage.Resource) (string, bool) {
	switch v := r.Body.(type) {
	case *dnsmessage.AResource:
		return net.IP(v.A[:]).String(), true
	case *dnsmessage.AAAAResource:
		return net.IP(v.AAAA[:]).String(), true
	case *dnsmessage.CNAMEResource:
		return v.CNAME.String(), true
	case *dnsmessage.MXResource:
		return fmt.Sprintf("%d %s", v.Pref, v.MX.String()), true
	case *dnsmessage.SRVResource:
		return fmt.Sprintf("%d %d %d %s", v.Priority, v.Weight, v.Port, v.Target.String()), true
	case *dnsmessage.TXTResource:
		parts := make([]string, len(v.TXT))
		for i, s := range v.TXT {
			parts[i] = extQuote(s)
		}
		return strings.Join(parts, " "), len(parts) > 0
	case *dnsmessage.UnknownResource:
		if v.Type == extCAA && len(v.Data) > 2 {
			n := int(v.Data[1])
			if n > 0 && 2+n <= len(v.Data) {
				return fmt.Sprintf("%d %s %s", v.Data[0], string(v.Data[2:2+n]), extQuote(string(v.Data[2+n:]))), true
			}
		}
	}
	return "", false
}
func extDiscover(parent context.Context, q extLookup, z string) (externalPreview, error) {
	ctx, cancel := context.WithTimeout(parent, 16*time.Second)
	defer cancel()
	p := externalPreview{Records: []ExternalRRset{}, Warnings: []string{}, DS: "unknown"}
	type job struct {
		rel string
		t   dnsmessage.Type
	}
	jobs := []job{}
	nonce, err := extToken()
	if err != nil {
		return p, err
	}
	wild := "ld-check-" + nonce[:16]
	for _, rel := range []string{"@", wild, "www", "mail", "smtp", "imap", "autodiscover", "_dmarc"} {
		ts := []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA, dnsmessage.TypeCNAME}
		switch rel {
		case "@":
			ts = []dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA, dnsmessage.TypeMX, dnsmessage.TypeTXT, extCAA, extDS}
			if extDelegation(z) == "parent_dns" {
				// Unlike a registered apex, a name becoming a child zone may
				// currently be a CNAME. Report it; never flatten the target.
				ts = append(ts, dnsmessage.TypeCNAME)
			}
		case wild:
			ts = append(ts, dnsmessage.TypeTXT)
		case "_dmarc":
			ts = []dnsmessage.Type{dnsmessage.TypeTXT, dnsmessage.TypeCNAME}
		}
		for _, t := range ts {
			jobs = append(jobs, job{rel, t})
		}
	}
	type answer struct {
		j  job
		rs []dnsmessage.Resource
		e  error
	}
	out := make(chan answer, len(jobs))
	in := make(chan job, len(jobs))
	for _, j := range jobs {
		in <- j
	}
	close(in)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range in {
				n := strings.TrimSuffix(extFQ(j.rel, z), ".")
				rs, e := q(ctx, n, j.t)
				out <- answer{j, rs, e}
			}
		}()
	}
	wg.Wait()
	close(out)
	wildcard := map[dnsmessage.Type]bool{}
	var candidate []ExternalRRset
	bad := map[string]bool{}
	for a := range out {
		j := a.j
		n := strings.TrimSuffix(extFQ(j.rel, z), ".")
		if a.e != nil {
			if j.rel == wild {
				wildcard[j.t] = true
			}
			bad["partial_query"] = true
			continue
		}
		if j.rel == "@" && j.t == dnsmessage.TypeCNAME {
			for _, r := range a.rs {
				if extMatches(r, n, dnsmessage.TypeCNAME) {
					bad["child_alias"] = true
				}
			}
			continue
		}
		if j.t == extDS {
			p.DS = "none_found"
			for _, r := range a.rs {
				if extMatches(r, n, extDS) {
					p.DS = "present"
				}
			}
			continue
		}
		r := ExternalRRset{Name: j.rel, Type: extTypes[j.t], TTL: 2147483647}
		incomplete := false
		for _, a := range a.rs {
			if !extMatches(a, n, j.t) {
				continue
			}
			if j.rel == wild {
				wildcard[j.t] = true
				continue
			}
			v, ok := extAnswer(a)
			if !ok {
				bad["omitted_format"] = true
				incomplete = true
				continue
			}
			r.Values = append(r.Values, v)
			r.TTL = min(r.TTL, max(1, int(a.Header.TTL)))
		}
		if !incomplete && len(r.Values) > 0 {
			nr, ok := extNormalize(z, r)
			if !ok {
				bad["omitted_limit"] = true
				continue
			}
			candidate = append(candidate, nr)
		}
	}
	for _, r := range candidate {
		skip := false
		if r.Name != "@" {
			for t := range wildcard {
				if extTypes[t] == r.Type {
					skip = true
				}
			}
		}
		if !skip {
			p.Records = append(p.Records, r)
		}
	}
	if len(wildcard) > 0 {
		bad["wildcard"] = true
	}
	// A resolver can observe changes mid-scan. Do not import conflicting owner data.
	aliases := map[string]string{}
	conflict := map[string]bool{}
	for _, r := range p.Records {
		old := aliases[r.Name]
		if old != "" && old != r.Type && (old == "CNAME" || r.Type == "CNAME") {
			conflict[r.Name] = true
		}
		aliases[r.Name] = r.Type
	}
	p.Records = slices.DeleteFunc(p.Records, func(r ExternalRRset) bool {
		return conflict[r.Name] || (bad["child_alias"] && r.Name == "@")
	})
	if len(conflict) > 0 {
		bad["conflict"] = true
	}
	sort.Slice(p.Records, func(i, j int) bool {
		return p.Records[i].Name+"\x00"+p.Records[i].Type < p.Records[j].Name+"\x00"+p.Records[j].Type
	})
	for w := range bad {
		p.Warnings = append(p.Warnings, w)
	}
	sort.Strings(p.Warnings)
	return p, nil
}
