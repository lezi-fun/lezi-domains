package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/models"
	"opendomain/plugins/wasmplugin"
)

var ErrFreeDNSRelease = errors.New("FreeDNS does not support releasing a registered name via its API")

// This is a dispatch receipt, not a cache of an account's domains. FreeDNS
// does not expose the initial order or idempotency key via lookup. A name alone
// can therefore never establish which tenant may control it.
type FreeDNSReceipt struct {
	Provider       string `gorm:"primaryKey"`
	Domain         string `gorm:"primaryKey"`
	UID            uint
	Digest         string
	Intent         string
	Phase          string
	RemoteID       int64
	RemoteCreated  string
	SnapshotCipher string
	NSPlan         string
	Provisioned    bool
}

func (FreeDNSReceipt) TableName() string { return "freedns_receipts" }

type freeDNSInfo struct {
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Zone        string   `json:"zone"`
	Created     string   `json:"created_at"`
	Delegated   bool     `json:"delegated"`
	Nameservers []string `json:"nameservers"`
}
type freeDNSState struct {
	AllowsNS bool
	Missing  bool
	Info     freeDNSInfo
	NS       []string
}

func fdArgs(args json.RawMessage) bool { return string(args) == "{}" }
func (d *backendRegistrar) fdAPI(c context.Context, method, action, dom string, data any) (upstreamResponse, error) {
	q := url.Values{"action": {action}}
	var raw []byte
	if method == "GET" {
		q.Set("domain", dom)
	} else {
		var e error
		raw, e = json.Marshal(data)
		if e != nil {
			return upstreamResponse{}, ErrBackendInput
		}
	}
	b, e := upstreamRequest(c, d.pkg.Manifest.Backend.Endpoints["api"], method, "Bearer "+d.plugin.apiKey, "application/json", q, raw)
	var r upstreamResponse
	if e != nil || json.Unmarshal(b, &r) != nil {
		return r, ErrBackendUnknown
	}
	return r, nil
}
func fdNS(in []string) ([]string, bool) {
	if len(in) < 2 || len(in) > 4 {
		return nil, false
	}
	return nsSet(in)
}
func validFreeDNSNS(dom string, ns, suffixes []string) bool {
	for _, n := range ns {
		if n == dom || strings.HasSuffix(n, "."+dom) {
			return false
		}
		for _, zone := range suffixes {
			if n == zone || strings.HasSuffix(n, "."+zone) {
				return false
			}
		}
	}
	return true
}
func (d *backendRegistrar) fdState(c context.Context, dom string) (freeDNSState, error) {
	r, e := d.fdAPI(c, "GET", "domain.nameservers", dom, nil)
	if e != nil {
		return freeDNSState{}, e
	}
	var s struct {
		OK     *bool  `json:"ok"`
		Error  string `json:"error"`
		Domain string `json:"domain"`
		State  struct {
			Delegated   *bool    `json:"delegated"`
			Allows      *bool    `json:"zone_allows_nameservers"`
			Frozen      *bool    `json:"zone_dns_frozen"`
			Nameservers []string `json:"nameservers"`
		} `json:"state"`
		Info freeDNSInfo `json:"domain_info"`
	}
	if json.Unmarshal(r.Body, &s) != nil || s.OK == nil {
		return freeDNSState{}, ErrBackendUnknown
	}
	if r.Status == 404 && !*s.OK && s.Error == "nohost" {
		return freeDNSState{Missing: true}, nil
	}
	if r.Status != 200 || !*s.OK || s.Domain != dom || s.Info.Name != dom || s.Info.Status != "active" || s.Info.Created == "" || len(s.Info.Created) > 64 || s.State.Delegated == nil || s.Info.Delegated != *s.State.Delegated {
		return freeDNSState{}, ErrBackendUnknown
	}
	var ns []string
	if s.Info.Delegated {
		a, ok := fdNS(s.State.Nameservers)
		b, ok2 := fdNS(s.Info.Nameservers)
		if !ok || !ok2 || !slices.Equal(a, b) {
			return freeDNSState{}, ErrBackendUnknown
		}
		ns = a
	} else if len(s.State.Nameservers) > 0 || len(s.Info.Nameservers) > 0 {
		return freeDNSState{}, ErrBackendUnknown
	}
	return freeDNSState{Info: s.Info, NS: ns, AllowsNS: s.State.Allows != nil && *s.State.Allows && s.State.Frozen != nil && !*s.State.Frozen}, nil
}
func fdRecordsEqual(got, want []wasmplugin.FreeDNSRecord) bool {
	if len(got) != len(want) || len(want) == 0 {
		return false
	}
	a, b := slices.Clone(got), slices.Clone(want)
	sort.Slice(a, func(i, j int) bool { return a[i].Type < a[j].Type })
	sort.Slice(b, func(i, j int) bool { return b[i].Type < b[j].Type })
	return slices.Equal(a, b)
}
func (d *backendRegistrar) fdVerifyRecords(c context.Context, dom string, rows []wasmplugin.FreeDNSRecord) error {
	r, e := d.fdAPI(c, "GET", "records", dom, nil)
	var x struct {
		OK             bool
		Domain, Status string
		Records        []wasmplugin.FreeDNSRecord
	}
	if e != nil || r.Status != 200 || json.Unmarshal(r.Body, &x) != nil || !x.OK || x.Domain != dom || x.Status != "active" || !fdRecordsEqual(x.Records, rows) {
		return ErrBackendUnknown
	}
	return nil
}
func (d *backendRegistrar) freeDNSCheck(c context.Context, dom string) (availability, error) {
	var absent bool
	e := backendForward(c, d.pkg, "registrar.state", map[string]string{"domain": dom}, func(ctx context.Context, args json.RawMessage) error {
		if !fdArgs(args) {
			return ErrBackendInput
		}
		s, e := d.fdState(ctx, dom)
		absent = s.Missing
		return e
	})
	// nohost means only "not in this merchant account"; actual registry globally
	// enforces availability in domain.create and an existing reservation is never adopted.
	return availability{available: absent}, e
}
func fdReceipt(db *gorm.DB, p, dom string) (FreeDNSReceipt, bool, error) {
	var r FreeDNSReceipt
	q := db.Where("provider = ? AND domain = ?", p, dom).Limit(1).Find(&r)
	return r, q.RowsAffected == 1, q.Error
}
func fdRow(db *gorm.DB, r FreeDNSReceipt) *gorm.DB {
	return db.Model(&FreeDNSReceipt{}).Where("provider=? AND domain=? AND uid=? AND digest=? AND intent=?", r.Provider, r.Domain, r.UID, r.Digest, r.Intent)
}
func fdStage(db *gorm.DB, r FreeDNSReceipt, from, into string, attrs map[string]any) bool {
	if attrs == nil {
		attrs = map[string]any{}
	}
	attrs["phase"] = into
	q := fdRow(db, r).Where("phase=?", from).Updates(attrs)
	return q.Error == nil && q.RowsAffected == 1
}
func (d *backendRegistrar) freeDNSChange(ctx context.Context, action, dom, root string, uid uint, ns []string) error {
	if d.plugin.apiKey == "" {
		return ErrDisabled
	}
	if action == "release" {
		return ErrFreeDNSRelease
	} // no upstream release API; clearing NS is not release.
	ns, ok := fdNS(ns)
	if !ok || !validFreeDNSNS(dom, ns, d.pkg.Manifest.Backend.Suffixes) {
		return ErrNS
	}
	db, e := independentLedger(ctx, d.ledger)
	if e != nil {
		return e
	}
	if action == "set_ns" {
		return d.fdSetNS(ctx, db, dom, uid, ns, false)
	}
	if action != "create" || d.snapshot == "" {
		return ErrBackendInput
	}
	rows, ok := wasmplugin.FreeDNSRecords(d.fields)
	if !ok {
		return ErrBackendInput
	}
	n, _ := json.Marshal(ns)
	frozen, _ := json.Marshal([]any{d.pkg.Manifest.ID, d.plugin.Manifest.BackendDigest, dom, uid, d.claimRef, ns, rows})
	h := sha256.Sum256(frozen)
	intent := hex.EncodeToString(h[:])
	return backendForward(ctx, d.pkg, "registrar.create", map[string]any{"domain": dom, "fields": d.fields, "nameservers": ns}, func(c context.Context, args json.RawMessage) error {
		if !fdArgs(args) {
			return ErrBackendInput
		}
		r, exists, e := fdReceipt(db, d.plugin.Manifest.ID, dom)
		if e != nil {
			return ErrBackendUnknown
		}
		if exists && (r.UID != uid || r.Digest != d.plugin.Manifest.BackendDigest || r.Intent != intent) {
			return ErrBackendUnknown
		}
		s, e := d.fdState(c, dom)
		if e != nil {
			return e
		}
		if exists {
			if r.Phase == "dispatched" || r.RemoteID <= 0 || s.Missing || s.Info.Created != r.RemoteCreated || s.Info.Zone != root {
				return ErrBackendUnknown
			}
			if !s.Info.Delegated && r.Phase == "created" {
				return d.fdVerifyRecords(c, dom, rows)
			}
			if (r.Phase == "delegating" || r.Phase == "ready") && slices.Equal(s.NS, ns) {
				return nil
			}
			return ErrBackendUnknown
		}
		if !s.Missing {
			return ErrTaken
		}
		r = FreeDNSReceipt{Provider: d.plugin.Manifest.ID, Domain: dom, UID: uid, Digest: d.plugin.Manifest.BackendDigest, Intent: intent, Phase: "dispatched", NSPlan: string(n), SnapshotCipher: d.snapshot}
		q := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&r)
		if q.Error != nil || q.RowsAffected != 1 {
			return ErrBackendUnknown
		}
		rep, e := d.fdAPI(c, "POST", "domain.create", dom, map[string]any{"name": dom, "records": rows})
		var a struct {
			OK, Created bool
			ID          int64 `json:"domain_id"`
			Domain      freeDNSInfo
			Records     []wasmplugin.FreeDNSRecord
		}
		if e != nil || rep.Status < 200 || rep.Status > 299 || json.Unmarshal(rep.Body, &a) != nil || !a.OK || !a.Created || a.ID <= 0 || a.Domain.Name != dom || a.Domain.Zone != root || a.Domain.Status != "active" || a.Domain.Delegated || strings.TrimSpace(a.Domain.Created) == "" || len(a.Domain.Created) > 64 || !fdRecordsEqual(a.Records, rows) {
			return ErrBackendUnknown
		}
		if !fdStage(db, r, "dispatched", "created", map[string]any{"remote_id": a.ID, "remote_created": a.Domain.Created}) {
			return ErrBackendUnknown
		}
		s, e = d.fdState(c, dom)
		if e != nil || s.Missing || s.Info.Created != a.Domain.Created || s.Info.Zone != root || s.Info.Delegated {
			return ErrBackendUnknown
		}
		return d.fdVerifyRecords(c, dom, rows) // delegation waits for local authoritative readiness.
	})
}

// An independently durable fence precedes any provider NS change. Timeouts
// leave a read-only recovery phase: we never replay the upstream POST because
// it does not accept an idempotency key.
func (d *backendRegistrar) fdSetNS(ctx context.Context, db *gorm.DB, dom string, uid uint, ns []string, bootstrap bool) error {
	return backendForward(ctx, d.pkg, "registrar.set_ns", map[string]any{"domain": dom, "nameservers": ns}, func(c context.Context, args json.RawMessage) error {
		if !fdArgs(args) {
			return ErrBackendInput
		}
		r, found, e := fdReceipt(db, d.plugin.Manifest.ID, dom)
		if e != nil || !found || r.UID != uid || r.Digest != d.plugin.Manifest.BackendDigest || r.RemoteID <= 0 || r.RemoteCreated == "" {
			return ErrBackendUnknown
		}
		var expected []string
		if json.Unmarshal([]byte(r.NSPlan), &expected) != nil {
			return ErrBackendUnknown
		}
		sorted, ok := fdNS(expected)
		if !ok {
			return ErrBackendUnknown
		}
		if bootstrap && !slices.Equal(sorted, ns) {
			return ErrBackendUnknown
		}
		if !bootstrap && !r.Provisioned {
			return ErrBackendUnknown
		} // No NS change before initial child cutover.
		s, e := d.fdState(c, dom)
		if e != nil || s.Missing || s.Info.Created != r.RemoteCreated || !slices.Contains(d.pkg.Manifest.Backend.Suffixes, s.Info.Zone) {
			return ErrBackendUnknown
		}
		if r.Phase == "delegating" {
			if slices.Equal(sorted, ns) && s.Info.Delegated && slices.Equal(s.NS, ns) && fdStage(db, r, "delegating", "ready", nil) {
				return nil
			}
			return ErrBackendUnknown
		}
		if (r.Phase != "created" && r.Phase != "ready") || (r.Phase == "created" && (!bootstrap || s.Info.Delegated)) {
			return ErrBackendUnknown
		}
		if r.Phase == "ready" && s.Info.Delegated && slices.Equal(s.NS, ns) {
			return nil
		}
		if !s.AllowsNS {
			return ErrBackendUnknown
		}
		if r.Phase == "ready" && (!s.Info.Delegated || !slices.Equal(s.NS, sorted)) {
			return ErrBackendUnknown
		} // independently changed; not ours to overwrite.
		n, _ := json.Marshal(ns)
		if !fdStage(db, r, r.Phase, "delegating", map[string]any{"ns_plan": string(n)}) {
			return ErrBackendUnknown
		}
		_, _ = d.fdAPI(c, "POST", "domain.nameservers", dom, map[string]any{"domain": dom, "nameservers": ns})
		s, e = d.fdState(c, dom)
		if e != nil || s.Missing || s.Info.Created != r.RemoteCreated || !s.Info.Delegated || !slices.Equal(s.NS, ns) || !fdStage(db, r, "delegating", "ready", nil) {
			return ErrBackendUnknown
		}
		return nil
	})
}

// Used by the shared registrar DNS reconciler once the initial cutover is
// complete. A name present in the merchant account without this installation's
// completed local receipt is not evidence of end-user ownership.
func (d *backendRegistrar) confirmFreeDNSDelegation(db *gorm.DB, domain *models.Domain, ns []string) error {
	wanted, ok := fdNS(ns)
	if !ok || domain == nil || domain.RootDomain == nil {
		return ErrBackendUnknown
	}
	r, found, e := fdReceipt(db, d.plugin.Manifest.ID, domain.FullDomain)
	var saved []string
	if e != nil || !found || r.UID != domain.UserID || r.Digest != d.plugin.Manifest.BackendDigest || r.Phase != "ready" || !r.Provisioned || r.RemoteID <= 0 || json.Unmarshal([]byte(r.NSPlan), &saved) != nil {
		return ErrBackendUnknown
	}
	exact, ok := fdNS(saved)
	if !ok || !slices.Equal(wanted, exact) {
		return ErrBackendUnknown
	}
	return backendForward(db.Statement.Context, d.pkg, "registrar.state", map[string]string{"domain": domain.FullDomain}, func(c context.Context, args json.RawMessage) error {
		if !fdArgs(args) {
			return ErrBackendInput
		}
		s, e := d.fdState(c, domain.FullDomain)
		if e != nil || s.Missing || !s.Info.Delegated || s.Info.Zone != domain.RootDomain.Domain || s.Info.Created != r.RemoteCreated || !slices.Equal(s.NS, wanted) {
			return ErrBackendUnknown
		}
		return nil
	})
}
