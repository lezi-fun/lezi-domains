// Package paymentwire contains the host-controlled Lezi-Payment/1 HTTPS protocol.
// Provider-specific Stripe/ePay adapters are not implied by this wire protocol.
package paymentwire

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const Protocol = "Lezi-Payment/1"

var Err = errors.New("invalid payment protocol data")
var token = regexp.MustCompile("^[A-Za-z0-9_.:-]{1,128}$")

func Token(s string) bool { return token.MatchString(s) }

type Message struct {
	Protocol    string `json:"protocol"`
	Merchant    string `json:"merchant"`
	Order       string `json:"order"`
	Reference   string `json:"reference"`
	Amount      int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
	Nonce       string `json:"nonce"`
	Status      string `json:"status,omitempty"`
	Transaction string `json:"transaction_id,omitempty"`
	Checkout    string `json:"checkout_url,omitempty"`
	Callback    string `json:"callback_url,omitempty"`
	Return      string `json:"return_url,omitempty"`
}
type Envelope struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func Decode(raw []byte, v any) error {
	if len(raw) == 0 || len(raw) > 16384 {
		return Err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return Err
	}
	return nil
}
func Nonce() (string, error) {
	var b [16]byte
	_, e := rand.Read(b[:])
	return hex.EncodeToString(b[:]), e
}
func mac(k, p, v string) []byte {
	h := hmac.New(sha256.New, []byte(k))
	io.WriteString(h, Protocol+"\n"+p+"\n"+v)
	return h.Sum(nil)
}
func Sign(k, p string, m Message) ([]byte, error) {
	b, e := json.Marshal(m)
	if e != nil {
		return nil, e
	}
	v := base64.RawURLEncoding.EncodeToString(b)
	return json.Marshal(Envelope{v, hex.EncodeToString(mac(k, p, v))})
}
func (e Envelope) Read(m *Message) error {
	b, err := base64.RawURLEncoding.Strict().DecodeString(e.Payload)
	if err != nil {
		return Err
	}
	return Decode(b, m)
}
func (e Envelope) Verify(k, p string) bool {
	b, err := hex.DecodeString(e.Signature)
	return len(k) >= 32 && err == nil && hmac.Equal(mac(k, p, e.Payload), b)
}
func Quote(energy float64, n, d int64) (int64, error) {
	if math.IsNaN(energy) || math.IsInf(energy, 0) || energy < 0.01 || energy > 99999999.99 || n < 1 || n > 1000000 || d < 1 || d > 1000000 {
		return 0, Err
	}
	hundred := int64(math.Round(energy * 100))
	if math.Abs(energy*100-float64(hundred)) > 0.00003 {
		return 0, Err
	}
	minor := (hundred*n + 50*d) / (100 * d)
	if minor < 1 || minor > 9999999999 {
		return 0, Err
	}
	return minor, nil
}
func CheckoutURL(s, endpoint string) bool {
	u, e := url.Parse(s)
	v, x := url.Parse(endpoint)
	return e == nil && x == nil && len(s) <= 2048 && u.Scheme == "https" && u.Host != "" && u.Host == v.Host && u.User == nil && u.Opaque == "" && u.Fragment == "" && !strings.ContainsAny(s, "\\\r\n") && strings.IndexFunc(s, unicode.IsControl) < 0
}
