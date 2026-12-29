package handler

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

const flatGrace = 24 * time.Hour
const flatPoll = 2 * time.Second
const flatCommentPrefix = "feok-apex-flatten:"

type flatSet struct {
	ExternalRRset
	Owner string `json:"owner"`
}
type flatState struct {
	Intent     ExternalRRset `json:"intent"` // logical user revision, not the periodically changing address hash
	Published  []flatSet     `json:"published"`
	Pending    []flatSet     `json:"pending"`
	Writing    bool          `json:"writing"`
	Removing   bool          `json:"removing"`
	LastOK     time.Time     `json:"last_ok"`
	FreshUntil time.Time     `json:"fresh_until"`
	PendingOK  time.Time     `json:"pending_ok"`
	PendingTTL int           `json:"pending_ttl"`
	PendingAD  bool          `json:"pending_ad"`
	AD         bool          `json:"ad"`
	Error      string        `json:"error"`
	Failures   int           `json:"failures"`
}
type flatView struct {
	State             string     `json:"state"`
	EffectiveTTL      int        `json:"effective_ttl,omitempty"`
	Addresses         []string   `json:"addresses"`
	LastOK            *time.Time `json:"last_confirmed,omitempty"`
	StaleDeadline     *time.Time `json:"stale_deadline,omitempty"`
	UpstreamValidated bool       `json:"upstream_validated"`
}

func validFlatRev(rev string) bool { b, e := hex.DecodeString(rev); return e == nil && len(b) == 24 }
func readFlat(z models.ExternalDomain) (*flatState, error) {
	if z.ApexFlatten == "" {
		return nil, nil
	}
	var s flatState
	if json.Unmarshal([]byte(z.ApexFlatten), &s) != nil || s.Intent.Name != "@" || s.Intent.Type != "ALIAS" || !validFlatRev(s.Intent.Revision) {
		return nil, extFail(409, "根域别名配置需管理员核对，未修改记录。")
	}
	rev := s.Intent.Revision
	if n, ok := extNormalize(z.Name, s.Intent); !ok || n.Values[0] != s.Intent.Values[0] || rev == "" {
		return nil, extFail(409, "根域别名配置无效，未修改记录。")
	}
	valid := func(sets []flatSet) bool {
		types := map[string]bool{}
		for _, r := range sets {
			if r.Name != "@" || types[r.Type] || r.Type != "A" && r.Type != "AAAA" && r.Type != "ALIAS" {
				return false
			}
			types[r.Type] = true
			if v, ok := extNormalize(z.Name, r.ExternalRRset); !ok || v.Revision != r.Revision {
				return false
			}
			if r.Type == "ALIAS" && r.Owner != "" || r.Type != "ALIAS" && (!strings.HasPrefix(r.Owner, flatCommentPrefix) || !validFlatRev(strings.TrimPrefix(r.Owner, flatCommentPrefix))) {
				return false
			}
		}
		return true
	}
	if !valid(s.Published) || !valid(s.Pending) || !s.Writing && len(s.Pending) > 0 || s.Removing && !s.Writing {
		return nil, extInvalid
	}
	return &s, nil
}
func flatSave(tx *gorm.DB, z models.ExternalDomain, s *flatState, due *time.Time) error {
	raw := ""
	if s != nil {
		b, e := json.Marshal(s)
		if e != nil {
			return e
		}
		raw = string(b)
	}
	result := tx.Model(&models.ExternalDomain{}).Where("id=? AND user_id=? AND marker=? AND state=?", z.ID, z.UserID, z.Marker, "ready").
		UpdateColumns(map[string]any{"apex_flatten": raw, "apex_flatten_due": due})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return extFail(409, "托管域名已变化。")
	}
	return nil
}
func flatSame(a, b []flatSet) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Revision != b[i].Revision || a[i].Type != b[i].Type || a[i].Owner != b[i].Owner {
			return false
		}
	}
	return true
}

// Include every apex address-bearing record. An unknown owner/comment, disabled
// value, or new dynamic record is a conflict, never something to overwrite.
func flatSnapshot(z models.ExternalDomain, zone *powerdns.Zone) ([]flatSet, error) {
	sets := []flatSet{}
	for _, r := range zone.RRsets {
		if !strings.EqualFold(r.Name, z.Name+".") {
			continue
		}
		switch r.Type {
		case "CNAME", "DNAME", "LUA":
			return nil, extFail(409, "根域已有其他动态记录，不会自动覆盖。")
		case "ALIAS", "A", "AAAA":
			n, state := extFind(z.Name, zone, "@", r.Type)
			if state != "ok" {
				return nil, extFail(409, "根域记录受保护或已变化。")
			}
			owner := ""
			if len(r.Comments) > 0 {
				if len(r.Comments) != 1 || r.Comments[0].Account != "feok" || !strings.HasPrefix(r.Comments[0].Content, flatCommentPrefix) {
					return nil, extFail(409, "根域记录注释已变化，不会自动覆盖。")
				}
				owner = r.Comments[0].Content
			}
			sets = append(sets, flatSet{ExternalRRset: n, Owner: owner})
		}
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].Type < sets[j].Type })
	return sets, nil
}
func flatManaged(snapshot []ExternalRRset, rev string) []flatSet {
	sets := make([]flatSet, 0, len(snapshot))
	for _, r := range snapshot {
		sets = append(sets, flatSet{ExternalRRset: r, Owner: flatCommentPrefix + rev})
	}
	sort.Slice(sets, func(i, j int) bool { return sets[i].Type < sets[j].Type })
	return sets
}
func flatPatch(z string, before, after []flatSet) []powerdns.RRset {
	patch := []powerdns.RRset{}
	for _, old := range before {
		keep := false
		for _, s := range after {
			if s.Type == old.Type {
				keep = true
			}
		}
		if !keep {
			patch = append(patch, powerdns.RRset{Name: z + ".", Type: old.Type, ChangeType: "DELETE"})
		}
	}
	for _, s := range after {
		same := false
		for _, old := range before {
			if old.Type == s.Type && old.Revision == s.Revision && old.Owner == s.Owner {
				same = true
			}
		}
		if same {
			continue
		}
		r := s.ExternalRRset.pdns(z)
		r.Comments = []powerdns.Comment{{Content: s.Owner, Account: "feok"}}
		patch = append(patch, r)
	}
	return patch
}
func flatWithIntent(zone *powerdns.Zone, z string, s *flatState) *powerdns.Zone {
	if s == nil || s.Removing {
		return zone
	}
	copyZone := *zone
	copyZone.RRsets = append([]powerdns.RRset{}, zone.RRsets...)
	// Replace the synthetic apex alias edge; the loop detector skips the
	// edited record and traverses the currently authorized logical target.
	for _, r := range copyZone.RRsets {
		if r.Type == "ALIAS" && strings.EqualFold(r.Name, z+".") {
			return zone
		}
	}
	copyZone.RRsets = append(copyZone.RRsets, s.Intent.pdns(z))
	return &copyZone
}
func flatDescribe(s *flatState, actual []flatSet, valid bool, now time.Time) flatView {
	v := flatView{Addresses: []string{}, State: "fresh", UpstreamValidated: s.AD}
	if !s.LastOK.IsZero() {
		last, deadline := s.LastOK, s.LastOK.Add(flatGrace)
		v.LastOK = &last
		v.StaleDeadline = &deadline
	}
	switch {
	case !valid || !flatSame(actual, s.Published) && (!s.Writing || !flatSame(actual, s.Pending)):
		v.State = "conflict"
	case s.Writing && s.Error == "authority":
		v.State = "conflict"
	case s.Writing:
		v.State = "pending"
	case len(s.Published) == 0:
		v.State = "expired"
	case s.Error == "authority":
		v.State = "conflict"
	case s.Error != "" || !now.Before(s.FreshUntil):
		v.State = "stale"
	}
	for _, r := range actual {
		if r.Owner == "" {
			continue
		}
		v.Addresses = append(v.Addresses, r.Values...)
		if v.EffectiveTTL == 0 || r.TTL < v.EffectiveTTL {
			v.EffectiveTTL = r.TTL
		}
	}
	return v
}
func flatBackoff(s *flatState, now time.Time) time.Time {
	s.Failures = min(s.Failures+1, 10)
	// Never retry faster than 10s after failure, cap at 5min. Queue remains
	// durable over restarts; no per-request goroutine fire-and-forget.
	n := min(300, 10*(1<<min(s.Failures-1, 5)))
	due := now.Add(time.Duration(n) * time.Second)
	if !s.Writing && len(s.Published) > 0 && !s.LastOK.IsZero() {
		expiry := s.LastOK.Add(flatGrace)
		if expiry.After(now) && expiry.Before(due) {
			due = expiry
		}
	}
	return due
}
func flatDependencyGuard(tx *gorm.DB) func([]string) error {
	return func(names []string) error {
		var count int64
		if e := tx.Model(&models.ExternalDomain{}).Where("name IN ?", names).Count(&count).Error; e != nil {
			return e
		}
		if count > 0 {
			return extInvalid
		}
		return nil
	}
}

func (h *ExternalDomainHandler) signedFlattenReady(zone *powerdns.Zone) bool {
	if zone == nil || !zone.DNSSECStatusKnown {
		return false
	}
	switch strings.ToLower(zone.Kind) {
	case "native", "master", "primary":
	default:
		return false
	}
	if !zone.DNSsec {
		return zone.APIRectify
	}
	yes, err := h.pdns.IsLiveSigning(zone)
	return err == nil && yes
}

// stageFlat is called under the same external owner row lock as other member
// record mutations. Commit the before and after snapshots before issuing the
// network write. A worker can reconcile an interrupted request without ever
// adopting an unrelated RRset.
func (h *ExternalDomainHandler) stageFlat(tx *gorm.DB, z models.ExternalDomain, zone *powerdns.Zone, s *flatState, req ExternalRRset, mode, oldRev string) (string, error) {
	now := time.Now().UTC()
	snapshot, err := flatSnapshot(z, zone)
	if err != nil {
		return "", err
	}
	if s != nil {
		if s.Writing {
			// An explicit removal may supersede a plan whose post-write
			// snapshot has already been confirmed, including an empty one.
			// Unknown pre-write states must be reconciled first.
			if mode != "delete" || !flatSame(snapshot, s.Pending) {
				return "", extFail(409, "上次根域别名写入尚未确认，请稍后刷新。")
			}
			s.Published = s.Pending
			s.Pending = nil
			s.Writing = false
		}
		if !flatSame(snapshot, s.Published) {
			return "", extFail(409, "根域地址已变化，请联系管理员核对；未覆盖。")
		}
		if mode == "create" || oldRev == "" || oldRev != s.Intent.Revision {
			return "", extFail(409, "记录已变化，请刷新。")
		}
	} else {
		// One explicit edit can convert an existing legacy ALIAS, but not
		// manual addresses. New aliases require a genuinely empty apex.
		if mode == "create" {
			if len(snapshot) > 0 {
				return "", extFail(409, "根域已有地址，请单独核对并删除冲突记录。")
			}
		} else if mode != "update" || len(snapshot) != 1 || snapshot[0].Type != "ALIAS" || snapshot[0].Owner != "" || snapshot[0].Revision != oldRev {
			return "", extFail(409, "记录已变化，请刷新。")
		}
		s = &flatState{Published: snapshot}
	}
	rev, err := extToken()
	if err != nil {
		return "", err
	}
	if mode == "delete" {
		// Removal is still possible with creation disabled. Do not delete
		// freshly presigned records; signing/rectification must be safe.
		if !h.signedFlattenReady(zone) {
			return "", extFail(422, "当前权威区无法安全修改，请联系管理员。")
		}
		s.Intent.Revision = rev
		s.Pending = nil
		s.Removing = true
		s.PendingOK = time.Time{}
	} else {
		policy := strings.ToLower(strings.TrimSpace(h.cfg.PowerDNS.HostedApexAlias))
		if !(policy == "" || policy == "auto" || policy == "confirmed") {
			return "", extFail(422, "根域别名当前不可用，请联系管理员。")
		}
		if !h.signedFlattenReady(zone) {
			return "", extFail(422, "当前签名方式不支持安全更新。")
		}
		if extAliasLoop(z.Name, zone, req) {
			return "", extFail(422, "根域别名会形成循环。")
		}
		started := time.Now().UTC()
		sets, ttl, ad, err := resolveFlatGuarded(tx.Statement.Context, h.flattenLookup, z.Name, req, flatDependencyGuard(tx))

		if err != nil {
			return "", extFail(422, "暂未能可靠解析目标的公开 A/AAAA。未修改原记录；请检查目标再试。")
		}
		req.Revision = rev
		s.Intent = req
		s.Pending = flatManaged(sets, rev)
		s.PendingTTL = ttl
		s.PendingOK = started
		s.PendingAD = ad
	}
	s.Writing = true
	s.Error = ""
	s.Failures = 0
	due := now.Add(15 * time.Second) // Member applies immediately; recover interrupted request after a short grace.
	return rev, flatSave(tx, z, s, &due)
}
func (h *ExternalDomainHandler) flatApply(ctx context.Context, id uint, expected string, now time.Time) error {
	local := *h
	local.pdns = h.pdns.WithContext(ctx)
	h = &local
	// Exactly one API/worker holds the owner row lock during provider patch.
	// This transaction only finalizes an already durable intent.
	var outcome error
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var z models.ExternalDomain
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND state=?", id, "ready").First(&z).Error; e != nil {
			return e
		}
		s, e := readFlat(z)
		if e != nil {
			return e
		}
		if s == nil || expected != "" && s.Intent.Revision != expected {
			return extFail(409, "根域别名已变化，请刷新核对。")
		}
		if !s.Writing {
			return nil
		}
		fail := func(reason string, e error) error {
			s.Error = reason
			outcome = e
			due := flatBackoff(s, now)
			return flatSave(tx, z, s, &due)
		}
		client := h.pdns.WithContext(ctx)
		current, e := client.GetZone(z.Name)
		if e != nil || !extCheckZone(current, z) {
			return fail("authority", extFail(502, "权威区无法确认，未覆盖记录。"))
		}
		if !h.signedFlattenReady(current) {
			return fail("authority", extFail(502, "权威签名状态无法确认。"))
		}
		before, e := flatSnapshot(z, current)
		if e != nil {
			return fail("authority", e)
		}
		if !s.Removing && len(s.Pending) > 0 && extAliasLoop(z.Name, current, s.Intent) {
			return fail("cycle", extFail(409, "目标已形成别名循环，未覆盖记录。"))
		}
		if !flatSame(before, s.Pending) {
			if !flatSame(before, s.Published) {
				return fail("authority", extFail(409, "权威根域记录与已知快照不符，不会覆盖。"))
			}
			// Refuse a stale positive plan from an interrupted request. Readback
			// may still prove it committed, but do not apply expired IPs.
			if !s.PendingOK.IsZero() && !now.Before(s.PendingOK.Add(time.Duration(s.PendingTTL)*time.Second)) {
				return fail("pending_expired", extFail(502, "上次解析结果已过期，等待安全重新解析。"))
			}
			// Metadata/signer can change out-of-band; checked again after the
			// actual PATCH. Read even on lost response rather than assume success.
			_ = client.ReplaceExternalSets(z.Name, flatPatch(z.Name, before, s.Pending))
			after, err := client.GetZone(z.Name)
			if err != nil || !extCheckZone(after, z) || !h.signedFlattenReady(after) {
				return fail("authority", extFail(502, "写入结果待核对，请刷新。"))
			}
			read, err := flatSnapshot(z, after)
			if err != nil || !flatSame(read, s.Pending) {
				return fail("pending", extFail(502, "写入结果尚未确认，请刷新。"))
			}
		}
		if s.Removing {
			return flatSave(tx, z, nil, nil)
		}
		s.Published = s.Pending
		s.Pending = nil
		s.Writing = false
		s.Error = ""
		s.Failures = 0
		if !s.PendingOK.IsZero() {
			s.LastOK = s.PendingOK
			s.FreshUntil = s.PendingOK.Add(time.Duration(s.PendingTTL) * time.Second)
			s.AD = s.PendingAD
		} else {
			s.Error = "expired"
		}
		s.PendingOK = time.Time{}
		next := now.Add(30 * time.Second)
		if s.Error == "" {
			delay := time.Duration(s.PendingTTL) * time.Second / 2
			if delay < flatPoll {
				delay = flatPoll
			}
			next = s.LastOK.Add(delay)
		}
		return flatSave(tx, z, s, &next)
	})
	if err != nil {
		return err
	}
	return outcome
}

// Refresh proceeds from precisely the persisted snapshot. Failed lookups do
// not silently remove either family. At the retention deadline, withdraw only
// the two generated RRsets (never manually managed data) if authority is safe.
func (h *ExternalDomainHandler) refreshFlat(ctx context.Context, id uint, now time.Time) error {
	local := *h
	local.pdns = h.pdns.WithContext(ctx)
	h = &local
	var apply bool
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var z models.ExternalDomain
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND state=?", id, "ready").First(&z).Error; e != nil {
			return e
		}
		if z.ApexFlattenDue == nil || z.ApexFlattenDue.After(now) {
			return nil
		}
		s, e := readFlat(z)
		if e != nil {
			// Leave the original journal intact and prevent a damaged row
			// from starving every valid task behind it.
			log.Printf("hosted apex refresh %d has an invalid journal", id)
			return tx.Model(&models.ExternalDomain{}).Where("id=?", z.ID).UpdateColumn("apex_flatten_due", now.Add(5*time.Minute)).Error
		}
		if s == nil {
			return tx.Model(&models.ExternalDomain{}).Where("id=?", z.ID).UpdateColumn("apex_flatten_due", nil).Error
		}
		client := h.pdns.WithContext(ctx)
		v, e := client.GetZone(z.Name)
		fail := func(why string) error { s.Error = why; due := flatBackoff(s, now); return flatSave(tx, z, s, &due) }
		if e != nil || !extCheckZone(v, z) || !h.signedFlattenReady(v) {
			return fail("authority")
		}
		snap, e := flatSnapshot(z, v)
		if e != nil {
			return fail("authority")
		}
		if s.Writing {
			if flatSame(snap, s.Pending) {
				apply = true
				return nil
			}
			if !flatSame(snap, s.Published) {
				return fail("authority")
			}
			// Re-resolve expired pending positive snapshots only if authority
			// is still exactly the pre-write snapshot. Never alter that snapshot.
			if s.Removing || s.PendingOK.IsZero() || now.Before(s.PendingOK.Add(time.Duration(s.PendingTTL)*time.Second)) {
				apply = true
				return nil
			}
		} else if !flatSame(snap, s.Published) {
			return fail("authority")
		}
		fresh := time.Now().UTC()
		var sets []ExternalRRset
		var ttl int
		var ad bool
		if extAliasLoop(z.Name, v, s.Intent) {
			e = extInvalid
		} else {
			sets, ttl, ad, e = resolveFlatGuarded(ctx, h.flattenLookup, z.Name, s.Intent, flatDependencyGuard(tx))
		}
		if e != nil {
			if len(s.Published) > 0 && !s.LastOK.IsZero() && !now.Before(s.LastOK.Add(flatGrace)) {
				s.Pending = nil
				s.PendingOK = time.Time{}
				s.PendingTTL = 0
				s.Writing = true
				apply = true
				return flatSave(tx, z, s, &now)
			}
			return fail("resolver")
		}
		// If unchanged, update freshness without rewriting the zone/serial.
		s.Pending = flatManaged(sets, s.Intent.Revision)
		s.PendingOK = fresh
		s.PendingTTL = ttl
		s.PendingAD = ad
		s.Writing = true
		s.Error = ""
		apply = true
		return flatSave(tx, z, s, &now)
	})
	if err != nil || !apply {
		return err
	}
	return h.flatApply(ctx, id, "", time.Now().UTC())
}

// Poll a bounded, due-ordered queue. Multiple processes share the per-zone DB
// lock and next-run field; four workers bound in-flight requests per process.
func (h *ExternalDomainHandler) StartHostedApexRefresh(ctx context.Context) {
	tick := time.NewTicker(flatPoll)
	defer tick.Stop()
	for {
		var ids []uint
		err := h.db.WithContext(ctx).Model(&models.ExternalDomain{}).Where("state=? AND apex_flatten_due<=?", "ready", time.Now().UTC()).
			Order("apex_flatten_due").Limit(24).Pluck("id", &ids).Error
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Print("hosted apex refresh queue unavailable")
		}
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, id := range ids {
			if ctx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(id uint) {
				defer wg.Done()
				defer func() { <-sem }()
				c, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				if e := h.refreshFlat(c, id, time.Now().UTC()); e != nil && c.Err() == nil {
					log.Print(fmt.Sprintf("hosted apex refresh %d requires reconciliation", id))
				}
			}(id)
		}
		wg.Wait()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
