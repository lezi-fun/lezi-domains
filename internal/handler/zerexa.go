package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/noxc"
	"opendomain/pkg/powerdns"
	"opendomain/pkg/zerexa"
)

// 合作方后缀：注册走合作方 API，NS 指向 feok 自有四 NS，
// DNS 记录继续在 feok PowerDNS 管理。
//   - zerexa: fj.kg/awa.bz/ccp.tw（注册带邮箱+NS，支持上游 delete）
//   - noxc:   meoy.top/v-1.top/noxc.uk/noxc.cc/nloc.im
//     （合作专用 API 注册后改 NS 委派；无 delete，删除靠停解析变通；
//     数量配额不限但积分照扣，可能 pending 审核）
func isPartnerRoot(rd *models.RootDomain) bool {
	return rd != nil && (rd.Provider == "zerexa" || rd.Provider == "noxc")
}

func isZerexaRoot(rd *models.RootDomain) bool {
	return rd != nil && rd.Provider == "zerexa"
}

func isNoxcRoot(rd *models.RootDomain) bool {
	return rd != nil && rd.Provider == "noxc"
}

func zerexaClient(cfg *config.Config) *zerexa.Client {
	return zerexa.New(cfg.Zerexa.BaseURL, cfg.Zerexa.PartnerID, cfg.Zerexa.APIKey)
}

func noxcClient(cfg *config.Config) *noxc.Client {
	return noxc.New(cfg.Noxc.BaseURL, cfg.Noxc.APIKey)
}

// partnerConfigured 对应合作方 key 是否已配置（未配置时下单直接 503，
// 避免用户付完款才发现上游没开通）。
func partnerConfigured(cfg *config.Config, rd *models.RootDomain) bool {
	switch {
	case isZerexaRoot(rd):
		return zerexaClient(cfg).Configured()
	case isNoxcRoot(rd):
		return noxcClient(cfg).Configured()
	}
	return true
}

// partnerCheckAvailable 上游可用性（本地无记录时才调用）。
// Noxc 的 NL 专售名对合作 API 不可注册，按不可用处理。
func partnerCheckAvailable(cfg *config.Config, rd *models.RootDomain, subdomain string) (bool, error) {
	switch {
	case isZerexaRoot(rd):
		return zerexaClient(cfg).CheckAvailable(context.Background(), subdomain, rd.Domain)
	case isNoxcRoot(rd):
		chk, err := noxcClient(cfg).Check(context.Background(), subdomain, rd.Domain)
		if err != nil {
			return false, err
		}
		return chk.Available && !chk.NLOnly, nil
	}
	return true, nil
}

// partnerOrderPrecheck 下单前上游预检：可用性之外，Noxc 还要查
// NL 专售与积分是否够，避免付完款才失败。返回 error 时不应建单。
func partnerOrderPrecheck(cfg *config.Config, rd *models.RootDomain, subdomain string) error {
	if !partnerConfigured(cfg, rd) {
		return fmt.Errorf("partner suffix not yet enabled")
	}
	if isNoxcRoot(rd) {
		chk, err := noxcClient(cfg).Check(context.Background(), subdomain, rd.Domain)
		if err != nil {
			return fmt.Errorf("upstream check failed")
		}
		if chk.NLOnly {
			return fmt.Errorf("this name is NL-only upstream and cannot be registered here")
		}
		if !chk.Available {
			return fmt.Errorf("Domain already registered")
		}
		if !chk.Enough {
			return fmt.Errorf("partner points insufficient, please try later")
		}
		return nil
	}
	up, err := partnerCheckAvailable(cfg, rd, subdomain)
	if err != nil {
		return fmt.Errorf("upstream check failed")
	}
	if !up {
		return fmt.Errorf("Domain already registered")
	}
	return nil
}

// partnerRegisterUpstream 支付成功后在上游注册（幂等）。
// 失败则整个支付事务回滚，回调重试可恢复；Noxc pending 审核
// 同样回滚等重试，rejected 需人工退款（订单备注由回调层落）。
func partnerRegisterUpstream(tx *gorm.DB, cfg *config.Config, order *models.Order, rd *models.RootDomain) error {
	if !isPartnerRoot(rd) {
		return nil
	}
	ns := cfg.DNS.DefaultNameservers()
	if isNoxcRoot(rd) {
		if err := noxcClient(cfg).Register(context.Background(), order.Subdomain, rd.Domain, ns); err != nil {
			return fmt.Errorf("noxc register %s: %w", order.FullDomain, err)
		}
		return nil
	}
	var user models.User
	if err := tx.First(&user, order.UserID).Error; err != nil {
		return fmt.Errorf("zerexa register: load user: %w", err)
	}
	if err := zerexaClient(cfg).Register(context.Background(), user.Email, order.Subdomain, rd.Domain, ns); err != nil {
		return fmt.Errorf("zerexa register %s: %w", order.FullDomain, err)
	}
	return nil
}

// ensureDomainZone 默认 NS 建 zone：合作后缀只建 child（委派在上游），
// 自有后缀建 child 并发布父区委派。
func ensureDomainZone(h interface {
	EnsureZone(string, []string) error
	EnsureDelegatedZone(string, string, []string) error
}, domain *models.Domain, ns []string) error {
	if isPartnerRoot(domain.RootDomain) {
		return h.EnsureZone(domain.FullDomain, ns)
	}
	return h.EnsureDelegatedZone(domain.FullDomain, domain.RootDomain.Domain, ns)
}

// partnerOwnerEmail 取域名所有者邮箱（Zerexa 接口以邮箱标识账户）。
func partnerOwnerEmail(db *gorm.DB, domain *models.Domain) (string, error) {
	var owner models.User
	if err := db.First(&owner, domain.UserID).Error; err != nil {
		return "", err
	}
	return owner.Email, nil
}

// partnerUpdateNameservers 改上游委派 NS。
func partnerUpdateNameservers(db *gorm.DB, cfg *config.Config, domain *models.Domain, nameservers []string) error {
	if isNoxcRoot(domain.RootDomain) {
		return noxcClient(cfg).UpdateNameservers(context.Background(), domain.FullDomain, nameservers)
	}
	email, err := partnerOwnerEmail(db, domain)
	if err != nil {
		return err
	}
	return zerexaClient(cfg).UpdateNameservers(context.Background(), email, domain.FullDomain, nameservers)
}

// partnerDeleteUpstream 删除上游域名释放名字。
// Noxc 合作 API 无 delete：变通为委派切回 feok 默认 NS（本地 child
// zone 随后删除即停解析），名字仍占在服务账号名下、不可再售，
// 失败只告警不阻塞本地删除。
func partnerDeleteUpstream(db *gorm.DB, cfg *config.Config, domain *models.Domain) error {
	if !isPartnerRoot(domain.RootDomain) {
		return nil
	}
	if isNoxcRoot(domain.RootDomain) {
		// 开放 API（普通 key）可真释放名字；专用 key 无 delete，
		// 回退委派切回默认 NS + 删 child zone 停解析变通。
		if err := noxcClient(cfg).Delete(context.Background(), domain.FullDomain); err == nil {
			return nil
		}
		if err := noxcClient(cfg).UpdateNameservers(context.Background(),
			domain.FullDomain, cfg.DNS.DefaultNameservers()); err != nil {
			fmt.Printf("Warning: noxc delete workaround (reset NS) failed for %s: %v\n", domain.FullDomain, err)
		}
		return nil
	}
	email, err := partnerOwnerEmail(db, domain)
	if err != nil {
		return fmt.Errorf("zerexa delete %s: load owner: %w", domain.FullDomain, err)
	}
	if err := zerexaClient(cfg).Delete(context.Background(), email, domain.FullDomain); err != nil {
		return fmt.Errorf("zerexa delete %s: %w", domain.FullDomain, err)
	}
	return nil
}

// partnerSetSuspended 合作域名真停解析/恢复：
//   - 默认 NS：child zone 全部记录 disabled（委派在上游不动），恢复启用。
//   - 自定义 NS：suspend 时把上游委派切回 feok 默认 NS 并停 child zone
//     （本地 Nameservers 字段保留原自定义列表）；恢复时切回原列表。
func partnerSetSuspended(db *gorm.DB, cfg *config.Config, pdns *powerdns.Client, domain *models.Domain, suspended bool) error {
	if !isPartnerRoot(domain.RootDomain) {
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
		return partnerUpdateNameservers(db, cfg, domain, defaultNS)
	}
	var custom []string
	if err := json.Unmarshal([]byte(domain.Nameservers), &custom); err != nil || len(custom) == 0 {
		custom = defaultNS
	}
	if err := partnerUpdateNameservers(db, cfg, domain, custom); err != nil {
		return err
	}
	return pdns.SetChildZoneSuspended(domain.FullDomain, false)
}

// isNoxcPendingOrRejected 支付回调落订单备注用。
func isNoxcPendingOrRejected(err error) (pending, rejected bool) {
	return errors.Is(err, noxc.ErrPending), errors.Is(err, noxc.ErrRejected)
}
