package wasmplugin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
)

var transactionToken = regexp.MustCompile("^[A-Za-z0-9_.:-]{1,128}$")

func (p *Package) GuestCallbackEnabled() bool {
	return p != nil && p.backendType == BackendPayment && p.guestCallback
}

// VerifyPaymentCallback passes only the bounded body and the designated signature
// header to the pinned guest. No ledger, endpoint, secrets or arbitrary signer
// are present. A successful decision is only a hint to run the host-led query.
func (p *Package) VerifyPaymentCallback(ctx context.Context, body []byte, signature string, check func() bool) (string, error) {
	if !p.GuestCallbackEnabled() || ctx == nil || len(body) == 0 || len(body) > 8192 || len(signature) > 512 {
		return "", ErrRequest
	}
	b, e := json.Marshal(map[string]any{"action": "payment.callback", "input": map[string]string{"body_base64": base64.StdEncoding.EncodeToString(body), "signature": signature}, "config": map[string]any{}})
	if e != nil {
		return "", ErrRequest
	}
	result, e := executeGuest(ctx, p, b, "backend-notification", "payment.callback", "", func(_ context.Context, scope, act, method string, args json.RawMessage) (json.RawMessage, error) {
		if scope != "backend-notification" || act != "payment.callback" || method != "payment.verify_hmac" || string(args) != "{}" || check == nil || !check() {
			return nil, ErrRequest
		}
		return json.RawMessage(`{"verified":true}`), nil
	}, false, SecretValues{})
	if e != nil {
		return "", e
	}
	obj, ok := readJSON(result, maxResult)
	m, _ := obj.(map[string]any)
	txn, _ := m["transaction_id"].(string)
	if !ok || !only(m, "verified", "transaction_id") || m["verified"] != true || !transactionToken.MatchString(txn) {
		return "", ErrResult
	}
	return txn, nil
}
