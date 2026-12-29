package paymentwire

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestPaymentQuoteAndTrustedCheckout(t *testing.T) {
	for _, x := range []struct {
		e       float64
		n, d, w int64
	}{{2, 25, 2, 25}, {1, 25, 2, 13}, {2.50, 100, 1, 250}, {0.01, 100, 1, 1}, {99999999.99, 100, 1, 9999999999}} {
		v, e := Quote(x.e, x.n, x.d)
		if e != nil || v != x.w {
			t.Fatal(x, v, e)
		}
	}
	if _, e := Quote(.001, 1, 1); e == nil {
		t.Fatal("fraction outside price precision")
	}
	ep := "https://api.example.net/v1/create"
	for _, s := range []string{"http://api.example.net/pay", "https://api.example.net@elsewhere.example/pay", "https://elsewhere.example/pay", "https://api.example.net:444/pay", "//api.example.net/pay", "https://api.example.net/\\bad", "https://api.example.net/pay#x"} {
		if CheckoutURL(s, ep) {
			t.Fatal(s)
		}
	}
	if !CheckoutURL("https://api.example.net/pay?k=test", ep) {
		t.Fatal("checkout rejected")
	}
}
func TestPaymentEnvelopePurpose(t *testing.T) {
	m := Message{Protocol: Protocol, Merchant: "merchant", Amount: 1}
	key := strings.Repeat("k", 32)
	b, _ := Sign(key, "verify.response", m)
	var e Envelope
	if !json.Valid(b) || Decode(b, &e) != nil || !e.Verify(key, "verify.response") || e.Verify(key, "callback") || e.Verify(strings.Repeat("z", 32), "verify.response") {
		t.Fatal("scope")
	}
	var r Message
	if e.Read(&r) != nil || r != m {
		t.Fatal("round trip")
	}
	if Decode(bytes.Repeat([]byte{'a'}, 16385), &e) == nil {
		t.Fatal("oversized")
	}
	b = append(b, []byte(" {}")...)
	if Decode(b, &e) == nil {
		t.Fatal("trailing data")
	}
}
