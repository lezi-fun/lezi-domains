// Package noxc 调用 Noxc API：feok 上架 Noxc 自有后缀
// （meoy.top/v-1.top/noxc.uk/noxc.cc/nloc.im）。
// 优先合作专用 API（A 组 /api/partner/v1/*，专用服务账号 key）；
// 若 key 是普通用户 open key（上游回 partnerKeyMismatch），自动回退
// 开放 API（B 组 /api/open/v1/*，域名归 key 账号、扣其积分）。
// 2026-12-20 实测：noxc.uk/v-1.top 开放接口 cost=0、pay=0、
// enough=true，nlOnly=true 但 message=可以注册；cost=0 时不按
// NL 专售拦截，其余后缀仍拦截。
package noxc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ErrPending 上游注册待人工审核：支付事务应回滚等回调重试，
// 重试时先查域名列表，approved 后再委派 NS 继续开通。
var ErrPending = errors.New("noxc pending review")

// ErrRejected 上游审核驳回（不扣积分、不占名）：需人工处理退款。
var ErrRejected = errors.New("noxc rejected")

// ErrInsufficientPoints 账号积分不足（数量配额不限但积分照扣）。
var ErrInsufficientPoints = errors.New("noxc insufficient points")

// ErrNLOnly 该名称为 NL 专售，API 不能注册。
var ErrNLOnly = errors.New("noxc nl-only name")

// ErrNoReleaseEndpoint is returned only when the provider has identified a
// partner account, which does not have a release endpoint. A read, network
// or open-API release failure is not permission to attempt a second write.
var ErrNoReleaseEndpoint = errors.New("noxc partner API has no domain release endpoint")

// errPartnerMismatch key 不是专用服务账号 key，触发开放 API 回退。
var errPartnerMismatch = errors.New("noxc partner key mismatch")

type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

func New(baseURL, apiKey string) *Client {
	if baseURL == "" {
		baseURL = "https://nic.299282.xyz"
	}
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), APIKey: apiKey,
		HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Client) Configured() bool { return c.APIKey != "" }

// CheckResult /check 返回的关键字段。
type CheckResult struct {
	Available bool
	Enough    bool
	NLOnly    bool
	Cost      int
	Pay       int
	Points    int
	Message   string
	ViaOpen   bool // 经开放 API（普通 key）查询
}

type domainItem struct {
	ID     int    `json:"id"`
	FQDN   string `json:"fqdn"`
	Status string `json:"status"`
}

type apiResp struct {
	Success            bool     `json:"success"`
	Message            string   `json:"message"`
	Available          *bool    `json:"available"`
	Enough             *bool    `json:"enough"`
	NLOnly             bool     `json:"nlOnly"`
	Cost               int      `json:"cost"`
	Pay                int      `json:"pay"`
	Points             int      `json:"points"`
	Status             string   `json:"status"`
	FQDN               string   `json:"fqdn"`
	ID                 int      `json:"id"`
	Need               int      `json:"need"`
	Have               int      `json:"have"`
	PartnerKeyMismatch bool     `json:"partnerKeyMismatch"`
	PartnerDisabled    bool     `json:"partnerDisabled"`
	Nameservers        []string `json:"nameservers"`
	NS                 []string `json:"ns"`
	Delegation         *struct {
		NS []string `json:"ns"`
	} `json:"delegation"`
	Items []domainItem `json:"items"`
}

func (c *Client) do(ctx context.Context, method, path string, body any) (*apiResp, int, error) {
	if c.APIKey == "" {
		return nil, 0, fmt.Errorf("noxc partner key not configured (NOXC_PARTNER_KEY)")
	}
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	const maxReply = 1 << 20
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	var out apiResp
	if readErr != nil || len(data) > maxReply || json.Unmarshal(data, &out) != nil {
		return &out, resp.StatusCode, errors.New("noxc returned an incomplete or invalid response")
	}
	if resp.StatusCode >= 300 || !out.Success {
		msg := out.Message
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		err := fmt.Errorf("noxc %s %s: HTTP %d %s", method, path, resp.StatusCode, msg)
		if out.PartnerKeyMismatch {
			err = fmt.Errorf("%w: %v", errPartnerMismatch, err)
		}
		return &out, resp.StatusCode, err
	}
	return &out, resp.StatusCode, nil
}

func checkResult(out *apiResp, viaOpen bool) *CheckResult {
	r := &CheckResult{NLOnly: out.NLOnly, Cost: out.Cost, Pay: out.Pay,
		Points: out.Points, Message: out.Message, ViaOpen: viaOpen}
	if out.Available != nil {
		r.Available = *out.Available
	}
	if out.Enough != nil {
		r.Enough = *out.Enough
	}
	// 开放接口 cost=0 的后缀（noxc.uk/v-1.top 实测）nlOnly=true
	// 只是 NL 预留标记，message=可以注册且不扣积分，不拦截。
	if viaOpen && out.Cost == 0 && out.Pay == 0 {
		r.NLOnly = false
	}
	return r
}

// Check 查询可用性、价格与积分是否够。
func (c *Client) Check(ctx context.Context, label, root string) (*CheckResult, error) {
	q := url.Values{"label": {label}, "root": {root}}
	out, _, err := c.do(ctx, http.MethodGet, "/api/partner/v1/check?"+q.Encode(), nil)
	if err == nil {
		return checkResult(out, false), nil
	}
	if !errors.Is(err, errPartnerMismatch) {
		return nil, err
	}
	out, _, err = c.do(ctx, http.MethodGet, "/api/open/v1/check?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	return checkResult(out, true), nil
}

// findDomainEntry 在账号名下查 fqdn（幂等核对）；不存在 id=0/status=""。
// viaOpen 表示经开放 API 查询（普通 key）。
func (c *Client) findDomainEntry(ctx context.Context, fqdn string) (id int, status string, viaOpen bool, err error) {
	out, _, err := c.do(ctx, http.MethodGet, "/api/partner/v1/domains", nil)
	if err != nil {
		if !errors.Is(err, errPartnerMismatch) {
			return 0, "", false, err
		}
		out, _, err = c.do(ctx, http.MethodGet, "/api/open/v1/domains", nil)
		if err != nil {
			return 0, "", true, err
		}
		viaOpen = true
	}
	for _, it := range out.Items {
		if strings.EqualFold(it.FQDN, fqdn) {
			return it.ID, it.Status, viaOpen, nil
		}
	}
	return 0, "", viaOpen, nil
}

// Register 注册并把 NS 委派到 feok 自有 NS（解析留在 feok PowerDNS）。
// 幂等：已 approved 直接补委派；pending 返回 ErrPending；
// rejected 返回 ErrRejected；积分不足返回 ErrInsufficientPoints。
func (c *Client) Register(ctx context.Context, label, root string, nameservers []string) error {
	fqdn := label + "." + root
	_, status, viaOpen, err := c.findDomainEntry(ctx, fqdn)
	if err != nil {
		return err
	}
	switch status {
	case "approved":
		return c.UpdateNameservers(ctx, fqdn, nameservers)
	case "pending":
		return fmt.Errorf("%w: %s", ErrPending, fqdn)
	}
	chk, err := c.Check(ctx, label, root)
	if err != nil {
		return err
	}
	if chk.NLOnly {
		return fmt.Errorf("%w: %s", ErrNLOnly, fqdn)
	}
	if !chk.Available {
		return fmt.Errorf("noxc register %s: not available (%s)", fqdn, chk.Message)
	}
	if !chk.Enough {
		return fmt.Errorf("%w: %s need %d have %d", ErrInsufficientPoints, fqdn, chk.Pay, chk.Points)
	}
	path := "/api/partner/v1/domains"
	if viaOpen || chk.ViaOpen {
		path = "/api/open/v1/domains"
	}
	out, code, err := c.do(ctx, http.MethodPost, path, map[string]any{
		"label": label, "root": root, "note": "from lezidomains",
	})
	if err != nil {
		if code == http.StatusPaymentRequired {
			return fmt.Errorf("%w: %s need %d have %d", ErrInsufficientPoints, fqdn, out.Need, out.Have)
		}
		if code == http.StatusConflict {
			// 并发/重复提交：再查一次状态决定幂等结果。
			_, st, _, ferr := c.findDomainEntry(ctx, fqdn)
			if ferr == nil {
				switch st {
				case "approved":
					return c.UpdateNameservers(ctx, fqdn, nameservers)
				case "pending":
					return fmt.Errorf("%w: %s", ErrPending, fqdn)
				}
			}
		}
		return err
	}
	switch out.Status {
	case "approved", "":
		// 开放接口成功响应可能不带 status，以 success 为准补委派。
		if out.Status == "" && out.FQDN == "" && out.ID == 0 {
			return fmt.Errorf("noxc register %s: unexpected empty status", fqdn)
		}
		return c.UpdateNameservers(ctx, fqdn, nameservers)
	case "pending":
		return fmt.Errorf("%w: %s", ErrPending, fqdn)
	case "rejected":
		return fmt.Errorf("%w: %s", ErrRejected, fqdn)
	default:
		return fmt.Errorf("noxc register %s: unexpected status %q", fqdn, out.Status)
	}
}

// UpdateNameservers 整体替换 NS 委派。
func (c *Client) UpdateNameservers(ctx context.Context, fqdn string, nameservers []string) error {
	out, _, err := c.do(ctx, http.MethodPost, "/api/partner/v1/nameservers", map[string]any{
		"fqdn": fqdn, "nameservers": nameservers,
	})
	if err == nil {
		return checkReturnedNS(out, nameservers)
	}
	if !errors.Is(err, errPartnerMismatch) {
		return err
	}
	// 开放 API：先按 fqdn 找 id，再 POST /{id}/delegation。
	id, _, _, ferr := c.findDomainEntry(ctx, fqdn)
	if ferr != nil {
		return ferr
	}
	if id == 0 {
		return fmt.Errorf("noxc delegation %s: domain id not found via open api", fqdn)
	}
	path := fmt.Sprintf("/api/open/v1/%d/delegation", id)
	// 开放 API 委派须带 provider（服务商 key，见 /api/open/v1/providers）
	// 与 customNs；只传 nameservers 会回 400「未知的服务商」。
	// 2026-12-25 实测：{"provider":"custom","customNs":[...]} 成功，
	// 响应为 {"delegation":{"ns":[...]}}。
	out, _, err = c.do(ctx, http.MethodPost, path, map[string]any{"provider": "custom", "customNs": nameservers})
	if err != nil {
		return err
	}
	return checkReturnedNS(out, nameservers)
}

// A documented success acknowledgement can omit the NS set. If the
// response does report it, every supplied list must match the entire set.
// An empty or partial list must not be mistaken for successful delegation.
func checkReturnedNS(out *apiResp, wanted []string) error {
	canonical := func(ns []string) []string {
		result := make([]string, 0, len(ns))
		for _, host := range ns {
			result = append(result, strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")))
		}
		slices.Sort(result)
		return slices.Compact(result)
	}
	expected := canonical(wanted)
	lists := [][]string{out.Nameservers, out.NS}
	if out.Delegation != nil {
		lists = append(lists, out.Delegation.NS)
	}
	for _, list := range lists {
		if list != nil && !slices.Equal(canonical(list), expected) {
			return errors.New("noxc returned a different nameserver set")
		}
	}
	return nil
}

// Delete 释放上游域名。合作 API 无 delete 端点；开放 API 有
// DELETE /domains/{id}（confirm=完整域名）。专用 key 时返回错误，
// 调用方回退停解析变通。
func (c *Client) Delete(ctx context.Context, fqdn string) error {
	id, status, viaOpen, err := c.findDomainEntry(ctx, fqdn)
	if err != nil {
		return err
	}
	if !viaOpen {
		if id == 0 && status == "" {
			return errors.New("noxc partner API did not identify the domain to reset")
		}
		return ErrNoReleaseEndpoint
	}
	if id == 0 {
		return errors.New("noxc open API did not identify the domain to release")
	}
	_, _, err = c.do(ctx, http.MethodDelete,
		fmt.Sprintf("/api/open/v1/domains/%d?confirm=%s", id, url.QueryEscape(fqdn)),
		map[string]any{"confirm": fqdn})
	return err
}
