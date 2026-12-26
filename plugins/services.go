package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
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
	Username string `json:"preferred_username"`
}

var ErrIdentity = errors.New("could not verify OAuth identity")

func (p Plugin) Exchange(ctx context.Context, callback, code, verifier string) (Identity, error) {
	cfg, err := p.OAuthConfig(callback)
	if err != nil {
		return Identity{}, err
	}
	client := &http.Client{Timeout: 12 * time.Second}
	secureClient(client)
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	token, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil || token.AccessToken == "" || !strings.EqualFold(token.Type(), "Bearer") {
		return Identity{}, ErrIdentity
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.UserInfoURL, nil)
	if err != nil {
		return Identity{}, ErrIdentity
	}
	token.SetAuthHeader(req)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Identity{}, ErrIdentity
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	var user Identity
	if err != nil || resp.StatusCode != 200 || len(data) > 65536 || json.Unmarshal(data, &user) != nil ||
		!user.Verified || !validText(user.Subject, 255) || len(user.Email) > 100 {
		return Identity{}, ErrIdentity
	}
	addr, err := mail.ParseAddress(user.Email)
	if err != nil || addr.Address != user.Email {
		return Identity{}, ErrIdentity
	}
	if !validText(user.Username, 40) {
		user.Username = strings.SplitN(user.Email, "@", 2)[0]
	}
	if !validText(user.Username, 40) {
		user.Username = "member"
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
