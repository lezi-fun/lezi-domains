package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const activitySiteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
const activityTurnstileAction = "daily_checkin"

var (
	errActivityChallengeInvalid     = errors.New("check-in challenge invalid or expired")
	errActivityChallengeUnavailable = errors.New("check-in verification service unavailable")
)

// Only the fixed Cloudflare origin may see the token and secret. Do not forward IPs,
// cookies or inbound headers. No redirects, environment-controlled endpoint or debug
// success path are accepted.
var activitySiteverifyClient = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
}

func activityVerifyTurnstile(ctx context.Context, secret, token, hostname string, now time.Time) error {
	return activityVerifyWithClient(ctx, activitySiteverifyClient, secret, token, hostname, now)
}

func activityVerifyWithClient(ctx context.Context, client *http.Client, secret, token, hostname string, now time.Time) error {
	if secret == "" || hostname == "" || strings.TrimSpace(hostname) != hostname || strings.ContainsAny(hostname, "/:@*?#") {
		return errActivityChallengeUnavailable
	}
	if token == "" || len(token) > 2048 || strings.TrimSpace(token) != token {
		return errActivityChallengeInvalid
	}
	form := url.Values{"response": {token}, "secret": {secret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, activitySiteverifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return errActivityChallengeUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return errActivityChallengeUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errActivityChallengeUnavailable
	}
	const maxResponse = 16384
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return errActivityChallengeUnavailable
	}
	var verdict struct {
		Success       *bool     `json:"success"`
		Hostname      string    `json:"hostname"`
		Action        string    `json:"action"`
		ChallengeTime time.Time `json:"challenge_ts"`
		Codes         []string  `json:"error-codes"`
	}
	if json.Unmarshal(data, &verdict) != nil || verdict.Success == nil {
		return errActivityChallengeUnavailable
	}
	for _, code := range verdict.Codes {
		switch code {
		case "internal-error", "invalid-input-secret", "missing-input-secret":
			return errActivityChallengeUnavailable
		}
	}
	// Never trust a browser-supplied host/action: the caller derives hostname from
	// the site's configured public URL, and the action is specific to check-ins.
	if !*verdict.Success || len(verdict.Codes) != 0 || !strings.EqualFold(verdict.Hostname, hostname) ||
		verdict.Action != activityTurnstileAction || verdict.ChallengeTime.IsZero() ||
		verdict.ChallengeTime.After(now.Add(15*time.Second)) || !now.Before(verdict.ChallengeTime.Add(5*time.Minute)) {
		return errActivityChallengeInvalid
	}
	return nil
}
