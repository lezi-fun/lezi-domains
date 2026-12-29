package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
	"opendomain/plugins/wasmplugin"
	"slices"
)

// FreezeRegistrationDefaults updates only the registration's in-memory view.
// Checkout and all fulfillment paths persist the same NS that the registrar
// independently verifies, including all configured NS rather than an old list.
func FreezeRegistrationDefaults(cfg *config.Config, rd *models.RootDomain, snapshot string) error {
	if snapshot == "" {
		return nil
	}
	if !External(rd) || !rd.UseDefaultNameservers {
		return ErrBackendInput
	}
	ns, e := normalizeNS(DefaultNS(cfg, rd))
	if e != nil {
		return e
	}
	raw, _ := json.Marshal(ns)
	rd.Nameservers = string(raw)
	return nil
}

// New and restored typed registrations start pending; record synchronization
// cannot promote this marker, even if the registration has zero user records.
func RegistrarPending(snapshot string) *string {
	if snapshot == "" {
		return nil
	}
	v := models.DNSChildSyncPending
	return &v
}

// Do not derive ownership from the mutable account, package digest or NS list.
// RegisteredAt differentiates soft-deleted/reissued names that reuse a row ID.
// PostgreSQL timestamps have microsecond precision. Only use re-read rows.
func RegistrarChildMarker(db *gorm.DB, cfg *config.Config, domain *models.Domain) (string, error) {
	if domain == nil || domain.RootDomain == nil {
		return "", ErrDNSUnavailable
	}
	rd := domain.RootDomain
	if !External(rd) {
		return "", nil
	}
	p, e := Get(db, cfg, rd.Provider)
	if e != nil || p.Kind != Registrar {
		return "", ErrDNSUnavailable
	}
	if p.Manifest.Driver != wasmRegistrar {
		return "", nil
	}
	if domain.ID == 0 || domain.UserID == 0 || rd.ID == 0 || rd.ID != domain.RootDomainID || domain.RegisteredAt.IsZero() || !label.MatchString(domain.Subdomain) || !ValidZone(rd.Domain) || domain.FullDomain != domain.Subdomain+"."+rd.Domain {
		return "", ErrDNSUnavailable
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("registrar-child:1\n%s\n%d\n%d\n%d\n%s", rd.Provider, rd.ID, domain.ID, domain.RegisteredAt.UTC().UnixMicro(), domain.FullDomain)))
	return fmt.Sprintf("ldc-%x", sum[:16]), nil
}

func DNSForDomain(db *gorm.DB, cfg *config.Config, domain *models.Domain, local *powerdns.Client) (*powerdns.Client, error) {
	marker, e := RegistrarChildMarker(db, cfg, domain)
	if e != nil {
		return nil, e
	}
	dns, e := DNSForRoot(db, cfg, domain.RootDomain, local)
	if e != nil || marker == "" {
		return dns, e
	}
	return dns.WithChildClaim(domain.FullDomain, marker, DefaultNS(cfg, domain.RootDomain))
}

// A stale registration worker may run after an NS change. Do not repair or
// announce a child until a read-only upstream check agrees with this intent.
func ConfirmRegistrarDelegation(db *gorm.DB, cfg *config.Config, d *models.Domain, ns []string) error {
	drv, e := resolve(db, cfg, d.RootDomain, false)
	if e != nil {
		return e
	}
	adapter, ok := drv.(*backendRegistrar)
	if !ok {
		return ErrBackendInput
	}
	if adapter.pkg.Manifest.Backend.Protocol == wasmplugin.FreeDNSProtocol {
		return adapter.confirmFreeDNSDelegation(db, d, ns)
	}
	expected, ok := nsSet(ns)
	if !ok {
		return ErrNS
	}
	return backendForward(db.Statement.Context, adapter.pkg, "registrar.state", map[string]string{"domain": d.FullDomain}, func(ctx context.Context, args json.RawMessage) error {
		w, ok := adapter.wire(args)
		if !ok {
			return ErrBackendInput
		}
		s, e := adapter.state(ctx, d.FullDomain, w)
		if e != nil || s.State != "active" || s.Owner != ownerRef(adapter.plugin.Manifest.ID, d.UserID) || !slices.Equal(s.Nameservers, expected) {
			return ErrBackendUnknown
		}
		return nil
	})
}
