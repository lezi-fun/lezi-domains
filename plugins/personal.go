package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/config"
	"opendomain/pkg/crypto"
)

type UserConfig struct {
	UserID       uint   `gorm:"primaryKey;autoIncrement:false"`
	PluginID     string `gorm:"primaryKey"`
	Options      string
	EncryptedKey string `json:"-"`
	UpdatedAt    time.Time
}

func (UserConfig) TableName() string { return "user_plugin_configs" }

func personalKind(kind string) bool { return kind == Delegation || kind == Nameservers }

// Offering personal connections never requires or shares a site API key.
func AllowUsers(db *gorm.DB, cfg *config.Config, id string, allow bool) error {
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		p, err := r.resolve(cfg)
		if err != nil {
			return err
		}
		if !personalKind(p.Kind) {
			return ErrSettings
		}
		return tx.Model(r).Update("user_enabled", allow).Error
	})
}

func (r UserConfig) scope(m Manifest) string {
	return fmt.Sprintf("personal:%d:%s:%s\n%s\n", r.UserID, m.ID, m.Driver, r.Options)
}

func (r UserConfig) resolve(cfg *config.Config, m Manifest, allowed bool) (Plugin, error) {
	// Construct from the manifest alone, even if a site credential exists.
	p := Plugin{Kind: m.Kind(), Manifest: m, UserEnabled: allowed, Source: "none"}
	if r.PluginID == "" {
		return p, nil
	}
	if json.Unmarshal([]byte(r.Options), &p.Options) != nil {
		return Plugin{}, ErrSettings
	}
	check := Settings{Options: p.Options}
	if canonical, err := check.validate(m); err != nil || canonical != r.Options {
		return Plugin{}, ErrSettings
	}
	if p.Kind == Delegation {
		p.Source = "locked"
		if !CanEncrypt(cfg) {
			return p, nil
		}
		value, err := crypto.Decrypt(r.EncryptedKey, cfg.PluginEncryptionKey)
		if err != nil || !strings.HasPrefix(value, r.scope(m)) {
			return p, nil
		}
		p.apiKey = strings.TrimPrefix(value, r.scope(m))
		if !validKey(p.apiKey) {
			return p, nil
		}
	}
	p.Configured, p.Enabled, p.Source = true, allowed, "personal"
	return p, nil
}

func PersonalList(db *gorm.DB, cfg *config.Config, user uint) ([]Plugin, error) {
	var saved []UserConfig
	if err := db.Where("user_id = ?", user).Find(&saved).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]UserConfig)
	for _, r := range saved {
		byID[r.PluginID] = r
	}
	var rows []Record
	if err := db.Select("id", "manifest", "user_enabled", "icon_override").Where("user_enabled OR id IN (?)", db.Model(&UserConfig{}).Select("plugin_id").Where("user_id = ?", user)).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := []Plugin{}
	for _, r := range rows {
		m, err := Parse([]byte(r.Manifest))
		if err != nil || m.ID != r.ID || !personalKind(m.Kind()) {
			continue
		}
		p, err := byID[r.ID].resolve(cfg, m, r.UserEnabled)
		if err != nil {
			return nil, err
		}
		p.IconOverride = r.IconOverride
		out = append(out, p)
	}
	return out, nil
}

func SavePersonal(db *gorm.DB, cfg *config.Config, user uint, id string, s Settings) error {
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		m, err := Parse([]byte(r.Manifest))
		if err != nil || m.ID != id || !r.UserEnabled || !personalKind(m.Kind()) {
			return ErrMissing
		}
		opts, err := s.validate(m)
		if err != nil {
			return err
		}
		row := UserConfig{UserID: user, PluginID: id, Options: opts}
		if m.Kind() == Delegation {
			if !CanEncrypt(cfg) {
				return ErrEncryption
			}
			if s.APIKey == "" {
				var old UserConfig
				err = tx.Where("user_id = ? AND plugin_id = ?", user, id).Take(&old).Error
				if err != nil || opts != old.Options {
					return ErrKey
				}
				if p, err := old.resolve(cfg, m, true); err != nil || !p.Configured {
					return ErrKey
				}
				return nil
			}
			if !validKey(s.APIKey) {
				return ErrKey
			}
			row.EncryptedKey, err = crypto.Encrypt(row.scope(m)+s.APIKey, cfg.PluginEncryptionKey)
			if err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
	})
}

func PersonalNS(db *gorm.DB, cfg *config.Config, user uint, id, domain string) ([]string, error) {
	var row UserConfig
	err := db.Where("user_id = ? AND plugin_id = ?", user, id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, err
	}
	var parent Record
	if err := db.Select("id", "manifest", "user_enabled").Where("id = ? AND user_enabled", id).Take(&parent).Error; err != nil {
		return nil, ErrMissing
	}
	m, err := Parse([]byte(parent.Manifest))
	if err != nil || m.ID != id || !personalKind(m.Kind()) {
		return nil, ErrMissing
	}
	p, err := row.resolve(cfg, m, true)
	if err != nil || !p.Enabled {
		return nil, ErrMissing
	}
	return p.ZoneNS(db.Statement.Context, domain)
}
