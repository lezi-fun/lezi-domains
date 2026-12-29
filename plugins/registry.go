package plugins

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/crypto"
	"opendomain/pkg/noxc"
	"opendomain/pkg/zerexa"
)

// Record is never serialized into the admin API. Empty overrides mean
// "use the existing environment configuration" for bundled providers.
type Record struct {
	ID           string `gorm:"primaryKey"`
	Manifest     string
	IconOverride string
	Options      string
	UserEnabled  bool
	Enabled      bool
	BaseURL      string
	PartnerID    string
	EncryptedKey string `json:"-"`
	UpdatedAt    time.Time
}

func (Record) TableName() string { return "domain_plugins" }

type Plugin struct {
	backendDB    *gorm.DB
	IconOverride string `json:"icon_override,omitempty"`
	Kind         string `json:"kind"`
	Options
	UserEnabled bool  `json:"user_enabled"`
	Revision    int64 `json:"-"`

	Manifest   Manifest `json:"manifest"`
	Builtin    bool     `json:"builtin"`
	Enabled    bool     `json:"enabled"`
	Configured bool     `json:"configured"`
	Source     string   `json:"source"`
	BaseURL    string   `json:"base_url"`
	PartnerID  string   `json:"partner_id,omitempty"`
	Roots      []string `json:"roots"`
	apiKey     string
}

type Settings struct {
	Options
	ClientSecret string `json:"client_secret"`

	BaseURL   string `json:"base_url"`
	PartnerID string `json:"partner_id"`
	APIKey    string `json:"api_key"`
}

var (
	ErrMissing    = errors.New("插件不存在")
	ErrDuplicate  = errors.New("该插件 ID 已安装，请为新插件使用独立 ID")
	ErrDisabled   = errors.New("partner suffix not yet enabled")
	ErrInUse      = errors.New("请先暂停插件并移除关联根域名")
	ErrBuiltin    = errors.New("内置插件不能卸载")
	ErrEncryption = errors.New("请先在服务端设置 PLUGIN_ENCRYPTION_KEY")
	ErrEndpoint   = errors.New("请输入公网 HTTPS 站点地址，不含路径、端口、查询参数或登录信息")
	ErrPartnerID  = errors.New("请检查合作方 ID")
	ErrKey        = errors.New("首次配置或更改服务参数时必须重新输入有效密钥")
	ErrRestore    = errors.New("仅支持将内置插件还原为环境变量配置，关联根域名时请先配置环境变量")
	ErrSuffix     = errors.New("插件未启用，或当前后缀不在插件声明范围内")
	partnerID     = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
)

func CanEncrypt(cfg *config.Config) bool {
	return len(strings.TrimSpace(cfg.PluginEncryptionKey)) >= 32
}

func endpoint(s string) (string, error) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Host != u.Hostname() || s != "https://"+u.Host || !validHost(strings.ToLower(u.Host)) || net.ParseIP(u.Host) != nil || strings.HasSuffix(strings.ToLower(u.Host), ".localhost") {
		return "", ErrEndpoint
	}
	return "https://" + strings.ToLower(u.Host), nil
}

func (r Record) resolve(cfg *config.Config) (Plugin, error) {
	m, builtin := builtins[r.ID]
	if !builtin {
		var err error
		m, err = parseStoredManifest([]byte(r.Manifest))
		if err != nil || m.ID != r.ID {
			return Plugin{}, errors.New("invalid stored manifest")
		}
	}
	p := Plugin{IconOverride: r.IconOverride, UserEnabled: r.UserEnabled, Kind: m.Kind(), Revision: r.UpdatedAt.UnixNano(), Manifest: m, Builtin: builtin, Roots: []string{}, Source: "none"}
	if r.Options != "" {
		if err := json.Unmarshal([]byte(r.Options), &p.Options); err != nil {
			return Plugin{}, ErrSettings
		}
		check := Settings{Options: p.Options, BaseURL: r.BaseURL}
		if normalized, err := check.validate(p.Manifest); err != nil || normalized != r.Options || check.BaseURL != r.BaseURL {
			return Plugin{}, ErrSettings
		}
		if p.Kind == Nameservers {
			p.Source = "database"
			p.Configured = true
			p.Enabled = r.Enabled
			return p, nil
		}
	} else if p.Kind != Registrar {
		return p, nil
	}
	if r.EncryptedKey != "" {
		p.BaseURL = r.BaseURL
		p.PartnerID = r.PartnerID
		p.Source = "locked"
		if CanEncrypt(cfg) {
			plain, err := crypto.Decrypt(r.EncryptedKey, cfg.PluginEncryptionKey)
			// A copied ciphertext must not send credentials to a different host or tenant.
			if err == nil && strings.HasPrefix(plain, r.scope()) {
				p.apiKey = strings.TrimPrefix(plain, r.scope())
				p.Source = "database"
			}
		}
	} else {
		switch r.ID {
		case "zerexa":
			c := zerexa.New(cfg.Zerexa.BaseURL, cfg.Zerexa.PartnerID, cfg.Zerexa.APIKey)
			p.BaseURL, p.PartnerID, p.apiKey = c.BaseURL, c.PartnerID, c.APIKey
		case "noxc":
			c := noxc.New(cfg.Noxc.BaseURL, cfg.Noxc.APIKey)
			p.BaseURL, p.apiKey = c.BaseURL, c.APIKey
		}
		if p.apiKey != "" {
			p.Source = "environment"
		}
	}
	p.Configured = strings.TrimSpace(p.apiKey) != ""
	p.Enabled = r.Enabled && p.Configured
	return p, nil
}

func (r Record) scope() string {
	prefix := strings.Join([]string{r.ID, r.BaseURL, r.PartnerID, ""}, "\n")
	if r.Options != "" || strings.Contains(r.Manifest, `"backend_digest":`) {
		prefix += r.Manifest + "\n" + r.Options + "\n"
	}
	return prefix
}

func All(db *gorm.DB, cfg *config.Config) ([]Plugin, error) {
	var rows []Record
	if err := db.Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Plugin, 0, len(rows))
	for _, r := range rows {
		p, err := r.resolve(cfg)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func Get(db *gorm.DB, cfg *config.Config, id string) (Plugin, error) {
	var r Record
	if err := db.Where("id = ?", id).Take(&r).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Plugin{}, ErrMissing
		}
		return Plugin{}, err
	}
	p, err := r.resolve(cfg)
	p.backendDB = db
	return p, err
}

func Install(db *gorm.DB, m Manifest) error {
	if _, ok := builtins[m.ID]; ok || m.BackendKind() != "" {
		return ErrDuplicate
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&Record{ID: m.ID, Manifest: string(data)})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrDuplicate
	}
	return nil
}

// Serialize configuration, activation and uninstall with new root bindings.
func edit(db *gorm.DB, id string, fn func(*gorm.DB, *Record) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var r Record
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&r).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		return fn(tx, &r)
	})
}

func SetEnabled(db *gorm.DB, cfg *config.Config, id string, enabled bool) error {
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		p, err := r.resolve(cfg)
		if err != nil {
			return err
		}
		if enabled && !p.Configured {
			return ErrDisabled
		}
		return tx.Model(r).Update("enabled", enabled).Error
	})
}

func Configure(db *gorm.DB, cfg *config.Config, id string, s Settings) error {
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		current, err := r.resolve(cfg)
		if err != nil {
			return err
		}
		opts, err := s.validate(current.Manifest)
		if err != nil {
			return err
		}
		if current.Kind == Nameservers {
			r.Options = opts
			r.Enabled = current.Enabled
			return tx.Save(r).Error
		}
		if !CanEncrypt(cfg) {
			return ErrEncryption
		}
		if current.Kind == DNS || current.Kind == Login || current.Kind == Delegation {
			if r.Options != "" && (opts != r.Options || s.BaseURL != r.BaseURL) {
				n, err := bindings(tx, id, current.Kind)
				if err != nil {
					return err
				}
				if n > 0 {
					return ErrPinned
				}
				r.Enabled = false
			}
		}
		s.PartnerID = strings.TrimSpace(s.PartnerID)
		if current.Manifest.Driver == ZerexaV1 && !partnerID.MatchString(s.PartnerID) || current.Manifest.Driver == NoxcV2 && s.PartnerID != "" {
			return ErrPartnerID
		}
		if s.APIKey == "" && current.Configured && s.BaseURL == current.BaseURL && s.PartnerID == current.PartnerID && r.Options == opts {
			// Keep the existing source, including a key supplied by the environment.
			return nil
		}
		if !validKey(s.APIKey) {
			return ErrKey
		}
		r.BaseURL, r.PartnerID, r.Options = s.BaseURL, s.PartnerID, opts
		r.EncryptedKey, err = crypto.Encrypt(r.scope()+s.APIKey, cfg.PluginEncryptionKey)
		if err != nil {
			return err
		}
		// First configuration never starts accepting orders implicitly.
		r.Enabled = r.Enabled && current.Enabled
		return tx.Save(r).Error
	})
}

func Restore(db *gorm.DB, cfg *config.Config, id string) error {
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		if _, ok := builtins[id]; !ok {
			return ErrRestore
		}
		r.BaseURL, r.PartnerID, r.EncryptedKey = "", "", ""
		p, err := r.resolve(cfg)
		if err != nil {
			return err
		}
		if !p.Configured {
			var n int64
			if err := tx.Model(&models.RootDomain{}).Where("provider = ?", id).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return ErrRestore
			}
			r.Enabled = false
		}
		return tx.Save(r).Error
	})
}

func Uninstall(db *gorm.DB, id string) error {
	if _, ok := builtins[id]; ok {
		return ErrBuiltin
	}
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		manifest, err := parseStoredManifest([]byte(r.Manifest))
		if err != nil {
			return err
		}
		if manifest.Backend != nil {
			return ErrBuiltin
		}
		n, err := bindings(tx, id, manifest.Kind())
		if err != nil {
			return err
		}
		if n > 0 && manifest.Kind() != Registrar {
			return ErrPinned
		}
		if n > 0 || r.Enabled || r.UserEnabled {
			return ErrInUse
		}
		return tx.Delete(r).Error
	})
}

func validKey(key string) bool {
	return len(key) > 0 && len(key) <= 4096 && strings.IndexFunc(key, func(c rune) bool { return c < 33 || c > 126 }) < 0
}
