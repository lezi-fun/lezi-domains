package wasmplugin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestIsolatedPaymentCallback(t *testing.T) {
	// Fixture-only executed wasm returns a fixed transaction; not a distributable verifier.
	for _, v := range []struct {
		method    string
		calls     int
		keyOK, ok bool
	}{{"", 0, false, true}, {"payment.verify_hmac", 1, true, true}, {"payment.verify_hmac", 1, false, false}, {"upstream.forward", 1, true, false}, {"storage.get", 1, true, false}, {"payment.verify_hmac", 2, true, false}} {
		f := defaultFixture()
		f.calls = v.calls
		f.req = `{"method":"` + v.method + `","params":{}}`
		f.result = `{"verified":true,"transaction_id":"fixture-txn"}`
		p := &Package{backendType: BackendPayment, guestCallback: true, wasm: f.bytes()}
		n := 0
		txn, e := p.VerifyPaymentCallback(context.Background(), []byte("raw gateway payload"), "fixture-signature", func() bool { n++; return v.keyOK })
		if v.ok && (e != nil || txn != "fixture-txn") || !v.ok && e == nil {
			t.Errorf("%+v txn=%s err=%v", v, txn, e)
		}
		if v.calls == 0 && n != 0 {
			t.Fatal("unrequested credential operation")
		}
	}
	p := &Package{backendType: BackendPayment, guestCallback: true}
	if _, e := p.VerifyPaymentCallback(context.Background(), []byte(strings.Repeat("x", 8193)), "", nil); e == nil {
		t.Fatal("oversized callback")
	}
	for _, kind := range []string{BackendPayment, BackendOAuth} {
		var s BackendSpec
		json.Unmarshal([]byte(`{"callback_verification":"guest","endpoints":{"create":"https://api.example.net/new","verify":"https://api.example.net/lookup"}}`), &s)
		if s.Valid(kind) != (kind == BackendPayment) {
			t.Fatal(kind)
		}
	}
}
