package plugins

import (
	"encoding/json"

	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

// SetSuspended 合作域名真停解析/恢复：
//   - 默认 NS：child zone 全部记录 disabled（委派在上游不动），恢复启用。
//   - 自定义 NS：suspend 时把上游委派切回 feok 默认 NS 并停 child zone
//     （本地 Nameservers 字段保留原自定义列表）；恢复时切回原列表。
func SetSuspended(db *gorm.DB, cfg *config.Config, pdns *powerdns.Client, domain *models.Domain, suspended bool) error {
	if !External(domain.RootDomain) {
		return nil
	}
	defaultNS := cfg.DNS.DefaultNameservers()
	if domain.UseDefaultNameservers {
		if err := pdns.EnsureZone(domain.FullDomain, defaultNS); err != nil {
			return err
		}
		return pdns.SetChildZoneSuspended(domain.FullDomain, suspended)
	}
	if suspended {
		if err := pdns.EnsureZone(domain.FullDomain, defaultNS); err != nil {
			return err
		}
		if err := pdns.SetChildZoneSuspended(domain.FullDomain, true); err != nil {
			return err
		}
		return UpdateNameservers(db, cfg, domain, defaultNS)
	}
	var custom []string
	if err := json.Unmarshal([]byte(domain.Nameservers), &custom); err != nil || len(custom) == 0 {
		custom = defaultNS
	}
	if err := UpdateNameservers(db, cfg, domain, custom); err != nil {
		return err
	}
	return pdns.SetChildZoneSuspended(domain.FullDomain, false)
}
