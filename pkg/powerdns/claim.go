package powerdns

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
)

// PowerDNS has no compare-and-swap on zone deletion. Verification and mutation
// are serialized against other host clients; administrators of the authority
// must not replace zones concurrently behind the host's back.
var ErrChildClaim = errors.New("child DNS zone ownership or apex delegation could not be confirmed")

type childClaim struct {
	name, marker string
	ns           []string
}

func claimNS(ns []string) []string {
	out := make([]string, 0, len(ns))
	for _, s := range ns {
		n := strings.ToLower(ensureTrailingDot(strings.TrimSpace(s)))
		if n == "" || n == "." {
			return nil
		}
		out = append(out, n)
	}
	sort.Strings(out)
	if len(out) < 2 || len(slices.Compact(slices.Clone(out))) != len(out) {
		return nil
	}
	return out
}

func (c *Client) WithChildClaim(domain, marker string, ns []string) (*Client, error) {
	ns = claimNS(ns)
	if c == nil || len(ns) == 0 || marker == "" || len(marker) > 39 || domain == "" || strings.ContainsAny(domain, "/%?#") {
		return nil, ErrChildClaim
	}
	scoped := *c
	scoped.claim = &childClaim{strings.ToLower(ensureTrailingDot(domain)), marker, ns}
	return &scoped, nil
}
func (c *Client) HasChildClaim() bool { return c != nil && c.claim != nil }
func (c *Client) claimURL() string {
	return fmt.Sprintf("%s/api/v1/servers/%s/zones/%s", c.BaseURL, c.ServerID, c.claim.name)
}
func (c *Client) checkIdentity(body []byte) bool {
	var zone Zone
	return json.Unmarshal(body, &zone) == nil && strings.EqualFold(zone.Name, c.claim.name) && zone.Account == c.claim.marker && (zone.Kind == "Master" || zone.Kind == "Primary" || zone.Kind == "Native")
}

// Check identity on a metadata-only request before reading any records, and
// check it again in the same response that supplies the apex NS.
func (c *Client) confirmClaim() error {
	base := c.claimURL()
	meta, e := c.requestUnlocked("GET", base+"?rrsets=false", nil)
	if e != nil {
		return e
	}
	if !c.checkIdentity(meta) {
		return ErrChildClaim
	}
	data, e := c.requestUnlocked("GET", base+"?rrset_name="+url.QueryEscape(c.claim.name)+"&rrset_type=NS", nil)
	if e != nil {
		return ErrChildClaim
	} // existing metadata followed by a missing or unreadable apex is not absence
	var zone Zone
	if !c.checkIdentity(data) || json.Unmarshal(data, &zone) != nil {
		return ErrChildClaim
	}
	var seen bool
	for _, r := range zone.RRsets {
		if strings.EqualFold(r.Name, c.claim.name) && r.Type == "NS" {
			if seen {
				return ErrChildClaim
			}
			seen = true
			var ns []string
			for _, a := range r.Records {
				if a.Disabled {
					return ErrChildClaim
				}
				ns = append(ns, a.Content)
			}
			if !slices.Equal(claimNS(ns), c.claim.ns) {
				return ErrChildClaim
			}
		}
	}
	if !seen {
		return ErrChildClaim
	}
	return nil
}

// CreateClaimedZone atomically puts the account and optional bootstrap data in
// the first POST. Never PATCH an existing zone or rely on a creation ACK.
// A conflict/timeout is resolved only by a new verified read, never replayed.
func (c *Client) CreateClaimedZone(domain string, ns []string, initial []RRset) error {
	if !c.HasChildClaim() || !strings.EqualFold(ensureTrailingDot(domain), c.claim.name) || !slices.Equal(claimNS(ns), c.claim.ns) {
		return ErrChildClaim
	}
	base := c.claimURL()
	if e := func() error {
		unlock := lockZoneForWrite("POST", base)
		defer unlock()
		if e := c.confirmClaim(); e == nil {
			return nil
		} else if !IsNotFound(e) {
			return e
		}
		for _, r := range initial {
			name := strings.ToLower(r.Name)
			if (name != c.claim.name && !strings.HasSuffix(name, "."+c.claim.name)) || strings.ContainsAny(name, "/?#%") || len(r.Records) == 0 || r.TTL < 60 || r.TTL > 86400 || r.ChangeType != "" || (name == c.claim.name && r.Type == "NS") {
				return ErrChildClaim
			}
			switch r.Type {
			case "A", "AAAA", "TXT", "NS", "MX", "ALIAS", "CNAME", "CAA", "SRV", "LUA":
			default:
				return ErrChildClaim
			}
		}
		// PowerDNS requires absolute names in the nameservers array.
		data, e := json.Marshal(Zone{Name: c.claim.name, Kind: "Master", Account: c.claim.marker, Nameservers: c.claim.ns, APIRectify: true, RRsets: initial})
		if e != nil {
			return e
		}
		_, postErr := c.requestUnlocked(http.MethodPost, strings.TrimSuffix(base, "/"+c.claim.name), data)
		if e = c.confirmClaim(); e != nil {
			if postErr != nil {
				return errors.Join(ErrChildClaim, e)
			}
			return e
		}
		return nil
	}(); e != nil {
		return e
	}
	if c.TSIGKeyName != "" {
		return c.ActivateTSIGKey(domain, c.TSIGKeyName)
	}
	return nil
}

// Check even operations reached via scanner/DNSSEC/record synchronization,
// not only the happy-path create. Never permit this client to access the parent.
func (c *Client) claimedRequest(method, raw string, body []byte) ([]byte, error) {
	base := c.claimURL()
	if raw != base && !strings.HasPrefix(raw, base+"?") && !strings.HasPrefix(raw, base+"/") {
		return nil, ErrChildClaim
	}
	unlock := lockZoneForWrite("PATCH", base)
	defer unlock()
	if e := c.confirmClaim(); e != nil {
		return nil, e
	}
	var patch struct {
		RRsets []RRset `json:"rrsets"`
	}
	if method == "PATCH" {
		if raw != base || json.Unmarshal(body, &patch) != nil || len(patch.RRsets) == 0 {
			return nil, ErrChildClaim
		}
		for _, r := range patch.RRsets {
			name := strings.ToLower(r.Name)
			if (name != c.claim.name && !strings.HasSuffix(name, "."+c.claim.name)) || strings.ContainsAny(name, "/?#%") || (r.ChangeType != "REPLACE" && r.ChangeType != "DELETE") || r.Type == "SOA" || (name == c.claim.name && r.Type == "NS") {
				return nil, ErrChildClaim
			}
		}
	}
	data, e := c.requestUnlocked(method, raw, body)
	if e != nil {
		return nil, e
	}
	if method == "GET" && (raw == base || strings.HasPrefix(raw, base+"?")) && !c.checkIdentity(data) {
		return nil, ErrChildClaim
	}
	if method == "PATCH" {
		// A 204 receipt alone cannot prove that the desired records were installed.
		out, e := c.requestUnlocked("GET", base, nil)
		if e != nil || !c.checkIdentity(out) {
			return nil, ErrChildClaim
		}
		var z Zone
		if json.Unmarshal(out, &z) != nil {
			return nil, ErrChildClaim
		}
		for _, r := range patch.RRsets {
			found := false
			for _, got := range z.RRsets {
				if !strings.EqualFold(got.Name, r.Name) || got.Type != r.Type {
					continue
				}
				if found || r.ChangeType == "DELETE" || r.TTL != got.TTL || !sameClaimRecords(r.Records, got.Records) {
					return nil, ErrChildClaim
				}
				found = true
			}
			if !found && r.ChangeType != "DELETE" && len(r.Records) > 0 {
				return nil, ErrChildClaim
			}
		}
	}
	if method == "DELETE" && raw == base {
		_, e = c.requestUnlocked("GET", base+"?rrsets=false", nil)
		if !IsNotFound(e) {
			return nil, ErrChildClaim
		}
	}
	return data, nil
}

// PreflightClaim runs before side effects on another service (registrar NS or
// release). Absence is safe; an existing unrecognized zone is not.
func (c *Client) PreflightClaim(domain string) error {
	if !c.HasChildClaim() {
		return nil
	}
	_, e := c.GetZoneInfo(domain)
	if IsNotFound(e) {
		return nil
	}
	return e
}

func sameClaimRecords(a, b []Record) bool {
	if len(a) != len(b) {
		return false
	}
	counts := map[Record]int{}
	for _, v := range a {
		counts[v]++
	}
	for _, v := range b {
		counts[v]--
		if counts[v] < 0 {
			return false
		}
	}
	return true
}
