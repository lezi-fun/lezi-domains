// The registrar has confirmed registry-side creation but it has not switched NS.
// Prepare and independently re-read our authoritative child before replacing
// the upstream's public answers. Initial records are supplied exclusively on
// child-zone CREATE, never a write/replace against a pre-existing zone.
package plugins

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/crypto"
	"opendomain/pkg/powerdns"
	"opendomain/plugins/wasmplugin"
)

type FreeDNSChildZone interface {
	GetZone(string) (*powerdns.Zone, error)
	CreateClaimedZone(string, []string, []powerdns.RRset) error
}

func fdDesired(db *gorm.DB, cfg *config.Config, domain *models.Domain, r FreeDNSReceipt) ([]wasmplugin.FreeDNSRecord, error) {
	if domain.RootDomain == nil || !CanEncrypt(cfg) || r.Domain != domain.FullDomain || r.UID != domain.UserID || r.Provider != domain.RootDomain.Provider {
		return nil, ErrBackendUnknown
	}
	plain, e := crypto.Decrypt(r.SnapshotCipher, cfg.PluginEncryptionKey)
	prefix := snapshotPrefix(domain.RootDomain, domain.UserID, domain.Subdomain, r.Digest)
	var fields struct {
		Ref    string
		Fields json.RawMessage
	}
	if e != nil || !strings.HasPrefix(plain, prefix) || json.Unmarshal([]byte(strings.TrimPrefix(plain, prefix)), &fields) != nil || !stableToken(fields.Ref) {
		return nil, ErrBackendUnknown
	}
	rows, ok := wasmplugin.FreeDNSRecords(fields.Fields)
	if !ok {
		return nil, ErrBackendUnknown
	}
	return rows, nil
}
func fdSets(d string, rows []wasmplugin.FreeDNSRecord) []powerdns.RRset {
	out := make([]powerdns.RRset, 0, len(rows))
	for _, r := range rows {
		v := r.Value
		if r.Type == "TXT" {
			v = strconv.Quote(v)
		}
		out = append(out, powerdns.RRset{Name: d + ".", Type: r.Type, TTL: r.TTL, Records: []powerdns.Record{{Content: v}}})
	}
	return out
}
func fdVerifyZone(z *powerdns.Zone, dom, marker string, ns []string, sets []powerdns.RRset) bool {
	if z == nil || strings.TrimSuffix(strings.ToLower(z.Name), ".") != dom || marker == "" || z.Account != marker || (z.Kind != "Master" && z.Kind != "Native" && z.Kind != "Primary") {
		return false
	}
	got := map[string]powerdns.RRset{}
	var authority []string
	for _, s := range z.RRsets {
		if strings.TrimSuffix(strings.ToLower(s.Name), ".") != dom {
			continue
		}
		if _, dup := got[s.Type]; dup {
			return false
		}
		got[s.Type] = s
		if s.Type == "NS" {
			for _, v := range s.Records {
				if v.Disabled {
					return false
				}
				authority = append(authority, v.Content)
			}
		}
	}
	names, ok := fdNS(authority)
	required, ok2 := fdNS(ns)
	if !ok || !ok2 || !slices.Equal(names, required) || len(got["SOA"].Records) != 1 || got["SOA"].Records[0].Disabled || got["SOA"].Records[0].Content == "" || len(got["CNAME"].Records) > 0 {
		return false
	}
	for _, s := range sets {
		v := got[s.Type]
		if v.TTL != s.TTL || !slices.Equal(v.Records, s.Records) {
			return false
		}
	}
	return true
}
func fdRecordRows(db *gorm.DB, domain *models.Domain, rows []wasmplugin.FreeDNSRecord) error {
	return db.Session(&gorm.Session{Logger: logger.Discard}).Transaction(func(tx *gorm.DB) error {
		var owned models.Domain
		if e := tx.Select("id", "user_id", "full_domain", "root_domain_id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND user_id=? AND full_domain=? AND root_domain_id=?", domain.ID, domain.UserID, domain.FullDomain, domain.RootDomain.ID).Take(&owned).Error; e != nil {
			return ErrBackendUnknown
		}
		for _, r := range rows {
			var records []models.DNSRecord
			if e := tx.Unscoped().Where("domain_id=? AND name=? AND type=?", domain.ID, "@", r.Type).Limit(2).Find(&records).Error; e != nil {
				return ErrBackendUnknown
			}
			switch len(records) {
			case 0:
				now := time.Now().UTC()
				if e := tx.Create(&models.DNSRecord{DomainID: domain.ID, Name: "@", Type: r.Type, Content: r.Value, TTL: r.TTL, IsActive: true, SyncedToPowerDNS: true, LastSyncedAt: &now}).Error; e != nil {
					return ErrBackendUnknown
				}
			case 1:
				v := records[0]
				if v.DeletedAt.Valid || !v.IsActive || v.Content != r.Value || v.TTL != r.TTL {
					return ErrBackendUnknown
				}
			default:
				return ErrBackendUnknown
			}
		}
		return nil
	})
}

// MaterializeFreeDNS handles the first default-NS cutover only. After it is
// verified, subsequent edits use the ordinary DNS manager (never reinstall
// original records the user has since changed/deleted). The owner marker/client
// are resolved by the common registrar child-zone authorization path.
func MaterializeFreeDNS(db *gorm.DB, cfg *config.Config, domain *models.Domain, ns []string, pdns FreeDNSChildZone, marker string) (bool, error) {
	if domain == nil || domain.RootDomain == nil || !External(domain.RootDomain) || marker == "" {
		return false, nil
	}
	p, e := Get(db, cfg, domain.RootDomain.Provider)
	if e != nil {
		return true, ErrBackendUnknown
	}
	if p.Manifest.Backend == nil || p.Manifest.Backend.Protocol != wasmplugin.FreeDNSProtocol {
		return false, nil
	}
	if pdns == nil || domain.UserID == 0 || domain.ID == 0 {
		return true, ErrBackendUnknown
	}
	d0, e := resolve(db, cfg, domain.RootDomain, false)
	d, ok := d0.(*backendRegistrar)
	if e != nil || !ok {
		return true, ErrBackendUnknown
	}
	r, found, e := fdReceipt(db, p.Manifest.ID, domain.FullDomain)
	if e != nil || !found || r.UID != domain.UserID || r.Digest != p.Manifest.BackendDigest {
		return true, ErrBackendUnknown
	}
	if r.Provisioned {
		return false, nil
	}
	if r.Phase != "created" && r.Phase != "delegating" && r.Phase != "ready" {
		return true, ErrBackendUnknown
	}
	var want []string
	if json.Unmarshal([]byte(r.NSPlan), &want) != nil {
		return true, ErrBackendUnknown
	}
	expected, ok := fdNS(want)
	got, ok2 := fdNS(ns)
	if !ok || !ok2 || !slices.Equal(expected, got) {
		return true, ErrBackendUnknown
	}
	rows, e := fdDesired(db, cfg, domain, r)
	if e != nil {
		return true, e
	}
	sets := fdSets(domain.FullDomain, rows)
	c := db.Statement.Context
	if r.Phase == "created" {
		if e = backendForward(c, d.pkg, "registrar.state", map[string]string{"domain": domain.FullDomain}, func(ctx context.Context, args json.RawMessage) error {
			if !fdArgs(args) {
				return ErrBackendInput
			}
			s, e := d.fdState(ctx, domain.FullDomain)
			if e != nil || s.Missing || s.Info.Created != r.RemoteCreated || s.Info.Zone != domain.RootDomain.Domain || s.Info.Delegated {
				return ErrBackendUnknown
			}
			return d.fdVerifyRecords(ctx, domain.FullDomain, rows)
		}); e != nil {
			return true, e
		}
	}
	z, e := pdns.GetZone(domain.FullDomain)
	if powerdns.IsNotFound(e) {
		_ = pdns.CreateClaimedZone(domain.FullDomain, ns, sets)
		z, e = pdns.GetZone(domain.FullDomain)
	}
	if e != nil || !fdVerifyZone(z, domain.FullDomain, marker, ns, sets) {
		return true, ErrBackendUnknown
	}
	if e = fdRecordRows(db, domain, rows); e != nil {
		return true, e
	}
	fenceDB, e := independentLedger(c, db)
	if e != nil {
		return true, e
	}
	if e = d.fdSetNS(c, fenceDB, domain.FullDomain, domain.UserID, got, true); e != nil {
		return true, e
	}
	q := fdRow(db, r).Where("phase='ready' AND provisioned=false").Updates(map[string]any{"provisioned": true, "snapshot_cipher": ""})
	if q.Error != nil {
		return true, ErrBackendUnknown
	}
	if q.RowsAffected == 0 {
		r, exists, e := fdReceipt(db, r.Provider, r.Domain)
		if e != nil || !exists || !r.Provisioned {
			return true, ErrBackendUnknown
		}
	}
	return true, nil
}
