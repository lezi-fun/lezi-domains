package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type activityTransportFunc func(*http.Request) (*http.Response, error)

func (f activityTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestActivityTurnstileProtocol(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	verdict := func(host, action string, date time.Time) string {
		return fmt.Sprintf(`{"success":true,"hostname":%q,"action":%q,"challenge_ts":%q}`, host, action, date.Format(time.RFC3339))
	}
	const host = "feok.example.test"
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		expected error
	}{
		{"fresh", 200, verdict("FEOK.EXAMPLE.TEST", activityTurnstileAction, now.Add(-time.Minute)), nil},
		{"other-action", 200, verdict(host, "signup", now), errActivityChallengeInvalid},
		{"different-host", 200, verdict("other.example.test", activityTurnstileAction, now), errActivityChallengeInvalid},
		{"subdomain-not-exact", 200, verdict("sub."+host, activityTurnstileAction, now), errActivityChallengeInvalid},
		{"expired-boundary", 200, verdict(host, activityTurnstileAction, now.Add(-5*time.Minute)), errActivityChallengeInvalid},
		{"far-future", 200, verdict(host, activityTurnstileAction, now.Add(time.Hour)), errActivityChallengeInvalid},
		{"replayed", 200, `{"success":false,"error-codes":["timeout-or-duplicate"]}`, errActivityChallengeInvalid},
		{"unconfigured-secret", 200, `{"success":false,"error-codes":["invalid-input-secret"]}`, errActivityChallengeUnavailable},
		{"internal", 200, `{"success":false,"error-codes":["internal-error"]}`, errActivityChallengeUnavailable},
		{"redirect", 307, "", errActivityChallengeUnavailable}, {"status", 503, "", errActivityChallengeUnavailable},
		{"not-json", 200, "no", errActivityChallengeUnavailable}, {"bad-json", 200, "{}{}", errActivityChallengeUnavailable},
		{"no-verdict", 200, "{}", errActivityChallengeUnavailable}, {"oversize", 200, strings.Repeat(" ", 17000), errActivityChallengeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: activityTransportFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != "POST" || req.URL.String() != activitySiteverifyURL || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
					t.Fatal("unexpected verification target or credentials")
				}
				if e := req.ParseForm(); e != nil || len(req.PostForm) != 2 || req.PostForm.Get("secret") != "s&=" || req.PostForm.Get("response") != "fixture+value" {
					t.Fatal("form encoding mismatch")
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body)), Request: req}, nil
			}), CheckRedirect: activitySiteverifyClient.CheckRedirect}
			if got := activityVerifyWithClient(context.Background(), client, "s&=", "fixture+value", host, now); !errors.Is(got, tc.expected) {
				t.Errorf("expected %v; got %v", tc.expected, got)
			}
		})
	}
	wasCalled := false
	offline := &http.Client{Transport: activityTransportFunc(func(r *http.Request) (*http.Response, error) { wasCalled = true; return nil, context.DeadlineExceeded })}
	for _, in := range [][3]string{{"", "x", host}, {"s", "", "host.test"}, {"s", strings.Repeat("x", 2049), host}, {"s", "x", "https://not-a-hostname"}, {"s", "x", "*.host.test"}} {
		if e := activityVerifyWithClient(context.Background(), offline, in[0], in[1], in[2], now); e == nil || wasCalled {
			t.Fatal("invalid local configuration or input should not send a request")
		}
	}
	if e := activityVerifyWithClient(context.Background(), offline, "s", "x", host, now); !wasCalled || !errors.Is(e, errActivityChallengeUnavailable) {
		t.Errorf("timeout: %v", e)
	}
}
