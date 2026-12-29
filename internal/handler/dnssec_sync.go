package handler

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/models"
	"opendomain/pkg/logger"
	"opendomain/pkg/powerdns"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

// A partial match can already validate but a newly published key may still
// be missing. Never discard an extra rollover DS just because it is extra.
func dsCoverage(keys []powerdns.CryptoKey, published []powerdns.Record) (matched, missing bool) {
	canonical := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	existing := map[string]bool{}
	for _, r := range published {
		if !r.Disabled {
			existing[canonical(r.Content)] = true
		}
	}
	for _, k := range keys {
		if !k.Active || !k.Published {
			continue
		}
		for _, ds := range k.DS {
			if key := canonical(ds); key != "" {
				if existing[key] {
					matched = true
				} else {
					missing = true
				}
			}
		}
	}
	return
}

// Serialize DS maintenance with enable, disable, NS changes and domain reuse.
// Re-read the registration and its DNS provider under the same row locks.
func (h *DomainHandler) withDNSSECUpdate(ctx context.Context, before *models.Domain, enabling bool, update func(*models.Domain, *powerdns.Client) error) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var d models.Domain
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&d, before.ID).Error; err != nil {
			return err
		}
		if d.UserID != before.UserID || d.FullDomain != before.FullDomain || d.RootDomainID != before.RootDomainID ||
			!d.RegisteredAt.Equal(before.RegisteredAt) || d.UseDefaultNameservers != before.UseDefaultNameservers || d.Status != before.Status {
			return gorm.ErrRecordNotFound
		}
		var root models.RootDomain
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&root, d.RootDomainID).Error; err != nil {
			return err
		}
		d.RootDomain = &root
		if enabling && (!canAutoPublishDS(&d) || !plugins.DNSSECSupported(tx, h.cfg, &root)) {
			return errDNSSECUnsupported
		}
		client, err := plugins.DNSForDomain(tx, h.cfg, &d, h.pdns)
		if err != nil {
			return err
		}
		return update(&d, client.WithContext(ctx))
	})
}

var errDNSSECUnsupported = errors.New("DNSSEC is not supported for this domain")

func canAutoPublishDS(d *models.Domain) bool {
	root := d.RootDomain
	return root != nil && root.IsActive && !plugins.RemoteParent(root) && d.Status == "active" && d.UseDefaultNameservers &&
		d.FullDomain == d.Subdomain+"."+root.Domain && d.ExpiresAt.After(timeutil.Now()) && d.ReconciliationCode() == ""
}

// Only repair a signed child whose *live* parent delegation still leads to
// this service. This path never creates a zone, enables signing or changes NS.
func (h *DomainHandler) reconcileDS(ctx context.Context, candidate *models.Domain, binding string) error {
	return h.withDNSSECUpdate(ctx, candidate, false, func(d *models.Domain, pdns *powerdns.Client) error {
		if !canAutoPublishDS(d) || d.RootDomain.DNSPluginID != binding {
			return nil
		}
		child, parent := d.FullDomain, d.RootDomain.Domain
		zone, err := pdns.GetZoneInfo(child)
		if err != nil || !zone.DNSsec {
			return err
		}
		keys, err := pdns.GetCryptoKeys(child)
		if err != nil {
			return err
		}
		records, err := pdns.GetRRset(parent, child, "DS")
		if err != nil {
			return err
		}
		if _, missing := dsCoverage(keys, records); !missing {
			return nil
		}
		delegation, err := pdns.GetRRset(parent, child, "NS")
		if err != nil {
			return err
		}
		var current []string
		for _, r := range delegation {
			if !r.Disabled {
				current = append(current, r.Content)
			}
		}
		if len(current) == 0 || !sameNameservers(current, plugins.DefaultNS(h.cfg, d.RootDomain)) {
			return nil
		}
		return pdns.PublishDSToParentZone(child, parent)
	})
}

// Discover signed zones once per server, then intersect with the owning roots
// and registered domains. No database transaction spans a batch or a list call.
func (h *DomainHandler) syncSignedDomains(ctx context.Context) error {
	var roots []models.RootDomain
	if err := h.db.WithContext(ctx).Where("is_active = ?", true).Find(&roots).Error; err != nil {
		return err
	}
	servers := map[string][]*models.RootDomain{}
	for i := range roots {
		r := &roots[i]
		if !plugins.RemoteParent(r) {
			servers[r.DNSPluginID] = append(servers[r.DNSPluginID], r)
		}
	}
	var failures int
	for binding, parents := range servers {
		if err := ctx.Err(); err != nil {
			return err
		}
		pdns, err := plugins.DNSForRoot(h.db.WithContext(ctx), h.cfg, parents[0], h.pdns)
		if err != nil {
			failures++
			continue
		}
		zones, err := pdns.WithContext(ctx).ListZones()
		if err != nil {
			failures++
			continue
		}
		var signed []string
		for _, zone := range zones {
			if zone.DNSsec {
				signed = append(signed, strings.ToLower(strings.TrimSuffix(zone.Name, ".")))
			}
		}
		ids := make([]uint, len(parents))
		for i, p := range parents {
			ids[i] = p.ID
		}
		for batch := range slices.Chunk(signed, 100) {
			var candidates []models.Domain
			if err := h.db.WithContext(ctx).Where("root_domain_id IN ? AND full_domain IN ? AND status = ? AND use_default_nameservers = ? AND expires_at > ?", ids, batch, "active", true, timeutil.Now()).Find(&candidates).Error; err != nil {
				return err
			}
			for i := range candidates {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := h.reconcileDS(ctx, &candidates[i], binding); err != nil {
					failures++
				}
			}
		}
	}
	if failures > 0 {
		return errors.New("some DNSSEC delegations could not be checked or published")
	}
	return nil
}

func (h *DomainHandler) StartDSReconciliation(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		if err := h.syncSignedDomains(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("DNSSEC automatic DS sync incomplete, will retry on the next pass")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}
