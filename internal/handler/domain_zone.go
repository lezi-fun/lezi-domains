package handler

import (
	"opendomain/internal/models"
	"opendomain/plugins"
)

// ensureDomainZone 默认 NS 建 zone：合作后缀只建 child（委派在上游），
// 自有后缀建 child 并发布父区委派。
func ensureDomainZone(h interface {
	EnsureZone(string, []string) error
	EnsureDelegatedZone(string, string, []string) error
}, domain *models.Domain, ns []string) error {
	if plugins.RemoteParent(domain.RootDomain) {
		return h.EnsureZone(domain.FullDomain, ns)
	}
	return h.EnsureDelegatedZone(domain.FullDomain, domain.RootDomain.Domain, ns)
}
