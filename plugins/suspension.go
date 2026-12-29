package plugins

import (
	"encoding/json"
	"gorm.io/gorm/clause"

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
	if pdns.HasChildClaim() {
		return db.Transaction(func(tx *gorm.DB) error {
			var current models.Domain
			if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("RootDomain").First(&current, domain.ID).Error; e != nil {
				return e
			}
			if current.UserID != domain.UserID || !current.RegisteredAt.Equal(domain.RegisteredAt) || current.RootDomain == nil || domain.RootDomain == nil || current.RootDomainID != domain.RootDomainID || current.FullDomain != domain.FullDomain || current.RootDomain.Provider != domain.RootDomain.Provider || current.RootDomain.DNSPluginID != domain.RootDomain.DNSPluginID || current.ReconciliationCode() != "" {
				return ErrBackendUnknown
			}
			// The request may come from a queued scanner or admin goroutine. An old
			// suspend must not win after a restore, release, or re-registration.
			if (suspended && current.Status != "suspended" && current.Status != "abuse") || (!suspended && current.Status != "active") {
				return ErrBackendUnknown
			}
			defaults := DefaultNS(cfg, current.RootDomain)
			pdns := pdns.WithContext(tx.Statement.Context)
			if current.UseDefaultNameservers {
				if e := ConfirmRegistrarDelegation(tx, cfg, &current, defaults); e != nil {
					return e
				}
				return pdns.SetChildZoneSuspended(current.FullDomain, suspended)
			}
			var custom []string
			if e := json.Unmarshal([]byte(current.Nameservers), &custom); e != nil {
				return ErrNS
			}
			if _, e := normalizeNS(custom); e != nil {
				return e
			}
			if e := pdns.PreflightClaim(current.FullDomain); e != nil {
				return e
			}
			if e := ConfirmRegistrarDelegation(tx, cfg, &current, custom); e != nil {
				if e = ConfirmRegistrarDelegation(tx, cfg, &current, defaults); e != nil {
					return e
				}
			}
			if suspended {
				if e := pdns.CreateClaimedZone(current.FullDomain, defaults, nil); e != nil {
					return e
				}
				if e := pdns.SetChildZoneSuspended(current.FullDomain, true); e != nil {
					return e
				}
				return UpdateNameservers(tx, cfg, &current, defaults)
			}
			if e := UpdateNameservers(tx, cfg, &current, custom); e != nil {
				return e
			}
			e := pdns.DeleteZone(current.FullDomain)
			if powerdns.IsNotFound(e) {
				return nil
			}
			return e
		})
	}
	if CloudParent(domain.RootDomain) {
		if suspended {
			return SetCloudNS(db, cfg, domain, nil)
		}
		ns := DefaultNS(cfg, domain.RootDomain)
		if !domain.UseDefaultNameservers {
			if err := json.Unmarshal([]byte(domain.Nameservers), &ns); err != nil || len(ns) == 0 {
				return ErrNS
			}
		}
		return SetCloudNS(db, cfg, domain, ns)
	}
	if !External(domain.RootDomain) {
		return nil
	}
	defaultNS := DefaultNS(cfg, domain.RootDomain)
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
