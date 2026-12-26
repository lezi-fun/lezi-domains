package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	dp "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/dnspod/v20210323"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/models"
)

// A hosted parent is independent of the child's authoritative PowerDNS server.
// Registration partners already own their parent and cannot use this binding.
func CloudParent(root *models.RootDomain) bool  { return root != nil && root.ParentPluginID != "" }
func RemoteParent(root *models.RootDomain) bool { return External(root) || CloudParent(root) }

type cloudZone struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	NS   []string `json:"name_servers"`
}

func (p Plugin) ZoneNS(ctx context.Context, name string) ([]string, error) {
	if p.Kind == Nameservers && p.Configured {
		return p.Nameservers, nil
	}
	z, err := p.zone(ctx, name)
	if err != nil {
		return nil, err
	}
	return normalizeNS(z.NS)
}

var cloudID = regexp.MustCompile("^[a-fA-F0-9]{32}$")

func (p Plugin) zone(ctx context.Context, name string) (cloudZone, error) {
	var z cloudZone
	if p.Kind != Delegation || !p.Configured || !validHost(name) {
		return z, ErrDNSUnavailable
	}
	switch p.Manifest.Driver {
	case CloudflareV4:
		var zones []cloudZone
		if p.cloudflare(ctx, "/zones?name="+url.QueryEscape(name), nil, &zones) != nil || len(zones) != 1 || !cloudID.MatchString(zones[0].ID) {
			return z, ErrDNSUnavailable
		}
		z = zones[0]
	case DNSPodV3:
		client, err := p.dnspod()
		if err != nil {
			return z, err
		}
		req := dp.NewDescribeDomainRequest()
		req.Domain = &name
		resp, err := client.DescribeDomainWithContext(ctx, req)
		if err != nil || resp.Response == nil || resp.Response.DomainInfo == nil {
			return z, ErrDNSUnavailable
		}
		info := resp.Response.DomainInfo
		if info.Domain == nil {
			return z, ErrDNSUnavailable
		}
		z.Name = *info.Domain
		for _, ns := range info.DnspodNsList {
			if ns != nil {
				z.NS = append(z.NS, *ns)
			}
		}
	}
	if !strings.EqualFold(z.Name, name) {
		return cloudZone{}, ErrDNSUnavailable
	}
	return z, nil
}

// SetCloudNS only changes our own NS records at one exact child. A nil set
// withdraws the delegation. Never adopt a pre-existing unmanaged RRset.
func SetCloudNS(db *gorm.DB, cfg *config.Config, domain *models.Domain, ns []string) error {
	root := domain.RootDomain
	if !CloudParent(root) || External(root) || !ValidZone(root.Domain) || !label.MatchString(domain.Subdomain) ||
		domain.FullDomain != domain.Subdomain+"."+root.Domain {
		return ErrDNSUnavailable
	}
	p, err := Get(db, cfg, root.ParentPluginID)
	if err != nil || p.Kind != Delegation || !p.Configured {
		return ErrDNSUnavailable
	}
	ctx, cancel := context.WithTimeout(db.Statement.Context, 30*time.Second)
	defer cancel()
	wanted := map[string]bool{}
	for _, v := range ns {
		host := strings.ToLower(strings.TrimSuffix(v, "."))
		if !validHost(host) {
			return ErrNS
		}
		wanted[host] = true
	}
	if ns != nil && len(wanted) == 0 {
		return ErrNS
	}
	switch p.Manifest.Driver {
	case CloudflareV4:
		z, err := p.zone(ctx, root.Domain)
		if err != nil {
			return err
		}
		return p.cloudflareNS(ctx, z.ID, domain.FullDomain, wanted)
	case DNSPodV3:
		return p.dnspodNS(ctx, root.Domain, domain.Subdomain, wanted)
	}
	return ErrDNSUnavailable
}

const recordMark = "lezi-domains:delegation"

func (p Plugin) cloudflare(ctx context.Context, path string, body, out any) error {
	method := http.MethodGet
	var data []byte
	if body != nil {
		method = http.MethodPost
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.cloudflare.com/client/v4"+path, bytes.NewReader(data))
	if err != nil {
		return ErrDNSUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	c := &http.Client{Timeout: 12 * time.Second}
	secureClient(c)
	resp, err := c.Do(req)
	if err != nil {
		return ErrDNSUnavailable
	}
	defer resp.Body.Close()
	var result struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Info    struct {
			Pages int `json:"total_pages"`
		} `json:"result_info"`
	}
	if resp.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || !result.Success || result.Info.Pages > 1 {
		return ErrDNSUnavailable
	}
	if out != nil && (string(result.Result) == "null" || json.Unmarshal(result.Result, out) != nil) {
		return ErrDNSUnavailable
	}
	return nil
}

func (p Plugin) cloudflareNS(ctx context.Context, zone, name string, wanted map[string]bool) error {
	base := "/zones/" + zone + "/dns_records"
	var existing []struct{ ID, Type, Name, Content, Comment string }
	if err := p.cloudflare(ctx, base+"?type=NS&per_page=100&name="+url.QueryEscape(name), nil, &existing); err != nil {
		return err
	}
	var removes, adds []map[string]string
	for _, r := range existing {
		if r.Type != "NS" || !strings.EqualFold(r.Name, name) || r.Comment != recordMark || !cloudID.MatchString(r.ID) {
			return ErrDNSUnavailable
		}
		ns := strings.TrimSuffix(strings.ToLower(r.Content), ".")
		if wanted[ns] {
			delete(wanted, ns)
		} else {
			removes = append(removes, map[string]string{"id": r.ID})
		}
	}
	for host := range wanted {
		adds = append(adds, map[string]string{"name": name, "type": "NS", "content": host, "comment": recordMark})
	}
	batch := map[string]any{}
	if len(adds) > 0 {
		batch["posts"] = adds
	}
	if len(removes) > 0 {
		batch["deletes"] = removes
	}
	if len(batch) == 0 {
		return nil
	}
	return p.cloudflare(ctx, base+"/batch", batch, nil)
}

// Keep Tencent's official request signer. Reject redirects before the SDK's
// HTTP client can send headers or the signed body to another endpoint.
type podTransport struct{}

func (podTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "dnspod.tencentcloudapi.com" {
		return nil, ErrDNSUnavailable
	}
	res, err := publicTransport.RoundTrip(r)
	if err == nil && res.StatusCode/100 == 3 {
		res.Body.Close()
		return nil, ErrDNSUnavailable
	}
	return res, err
}
func (p Plugin) dnspod() (*dp.Client, error) {
	prof := profile.NewClientProfile()
	prof.HttpProfile.Endpoint = "dnspod.tencentcloudapi.com"
	prof.HttpProfile.ReqTimeout = 12
	client, err := dp.NewClient(common.NewCredential(p.SecretID, p.apiKey), "", prof)
	if err != nil {
		return nil, ErrDNSUnavailable
	}
	client.WithHttpTransport(podTransport{})
	return client, nil
}

func (p Plugin) dnspodNS(ctx context.Context, zone, sub string, wanted map[string]bool) error {
	c, err := p.dnspod()
	if err != nil {
		return err
	}
	req := dp.NewDescribeRecordListRequest()
	req.Domain = &zone
	req.SubDomain = &sub
	req.RecordType = common.StringPtr("NS")
	req.ErrorOnEmpty = common.StringPtr("no")
	resp, err := c.DescribeRecordListWithContext(ctx, req)
	if err != nil || resp.Response == nil || len(resp.Response.RecordList) >= 100 {
		return ErrDNSUnavailable
	}
	var obsolete []*uint64
	for _, r := range resp.Response.RecordList {
		if r == nil || r.RecordId == nil || r.Name == nil || *r.Name != sub || r.Type == nil || *r.Type != "NS" || r.Remark == nil || *r.Remark != recordMark || r.Value == nil {
			return ErrDNSUnavailable
		}
		ns := strings.TrimSuffix(strings.ToLower(*r.Value), ".")
		if wanted[ns] {
			delete(wanted, ns)
		} else {
			obsolete = append(obsolete, r.RecordId)
		}
	}
	// DNSPod edits individual records. Install missing targets before removing
	// stale ones; the next reconciliation resumes from the live list.
	for host := range wanted {
		add := dp.NewCreateRecordRequest()
		add.Domain = &zone
		add.SubDomain = &sub
		add.RecordType = common.StringPtr("NS")
		add.Value = common.StringPtr(host + ".")
		add.RecordLine = common.StringPtr("默认")
		add.Remark = common.StringPtr(recordMark)
		if resp, err := c.CreateRecordWithContext(ctx, add); err != nil || resp.Response == nil || resp.Response.RecordId == nil {
			return ErrDNSUnavailable
		}
	}
	for _, id := range obsolete {
		del := dp.NewDeleteRecordRequest()
		del.Domain = &zone
		del.RecordId = id
		if resp, err := c.DeleteRecordWithContext(ctx, del); err != nil || resp.Response == nil {
			return ErrDNSUnavailable
		}
	}
	return nil
}
