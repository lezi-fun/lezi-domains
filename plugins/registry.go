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
	Enabled      bool
	BaseURL      string
	PartnerID    string
	EncryptedKey string `json:"-"`
	UpdatedAt    time.Time
}

func (Record) TableName() string { return "domain_plugins" }

type Plugin struct {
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
	ErrKey        = errors.New("新配置或更改接口地址、合作方 ID 时必须重新输入有效密钥")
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
		m, err = Parse([]byte(r.Manifest))
		if err != nil || m.ID != r.ID {
			return Plugin{}, errors.New("invalid stored manifest")
		}
	}
	p := Plugin{Manifest: m, Builtin: builtin, Roots: []string{}, Source: "none"}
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
	return strings.Join([]string{r.ID, r.BaseURL, r.PartnerID, ""}, "\n")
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
	return r.resolve(cfg)
}

func Install(db *gorm.DB, m Manifest) error {
	if _, ok := builtins[m.ID]; ok {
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
	if !CanEncrypt(cfg) {
		return ErrEncryption
	}
	base, err := endpoint(s.BaseURL)
	if err != nil {
		return err
	}
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		current, err := r.resolve(cfg)
		if err != nil {
			return err
		}
		s.PartnerID = strings.TrimSpace(s.PartnerID)
		if current.Manifest.Driver == ZerexaV1 && !partnerID.MatchString(s.PartnerID) || current.Manifest.Driver == NoxcV2 && s.PartnerID != "" {
			return ErrPartnerID
		}
		if s.APIKey == "" && current.Configured && base == current.BaseURL && s.PartnerID == current.PartnerID {
			// Keep the existing source, including a key supplied by the environment.
			return nil
		}
		if len(s.APIKey) == 0 || len(s.APIKey) > 4096 || strings.IndexFunc(s.APIKey, func(c rune) bool { return c < 33 || c > 126 }) >= 0 {
			return ErrKey
		}
		r.BaseURL, r.PartnerID = base, s.PartnerID
		r.EncryptedKey, err = crypto.Encrypt(r.scope()+s.APIKey, cfg.PluginEncryptionKey)
		if err != nil {
			return err
		}
		// First configuration never starts accepting orders implicitly.
		r.Enabled = current.Enabled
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
		var n int64
		if err := tx.Model(&models.RootDomain{}).Where("provider = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 || r.Enabled {
			return ErrInUse
		}
		return tx.Delete(r).Error
	})
}
