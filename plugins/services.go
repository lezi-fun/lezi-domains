package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"sort"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

func secureClient(client *http.Client) {
	client.Transport = publicTransport
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
}

func (p Plugin) OAuthConfig(callback string) (*oauth2.Config, error) {
	if !p.Enabled || p.Kind != Login {
		return nil, ErrDisabled
	}
	style := oauth2.AuthStyleInHeader
	if p.ClientAuth == "post" {
		style = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{ClientID: p.ClientID, ClientSecret: p.apiKey, RedirectURL: callback, Scopes: strings.Fields(p.Scopes),
		Endpoint: oauth2.Endpoint{AuthURL: p.AuthorizeURL, TokenURL: p.TokenURL, AuthStyle: style}}, nil
}

type Identity struct {
	Subject  string `json:"sub"`
	Email    string `json:"email"`
	Verified bool   `json:"email_verified"`
	// Unverified is set only when the provider explicitly reports
	// email_verified=false and the plugin is allowed to continue into a
	// local email-code challenge (Noxc). Verified stays false then.
	Unverified bool   `json:"-"`
	Username   string `json:"preferred_username"`
}

var ErrIdentity = errors.New("could not verify OAuth identity")

// Provider responses in the wild deviate from RFC 6749 / OIDC: Noxc wraps
// payloads in a {success, ...} envelope, may use numeric ids, and may report
// email_verified=false. Parse tolerantly. Only the Noxc login plugin may
// continue with an explicitly unverified email, and then only into a local
// email-code challenge on first login; other providers still reject it.
// Only field names (never values) are logged on failure so a rejected login
// stays diagnosable.
func identityKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func decodeObject(data []byte) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// unwrapObject returns the first object (root, then data/user envelopes)
// that carries any of the wanted fields.
func unwrapObject(root map[string]any, wanted ...string) map[string]any {
	candidates := []map[string]any{root}
	for _, key := range []string{"data", "user", "result"} {
		if child, ok := root[key].(map[string]any); ok {
			candidates = append(candidates, child)
			for _, nested := range []string{"user", "data"} {
				if grandchild, ok := child[nested].(map[string]any); ok {
					candidates = append(candidates, grandchild)
				}
			}
		}
	}
	for _, c := range candidates {
		for _, w := range wanted {
			if _, ok := c[w]; ok {
				return c
			}
		}
	}
	return root
}

func fieldText(m map[string]any, names ...string) string {
	for _, name := range names {
		switch v := m[name].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		case json.Number:
			return v.String()
		}
	}
	return ""
}

// fieldVerified reports (value, present). email_verified_at counts as true.
func fieldVerified(m map[string]any) (bool, bool) {
	for _, name := range []string{"email_verified", "emailVerified", "verified"} {
		switch v := m[name].(type) {
		case bool:
			return v, true
		case string:
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "true", "1", "yes":
				return true, true
			case "false", "0", "no", "":
				return false, true
			}
		case json.Number:
			return v.String() != "0", true
		}
	}
	if fieldText(m, "email_verified_at", "emailVerifiedAt") != "" {
		return true, true
	}
	return false, false
}

// identityDiag describes why an identity was rejected without logging any
// sensitive values: only the email_verified boolean/type, lengths, and
// whether the email parses. Never log the email or subject themselves.
func identityDiag(m map[string]any, user Identity, verified, present bool) string {
	verifiedType := "absent"
	for _, name := range []string{"email_verified", "emailVerified", "verified"} {
		if v, ok := m[name]; ok {
			verifiedType = fmt.Sprintf("%T", v)
			break
		}
	}
	addr, err := mail.ParseAddress(user.Email)
	return fmt.Sprintf("fields=%v email_verified_present=%v email_verified=%v email_verified_type=%s email_len=%d email_parse_ok=%v email_parse_match=%v subject_len=%d subject_valid=%v",
		identityKeys(m), present, verified, verifiedType, len(user.Email),
		err == nil, err == nil && addr.Address == user.Email,
		len(user.Subject), validText(user.Subject, 255))
}

func parseIdentity(data []byte, allowUnverified bool) (Identity, string, bool) {
	root, ok := decodeObject(data)
	if !ok {
		return Identity{}, "userinfo not a JSON object", false
	}
	m := unwrapObject(root, "sub", "id", "user_id", "uid", "email")
	user := Identity{
		Subject:  fieldText(m, "sub", "id", "user_id", "userId", "uid"),
		Email:    fieldText(m, "email", "mail"),
		Username: fieldText(m, "preferred_username", "username", "name", "login", "nickname"),
	}
	verified, present := fieldVerified(m)
	// An admin-configured provider that omits the flag entirely is trusted
	// for the email it asserts. An explicit false is only carried through
	// for Noxc, marked Unverified so the handler can require a local email
	// code before the identity is first bound to an account.
	user.Verified = !present || verified
	user.Unverified = present && !verified && allowUnverified
	if (!user.Verified && !user.Unverified) || !validText(user.Subject, 255) || len(user.Email) > 100 {
		return Identity{}, identityDiag(m, user, verified, present), false
	}
	addr, err := mail.ParseAddress(user.Email)
	if err != nil || addr.Address != user.Email {
		return Identity{}, identityDiag(m, user, verified, present), false
	}
	if !validText(user.Username, 40) {
		user.Username = strings.SplitN(user.Email, "@", 2)[0]
	}
	if !validText(user.Username, 40) {
		user.Username = "member"
	}
	return user, "", true
}

func parseAccessToken(data []byte) (string, []string, bool) {
	if root, ok := decodeObject(data); ok {
		m := unwrapObject(root, "access_token", "accessToken")
		tokenType := fieldText(m, "token_type", "tokenType")
		token := fieldText(m, "access_token", "accessToken")
		if token == "" || (tokenType != "" && !strings.EqualFold(tokenType, "Bearer")) {
			return "", identityKeys(m), false
		}
		return token, nil, true
	}
	form, err := url.ParseQuery(string(data))
	if err != nil || form.Get("access_token") == "" ||
		(form.Get("token_type") != "" && !strings.EqualFold(form.Get("token_type"), "Bearer")) {
		return "", nil, false
	}
	return form.Get("access_token"), nil, true
}

func (p Plugin) Exchange(ctx context.Context, callback, code, verifier string) (Identity, error) {
	if _, err := p.OAuthConfig(callback); err != nil {
		return Identity{}, err
	}
	if p.Manifest.Driver == wasmOAuth {
		return p.exchangeBackend(ctx, callback, code, verifier)
	}
	client := &http.Client{Timeout: 12 * time.Second}
	secureClient(client)

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {callback},
		"code_verifier": {verifier},
	}
	if p.ClientAuth == "post" {
		form.Set("client_id", p.ClientID)
		form.Set("client_secret", p.apiKey)
	}
	tokenReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Identity{}, ErrIdentity
	}
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("Accept", "application/json")
	if p.ClientAuth != "post" {
		tokenReq.SetBasicAuth(p.ClientID, p.apiKey)
	}
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		log.Printf("oauth plugin %s: token request failed: %v", p.Manifest.ID, err)
		return Identity{}, ErrIdentity
	}
	tokenData, err := io.ReadAll(io.LimitReader(tokenResp.Body, 65537))
	tokenResp.Body.Close()
	if err != nil || tokenResp.StatusCode < 200 || tokenResp.StatusCode > 299 || len(tokenData) > 65536 {
		log.Printf("oauth plugin %s: token endpoint status %d", p.Manifest.ID, tokenResp.StatusCode)
		return Identity{}, ErrIdentity
	}
	accessToken, keys, ok := parseAccessToken(tokenData)
	if !ok {
		log.Printf("oauth plugin %s: token response rejected, fields %v", p.Manifest.ID, keys)
		return Identity{}, ErrIdentity
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.UserInfoURL, nil)
	if err != nil {
		return Identity{}, ErrIdentity
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("oauth plugin %s: userinfo request failed: %v", p.Manifest.ID, err)
		return Identity{}, ErrIdentity
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || resp.StatusCode != 200 || len(data) > 65536 {
		log.Printf("oauth plugin %s: userinfo status %d", p.Manifest.ID, resp.StatusCode)
		return Identity{}, ErrIdentity
	}
	user, diag, ok := parseIdentity(data, p.Manifest.ID == "noxc-login")
	if !ok {
		log.Printf("oauth plugin %s: identity rejected, %s", p.Manifest.ID, diag)
		return Identity{}, ErrIdentity
	}
	return user, nil
}

// DefaultNS uses the immutable root snapshot for hosted plugins. Legacy roots
// continue to follow the deployment's current DEFAULT_NS* values.
func DefaultNS(cfg *config.Config, root *models.RootDomain) []string {
	if root == nil || root.DNSPluginID == "" {
		return cfg.DNS.DefaultNameservers()
	}
	var names []string
	if json.Unmarshal([]byte(root.Nameservers), &names) != nil {
		return nil
	}
	return names
}

var ErrDNSUnavailable = errors.New("DNS provider unavailable")

// DNSSECSupported is the host's actual implemented capability, not a
// promise based on a plugin name or an upstream's ability to accept NS.
// Remote parent adapters have no DS publishing/removal contract today.
func DNSSECSupported(db *gorm.DB, cfg *config.Config, root *models.RootDomain) bool {
	if root == nil || RemoteParent(root) || !root.UseDefaultNameservers {
		return false
	}
	if root.DNSPluginID == "" {
		return true
	}
	p, err := Get(db, cfg, root.DNSPluginID)
	// Paused configured PowerDNS bindings still serve existing zones; pausing
	// does not revoke the already installed provider's signing capability.
	return err == nil && p.Configured && p.Kind == DNS && p.Manifest.Driver == PowerDNSV1 &&
		p.Manifest.DNSSEC && len(DefaultNS(cfg, root)) > 0
}

// DNSForRoot never falls back to the local server for an explicit binding.
// Pausing a server closes new bindings but does not strand existing zones.
func DNSForRoot(db *gorm.DB, cfg *config.Config, root *models.RootDomain, local *powerdns.Client) (*powerdns.Client, error) {
	if root == nil {
		return nil, ErrDNSUnavailable
	}
	if root.DNSPluginID == "" {
		return local, nil
	}
	p, err := Get(db, cfg, root.DNSPluginID)
	if err != nil || p.Kind != DNS || !p.Configured || len(DefaultNS(cfg, root)) == 0 {
		return nil, ErrDNSUnavailable
	}
	return p.DNSClient()
}

func (p Plugin) DNSClient() (*powerdns.Client, error) {
	if p.Kind != DNS || !p.Configured {
		return nil, ErrDNSUnavailable
	}
	client := powerdns.NewClient(p.BaseURL, p.apiKey)
	client.ServerID = p.ServerID
	secureClient(client.HTTPClient)
	return client, nil
}

func ValidZone(name string) bool {
	return validHost(name) && len(name) <= 100 && net.ParseIP(name) == nil
}
