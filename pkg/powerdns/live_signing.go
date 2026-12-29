package powerdns

import (
	"encoding/json"
	"fmt"
	"strings"
)

// IsLiveSigning checks actual authority metadata, key availability and the
// API-RECTIFY mode. Never infer live signing simply from dnssec=true, which
// also covers presigned zones where writing an RRset would invalidate RRSIG.
func (c *Client) IsLiveSigning(z *Zone) (bool, error) {
	if z == nil || !z.DNSSECStatusKnown || !z.DNSsec || !z.APIRectify {
		return false, nil
	}
	url := fmt.Sprintf("%s/api/v1/servers/%s/zones/%s/metadata", c.BaseURL, c.ServerID, ensureTrailingDot(z.Name))
	b, err := c.doRequest("GET", url, nil)
	if err != nil {
		return false, err
	}
	var meta []struct {
		Kind     string   `json:"kind"`
		Metadata []string `json:"metadata"`
	}
	if err = json.Unmarshal(b, &meta); err != nil {
		return false, err
	}
	if meta == nil {
		return false, fmt.Errorf("missing authority metadata")
	}
	for _, m := range meta {
		if strings.EqualFold(m.Kind, "PRESIGNED") && len(m.Metadata) > 0 {
			return false, nil
		}
	}
	keys, err := c.GetCryptoKeys(z.Name)
	if err != nil {
		return false, err
	}
	signing, published := false, false
	for _, k := range keys {
		if k.Active && k.Published && (k.KeyType == "zsk" || k.KeyType == "csk") {
			signing = true
		}
		if k.Active && k.Published && (k.KeyType == "ksk" || k.KeyType == "csk") {
			published = true
		}
	}
	return signing && published, nil
}
