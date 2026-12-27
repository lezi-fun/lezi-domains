package powerdns

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// CreateExternalZone creates, never adopts, a zone. Account identifies the
// exact durable claim even after a timeout/restart. No parent zone is touched.
func (c *Client) CreateExternalZone(name, marker string, ns []string) error {
	b, err := json.Marshal(Zone{Name: ensureTrailingDot(name), Kind: "Master", Account: marker, Nameservers: ns, APIRectify: true})
	if err != nil {
		return err
	}
	_, err = c.doRequest(http.MethodPost, fmt.Sprintf("%s/api/v1/servers/%s/zones", c.BaseURL, c.ServerID), b)
	return err
}

// ReplaceExternalSets submits the confirmed RRsets in one PowerDNS PATCH.
func (c *Client) ReplaceExternalSets(zone string, sets []RRset) error {
	if len(sets) == 0 {
		return nil
	}
	return c.patchRRsets(ensureTrailingDot(zone), sets)
}
