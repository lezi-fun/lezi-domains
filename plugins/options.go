package plugins

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"

	"gorm.io/gorm"
	"opendomain/internal/models"
)

// Options is the non-secret part of the admin configuration, never supplied
// by a manifest. Do not pass this object to public clients.
type Options struct {
	SecretID     string   `json:"secret_id,omitempty"`
	ClientID     string   `json:"client_id,omitempty"`
	AuthorizeURL string   `json:"authorize_url,omitempty"`
	TokenURL     string   `json:"token_url,omitempty"`
	UserInfoURL  string   `json:"userinfo_url,omitempty"`
	Scopes       string   `json:"scopes,omitempty"`
	ClientAuth   string   `json:"client_auth,omitempty"`
	ServerID     string   `json:"server_id,omitempty"`
	Nameservers  []string `json:"nameservers,omitempty"`
}

var (
	ErrSettings = errors.New("插件配置有误，请检查协议、接口地址和必填项")
	ErrNS       = errors.New("请填写 2 至 8 个不同的域名服务器主机名")
	ErrPinned   = errors.New("插件已有关联用户或根域名，只可轮换密钥，不能更换服务或卸载")
	scopeName   = regexp.MustCompile(`^[a-zA-Z0-9_.:/-]{1,80}$`)
	serverID    = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,127}$`)
)

func oauthURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || u.Scheme != "https" || u.User != nil || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(raw, "#\\% ") || u.Path == "" || strings.Contains(u.Path, "//") || u.String() != raw {
		return "", ErrSettings
	}
	origin, err := endpoint("https://" + u.Host)
	if err != nil {
		return "", err
	}
	return origin + u.Path, nil
}

func normalizeNS(list []string) ([]string, error) {
	if len(list) < 2 || len(list) > 8 {
		return nil, ErrNS
	}
	seen := map[string]bool{}
	var ns []string
	for _, raw := range list {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
		if !validHost(host) || net.ParseIP(host) != nil || strings.HasSuffix(host, ".localhost") || seen[host] {
			return nil, ErrNS
		}
		seen[host] = true
		ns = append(ns, host)
	}
	return ns, nil
}

// Normalize the approved fields for just this driver. The canonical encoding
// also binds encrypted credentials to the configured destination and tenant.
func (s *Settings) validate(m Manifest) (string, error) {
	if err := fixedSettings(s, m); err != nil {
		return "", err
	}
	kind := m.Kind()
	if m.Driver == DNSPodV3 {
		if !partnerID.MatchString(s.SecretID) {
			return "", ErrSettings
		}
	} else if s.SecretID != "" {
		return "", ErrSettings
	}
	var err error
	if kind == DNS || kind == Registrar {
		if s.BaseURL, err = endpoint(s.BaseURL); err != nil {
			return "", err
		}
	} else if s.BaseURL != "" {
		return "", ErrSettings
	}
	if kind != Registrar && s.PartnerID != "" {
		return "", ErrSettings
	}
	if kind != Login && (s.ClientSecret != "" || s.ClientID != "" || s.AuthorizeURL != "" || s.TokenURL != "" || s.UserInfoURL != "" || s.Scopes != "" || s.ClientAuth != "") {
		return "", ErrSettings
	}
	if kind != DNS && s.ServerID != "" {
		return "", ErrSettings
	}
	if kind != Nameservers && kind != DNS && s.Nameservers != nil {
		return "", ErrSettings
	}
	switch kind {
	case Registrar:
		return "", nil
	case Login:
		if s.APIKey != "" {
			return "", ErrSettings
		}
		s.APIKey = s.ClientSecret
		s.ClientID = strings.TrimSpace(s.ClientID)
		if !validText(s.ClientID, 256) || strings.ContainsAny(s.ClientID, " :") {
			return "", ErrSettings
		}
		for _, dest := range []*string{&s.AuthorizeURL, &s.TokenURL, &s.UserInfoURL} {
			if *dest, err = oauthURL(*dest); err != nil {
				return "", err
			}
		}
		if s.ClientAuth == "" {
			s.ClientAuth = "basic"
		}
		if s.ClientAuth != "basic" && s.ClientAuth != "post" {
			return "", ErrSettings
		}
		s.Scopes = strings.Join(strings.Fields(s.Scopes), " ")
		if s.Scopes == "" {
			s.Scopes = "openid profile email"
		}
		if len(s.Scopes) > 512 {
			return "", ErrSettings
		}
		for _, scope := range strings.Fields(s.Scopes) {
			if !scopeName.MatchString(scope) {
				return "", ErrSettings
			}
		}
	case Delegation: // fixed public API endpoints; no arbitrary HTTP requests
	case DNS, Nameservers:
		if kind == DNS {
			if s.ServerID == "" {
				s.ServerID = "localhost"
			}
			if !serverID.MatchString(s.ServerID) {
				return "", ErrSettings
			}
		} else if s.APIKey != "" {
			return "", ErrSettings
		}
		if s.Nameservers, err = normalizeNS(s.Nameservers); err != nil {
			return "", err
		}
	default:
		return "", ErrSettings
	}
	data, err := json.Marshal(s.Options)
	return string(data), err
}

func bindings(db *gorm.DB, id, kind string) (int64, error) {
	var count int64
	var q *gorm.DB
	switch kind {
	case Delegation:
		q = db.Model(&models.RootDomain{}).Where("parent_plugin_id = ?", id)
	case DNS:
		q = db.Model(&models.RootDomain{}).Where("dns_plugin_id = ?", id)
	case Login:
		// Identities live in oauth_identities; legacy accounts may only
		// carry the provider on the user row.
		var legacy int64
		if err := db.Unscoped().Model(&models.User{}).Where("provider = ?", id).Count(&legacy).Error; err != nil {
			return 0, err
		}
		q = db.Model(&models.OAuthIdentity{}).Where("provider = ?", id)
		if err := q.Count(&count).Error; err != nil {
			return 0, err
		}
		if legacy > count {
			return legacy, nil
		}
		return count, nil
	case Registrar:
		q = db.Model(&models.RootDomain{}).Where("provider = ?", id)
	case Nameservers:
		return 0, nil // Each delegation stores the selected NS snapshot.
	default:
		return 0, ErrSettings
	}
	err := q.Count(&count).Error
	return count, err
}
