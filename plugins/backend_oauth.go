package plugins

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/mail"
	"net/url"
	"strings"
)

// Module gets the host operation and a non-identifying provider ID. Code,
// verifier, client secret, access token and upstream userinfo never enter it.
func (p Plugin) exchangeBackend(ctx context.Context, callback, code, verifier string) (Identity, error) {
	if code == "" || len(code) > 4096 || len(verifier) < 43 || len(verifier) > 128 {
		return Identity{}, ErrIdentity
	}
	pkg, e := LoadBackend(p.backendDB, p.Manifest.ID, p.Manifest.BackendDigest, p.Manifest.BackendKind())
	if e != nil {
		return Identity{}, ErrIdentity
	}
	var result Identity
	e = backendForward(ctx, pkg, "oauth.verify", map[string]string{"provider": p.Manifest.ID}, func(c context.Context, _ json.RawMessage) error {
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {callback}, "code_verifier": {verifier}}
		auth := ""
		if p.ClientAuth == "post" {
			form.Set("client_id", p.ClientID)
			form.Set("client_secret", p.apiKey)
		} else {
			auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(p.ClientID)+":"+url.QueryEscape(p.apiKey)))
		}
		b, e := responseBody(upstreamRequest(c, pkg.Manifest.Backend.Endpoints["token"], "POST", auth, "application/x-www-form-urlencoded", nil, []byte(form.Encode())))
		var tok struct {
			Access string `json:"access_token"`
			Type   string `json:"token_type"`
		}
		if e != nil || json.Unmarshal(b, &tok) != nil || !strings.EqualFold(tok.Type, "Bearer") || !validKey(tok.Access) {
			return ErrIdentity
		}
		b, e = responseBody(upstreamRequest(c, pkg.Manifest.Backend.Endpoints["userinfo"], "GET", "Bearer "+tok.Access, "application/json", nil, nil))
		if e != nil || json.Unmarshal(b, &result) != nil || !validText(result.Subject, 255) || len(result.Email) > 100 {
			return ErrIdentity
		}
		addr, e := mail.ParseAddress(result.Email)
		if e != nil || addr.Address != result.Email {
			return ErrIdentity
		}
		if !validText(result.Username, 40) {
			result.Username = "member"
		}
		// A newly trusted third-party connector cannot assert control over an
		// existing site's email account. First binding requires local proof.
		result.Verified = false
		result.Unverified = true
		return nil
	})
	if e != nil {
		return Identity{}, ErrIdentity
	}
	return result, nil
}
