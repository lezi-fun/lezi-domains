package powerdns

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// AliasSettings reads only the facts needed for live ALIAS expansion on this
// authority. PowerDNS Authoritative exposes only the bulk /config endpoint.
// Never return configuration values (including resolver addresses), log the
// response, or retain it in a shared cache. A child-scoped client cannot use it.
func (c *Client) AliasSettings() (ready, transfers bool, err error) {
	if c.HasChildClaim() {
		return false, false, ErrChildClaim
	}
	parent := c.requestContext
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/v1/servers/%s/config", c.BaseURL, c.ServerID), nil)
	if e != nil {
		return false, false, e
	}
	req.Header.Set("X-API-Key", c.APIKey)
	client := *c.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, e := client.Do(req)
	if e != nil {
		return false, false, fmt.Errorf("PowerDNS capability check unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false, false, fmt.Errorf("PowerDNS capability check unavailable")
	}
	const limit = 256 << 10
	buf, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil || len(buf) > limit {
		return false, false, fmt.Errorf("invalid PowerDNS capability response")
	}
	var settings []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if json.Unmarshal(buf, &settings) != nil {
		return false, false, fmt.Errorf("invalid PowerDNS configuration response")
	}
	yes := func(s string) bool { return s == "yes" || s == "on" || s == "true" || s == "1" }
	var expand, resolver bool
	for _, s := range settings {
		v := strings.TrimSpace(s.Value)
		switch s.Name {
		case "resolver":
			resolver = usableAliasResolver(v)
		case "expand-alias":
			expand = yes(strings.ToLower(v))
		case "primary", "master":
			transfers = transfers || yes(strings.ToLower(v))
		case "also-notify":
			transfers = transfers || v != ""
		}
	}
	return expand && resolver, transfers || c.TSIGKeyName != "", nil
}

// PowerDNS resolver= is an IP address with an optional port. Loopback/private
// addresses are valid for a dedicated recursor; unspecified or zero ports are not.
func usableAliasResolver(v string) bool {
	addr, err := netip.ParseAddr(v)
	if err != nil {
		ap, e := netip.ParseAddrPort(v)
		if e != nil || ap.Port() == 0 {
			return false
		}
		addr = ap.Addr()
	}
	a := addr.Unmap()
	return a.IsValid() && !a.IsUnspecified() && !a.IsMulticast() && a.String() != "255.255.255.255"
}
