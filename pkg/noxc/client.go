// Package noxc 调用 Noxc 合作专用 API（A 组 /api/partner/v1/*）：
// feok 上架 Noxc 自有后缀（meoy.top/v-1.top/noxc.uk/noxc.cc/nloc.im）。
// 只认 Noxc 为合作方单独开的专用服务账号 key（nk_ 前缀）；普通用户
// open key 会被上游以 partnerKeyMismatch 拒绝。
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
	"strings"
	"time"
)

// ErrPending 上游注册待人工审核：支付事务应回滚等回调重试，
// 重试时先查域名列表，approved 后再委派 NS 继续开通。
var ErrPending = errors.New("noxc pending review")

// ErrRejected 上游审核驳回（不扣积分、不占名）：需人工处理退款。
var ErrRejected = errors.New("noxc rejected")

// ErrInsufficientPoints 专用服务账号积分不足（数量配额不限但积分照扣）。
var ErrInsufficientPoints = errors.New("noxc insufficient points")

// ErrNLOnly 该名称为 NL 专售，合作 API 不能注册。
var ErrNLOnly = errors.New("noxc nl-only name")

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
}

type apiResp struct {
	Success            bool   `json:"success"`
	Message            string `json:"message"`
	Available          *bool  `json:"available"`
	Enough             *bool  `json:"enough"`
	NLOnly             bool   `json:"nlOnly"`
	Cost               int    `json:"cost"`
	Pay                int    `json:"pay"`
	Points             int    `json:"points"`
	Status             string `json:"status"`
	FQDN               string `json:"fqdn"`
	Need               int    `json:"need"`
	Have               int    `json:"have"`
	PartnerKeyMismatch bool   `json:"partnerKeyMismatch"`
	PartnerDisabled    bool   `json:"partnerDisabled"`
	Items              []struct {
		FQDN   string `json:"fqdn"`
		Status string `json:"status"`
	} `json:"items"`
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
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out apiResp
	_ = json.Unmarshal(data, &out)
	if resp.StatusCode >= 300 || !out.Success {
		msg := out.Message
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		return &out, resp.StatusCode, fmt.Errorf("noxc %s %s: HTTP %d %s", method, path, resp.StatusCode, msg)
	}
	return &out, resp.StatusCode, nil
}

// Check 查询可用性、价格与积分是否够。
func (c *Client) Check(ctx context.Context, label, root string) (*CheckResult, error) {
	q := url.Values{"label": {label}, "root": {root}}
	out, _, err := c.do(ctx, http.MethodGet, "/api/partner/v1/check?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	r := &CheckResult{NLOnly: out.NLOnly, Cost: out.Cost, Pay: out.Pay,
		Points: out.Points, Message: out.Message}
	if out.Available != nil {
		r.Available = *out.Available
	}
	if out.Enough != nil {
		r.Enough = *out.Enough
	}
	return r, nil
}

// findDomain 在服务账号名下查 fqdn 状态（幂等核对）；不存在返回空串。
func (c *Client) findDomain(ctx context.Context, fqdn string) (string, error) {
	out, _, err := c.do(ctx, http.MethodGet, "/api/partner/v1/domains", nil)
	if err != nil {
		return "", err
	}
	for _, it := range out.Items {
		if strings.EqualFold(it.FQDN, fqdn) {
			return it.Status, nil
		}
	}
	return "", nil
}

// Register 注册并把 NS 委派到 feok 自有 NS（解析留在 feok PowerDNS）。
// 幂等：已 approved 直接补委派；pending 返回 ErrPending；
// rejected 返回 ErrRejected；积分不足返回 ErrInsufficientPoints。
func (c *Client) Register(ctx context.Context, label, root string, nameservers []string) error {
	fqdn := label + "." + root
	status, err := c.findDomain(ctx, fqdn)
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
	out, code, err := c.do(ctx, http.MethodPost, "/api/partner/v1/domains", map[string]any{
		"label": label, "root": root, "note": "from lezidomains",
	})
	if err != nil {
		if code == http.StatusPaymentRequired {
			return fmt.Errorf("%w: %s need %d have %d", ErrInsufficientPoints, fqdn, out.Need, out.Have)
		}
		if code == http.StatusConflict {
			// 并发/重复提交：再查一次状态决定幂等结果。
			st, ferr := c.findDomain(ctx, fqdn)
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
	case "approved":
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
	_, _, err := c.do(ctx, http.MethodPost, "/api/partner/v1/nameservers", map[string]any{
		"fqdn": fqdn, "nameservers": nameservers,
	})
	return err
}
