package handler

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

type externalRemovalLimiter struct {
	mu     sync.Mutex
	owners map[uint]time.Time
	active int
	next   time.Time
	now    func() time.Time
}

func newExternalRemovalLimiter() *externalRemovalLimiter {
	return &externalRemovalLimiter{owners: map[uint]time.Time{}, now: time.Now}
}
func (l *externalRemovalLimiter) acquire(uid uint) (func(), bool) {
	if l == nil {
		return nil, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for id, next := range l.owners {
		if !now.Before(next) {
			delete(l.owners, id)
		}
	}
	if l.active >= 2 || now.Before(l.next) || now.Before(l.owners[uid]) || len(l.owners) >= 512 {
		return nil, false
	}
	l.active++
	l.next = now.Add(3 * time.Second)
	l.owners[uid] = now.Add(20 * time.Second)
	return func() { l.mu.Lock(); l.active--; l.mu.Unlock() }, true
}

type externalRemovalView struct {
	Name         string           `json:"name"`
	State        string           `json:"state"`
	Revision     string           `json:"revision"`
	Nameservers  []string         `json:"nameservers"`
	RRsets       []powerdns.RRset `json:"rrsets,omitempty"`
	ManagedAlias *ExternalRRset   `json:"managed_apex_alias,omitempty"`
	ZonePresent  bool             `json:"zone_present"`
}

var extRemoveUncertain = extFail(502, "删除结果尚未确认。已保留域名归属，请稍后重新核对，不要重复提交或恢复旧 NS。")
var extRemoveChanged = extFail(409, "权威区域或记录已变化，请重新读取确认资料。")
var extRemoveNotFound = extFail(404, "未找到本人托管域名。")

func extRemovalReceipt(db *gorm.DB, uid, id uint) (*models.ExternalDomainRemoval, error) {
	var out models.ExternalDomainRemoval
	err := db.Where("domain_id=? AND user_id=?", id, uid).First(&out).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (h *ExternalDomainHandler) removalZone(db *gorm.DB, uid, id uint, lock bool) (models.ExternalDomain, error) {
	var z models.ExternalDomain
	if lock {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	e := db.Where("id=? AND user_id=?", id, uid).First(&z).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return z, extRemoveNotFound
	}
	if e != nil {
		return z, e
	}
	if z.State != "ready" && z.State != "deleting" {
		return z, extFail(409, "导入尚未确认，请联系管理员核对权威区域。")
	}
	return z, nil
}
func (h *ExternalDomainHandler) removalSnapshot(z models.ExternalDomain) (externalRemovalView, error) {
	out := externalRemovalView{Name: z.Name, State: z.State}
	meta, e := h.pdns.GetZoneInfo(z.Name)
	if powerdns.IsNotFound(e) && z.State == "deleting" {
		// Only an existing committed intent permits reconciliation of absence.
		if z.RemovalStartedAt == nil || len(z.RemovalRevision) != 64 ||
			json.Unmarshal([]byte(z.RemovalNameservers), &out.Nameservers) != nil || len(out.Nameservers) < 2 || len(out.Nameservers) > 8 {
			return out, extRemoveChanged
		}
		ns, e := normalizeNameservers(out.Nameservers)
		if e != nil || !sameNameservers(ns, out.Nameservers) {
			return out, extRemoveChanged
		}
		out.Revision = z.RemovalRevision
		return out, nil
	}
	if e != nil {
		return out, extFail(502, "未能核对权威区域，尚未执行删除。")
	}
	owned := func(v *powerdns.Zone) bool {
		return extCheckZone(v, z) && len(v.Account) <= 39 &&
			(v.Kind == "Master" || v.Kind == "Primary" || v.Kind == "Native")
	}
	if !owned(meta) {
		return out, extRemoveChanged
	}
	v, e := h.pdns.GetZone(z.Name)
	if e != nil || !owned(v) || meta.Account != v.Account {
		return out, extRemoveChanged
	}
	ns := extZoneNS(z.Name, v)
	if len(ns) < 2 || !extCheckAuthority(z.Name, v, ns) {
		return out, extRemoveChanged
	}
	// Reject any unconfirmed flattening write or comment/address mismatch,
	// even if other record sets and delegation are safe. This runs before
	// and inside the same owner row lock used by refresh/stage/apply.
	managed, err := readFlat(z)
	if err != nil {
		return out, extRemoveChanged
	}
	managedRev := ""
	if managed != nil {
		if managed.Writing {
			return out, extFail(409, "根域别名写入尚未确认，请等待核对后再删除托管区。")
		}
		actual, err := flatSnapshot(z, v)
		if err != nil || !flatSame(actual, managed.Published) {
			return out, extRemoveChanged
		}
		intent := managed.Intent
		managedRev = intent.Revision
		intent.Revision = ""
		out.ManagedAlias = &intent
	}
	slices.Sort(ns)
	out.ZonePresent = true
	out.Nameservers = ns
	// Snapshot full RRsets including protected or unsupported user data. Do not
	// expose ownership marker, account IDs, API keys, or backend comments.
	out.RRsets = make([]powerdns.RRset, 0, len(v.RRsets))
	for _, s := range v.RRsets {
		if s.Type == "DNSKEY" || s.Type == "RRSIG" || s.Type == "NSEC" || s.Type == "NSEC3" || s.Type == "NSEC3PARAM" {
			continue
		}
		s.ChangeType = ""
		s.Comments = nil
		s.Records = slices.Clone(s.Records)
		slices.SortFunc(s.Records, func(a, b powerdns.Record) int {
			if n := strings.Compare(a.Content, b.Content); n != 0 {
				return n
			}
			if a.Disabled == b.Disabled {
				return 0
			}
			if a.Disabled {
				return 1
			}
			return -1
		})
		out.RRsets = append(out.RRsets, s)
	}
	slices.SortFunc(out.RRsets, func(a, b powerdns.RRset) int {
		if n := strings.Compare(a.Name, b.Name); n != 0 {
			return n
		}
		return strings.Compare(a.Type, b.Type)
	})
	// Bind the action to this owner, row identity, real ownership marker,
	// authority and records. A different version requires a new confirmation.
	base := []any{z.ID, z.UserID, z.Name, z.Marker, v.Account, v.Kind, v.DNSSECStatusKnown, v.DNSsec, ns, out.RRsets}
	if managed != nil {
		base = append(base, managedRev, out.ManagedAlias)
	}
	out.Revision = extHash(base)
	return out, nil
}

func (h *ExternalDomainHandler) RemovalInfo(c *gin.Context) {
	h, cancel := h.forRequest(c)
	defer cancel()
	uid, ok := extActor(c)
	if !ok {
		return
	}
	id, ok := extID(c, "domainId")
	if !ok {
		return
	}
	db := h.db.WithContext(c.Request.Context())
	c.Header("Cache-Control", "private, no-store")
	z, e := h.removalZone(db, uid, id, false)
	if e == extRemoveNotFound {
		if receipt, err := extRemovalReceipt(db, uid, id); err != nil {
			extRespond(c, err)
			return
		} else if receipt != nil {
			c.JSON(200, gin.H{"removed": true, "name": receipt.Name})
			return
		}
	}
	if e != nil {
		extRespond(c, e)
		return
	}
	snap, e := h.removalSnapshot(z)
	if e != nil {
		extRespond(c, e)
		return
	}
	c.JSON(200, snap)
}

func (h *ExternalDomainHandler) Remove(c *gin.Context) {
	h, cancel := h.forRequest(c)
	defer cancel()
	uid, ok := extActor(c)
	if !ok {
		return
	}
	id, ok := extID(c, "domainId")
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	var arg struct {
		Name     string `json:"confirm_name"`
		Revision string `json:"revision"`
		Waited   bool   `json:"waited_for_ttl"`
	}
	if !extBody(c, &arg) {
		return
	}
	if len(arg.Revision) != 64 || !arg.Waited || arg.Name == "" {
		extRespond(c, extFail(400, "请输入完整域名并确认旧 NS/DS 的 TTL 已过期。"))
		return
	}
	db := h.db.WithContext(c.Request.Context())
	z, e := h.removalZone(db, uid, id, false)
	if e == extRemoveNotFound {
		if receipt, err := extRemovalReceipt(db, uid, id); err != nil {
			extRespond(c, err)
			return
		} else if receipt != nil && receipt.Name == arg.Name {
			c.JSON(200, gin.H{"removed": true, "name": receipt.Name})
			return
		}
	}
	if e != nil {
		extRespond(c, e)
		return
	}
	if z.Name != arg.Name {
		extRespond(c, extFail(400, "确认域名不匹配。"))
		return
	}
	snap, e := h.removalSnapshot(z)
	if e != nil {
		extRespond(c, e)
		return
	}
	if arg.Revision != snap.Revision {
		extRespond(c, extRemoveChanged)
		return
	}
	// TTL history isn't available from the current parent: the owner must
	// affirm that the previous NS/DS TTL expired. Require fresh authoritative
	// proof as well; cached health can NEVER authorize removal.
	release, ok := h.removalLimiter.acquire(uid)
	if !ok {
		extRespond(c, extFail(429, "委派核对暂时繁忙，请稍后重试。"))
		return
	}
	defer release()
	if h.delegationAsk == nil || h.lookup == nil {
		extRespond(c, extFail(503, "暂时无法核对委派。"))
		return
	}
	local := slices.Clone(snap.Nameservers)
	if z.State == "deleting" {
		var previous []string
		if json.Unmarshal([]byte(z.RemovalNameservers), &previous) != nil || len(previous) < 2 || len(previous) > 8 {
			extRespond(c, extRemoveChanged)
			return
		}
		local = append(local, previous...)
	}
	// Old actual NS and current site defaults must both be absent.
	if defaults, e := h.nameservers(); e == nil {
		local = append(local, defaults...)
	}
	probe := delegationProbe{ask: h.delegationAsk, lookup: h.lookup, roots: delegationRoots}
	f := probe.detached(c.Request.Context(), z.Name, local)
	if f.State != "detached" {
		msg := "未能确认父区已经解除委派，请等待 DNS 生效后重试。"
		if f.Reason == "still_delegated" {
			msg = "父区仍指向本站权威 NS。请先切换或移除全部本站 NS。"
		}
		if f.Reason == "parent_ds" {
			msg = "父区仍有 DS 记录。请先在注册商或父区移除 DS 并等待 TTL。"
		}
		if f.Reason == "replacement_unconfirmed" {
			msg = "尚未确认新的权威服务器能正确托管该域名，请先检查新 NS。"
		}
		extRespond(c, extFail(409, msg))
		return
	}
	checked := time.Now()
	// Commit durable deletion intent before any provider mutation. Lock the
	// same DB row used by record modifications and re-read the exact version.
	e = db.Transaction(func(tx *gorm.DB) error {
		current, e := h.removalZone(tx, uid, id, true)
		if e != nil {
			return e
		}
		fresh, e := h.removalSnapshot(current)
		if e != nil {
			return e
		}
		if fresh.Revision != snap.Revision || current.Name != z.Name || current.Marker != z.Marker {
			return extRemoveChanged
		}
		if time.Since(checked) > 8*time.Second {
			return extFail(409, "委派核对已过期，请重新核对。")
		}
		ns, _ := json.Marshal(snap.Nameservers)
		return tx.Model(&current).Updates(map[string]any{
			"state": "deleting", "removal_nameservers": string(ns), "removal_revision": snap.Revision,
			"removal_started_at": time.Now().UTC(),
		}).Error
	})
	if e != nil {
		extRespond(c, e)
		return
	}
	// Once intent is persisted, record edits and new onboarding of this
	// namespace are blocked. Only readback of actual absence releases it.
	e = db.Transaction(func(tx *gorm.DB) error {
		current, e := h.removalZone(tx, uid, id, true)
		if e != nil {
			return e
		}
		if current.State != "deleting" || current.RemovalRevision != snap.Revision || current.Marker != z.Marker || current.Name != z.Name {
			return extRemoveChanged
		}
		fresh, e := h.removalSnapshot(current)
		if e != nil {
			return e
		}
		if fresh.Revision != snap.Revision {
			return extRemoveChanged
		}
		if time.Since(checked) > 8*time.Second {
			return extRemoveUncertain
		}
		if fresh.ZonePresent {
			info, e := h.pdns.GetZoneInfo(current.Name)
			if e != nil || !extCheckZone(info, current) {
				return extRemoveUncertain
			}
			scoped, e := h.pdns.WithChildClaim(current.Name, info.Account, fresh.Nameservers)
			if e != nil {
				return extRemoveChanged
			}
			// No speculative retry on transport failure. The scoped client
			// rechecks account and apex NS immediately before deletion.
			_ = scoped.DeleteZone(current.Name)
			if _, e = h.pdns.GetZoneInfo(current.Name); !powerdns.IsNotFound(e) {
				return extRemoveUncertain
			}
		}
		receipt := models.ExternalDomainRemoval{DomainID: id, UserID: uid, Name: current.Name, CompletedAt: time.Now().UTC()}
		if e := tx.Create(&receipt).Error; e != nil {
			return e
		}
		if e := tx.Where("user_id=? AND name=?", uid, current.Name).Delete(&models.ExternalDomainClaim{}).Error; e != nil {
			return e
		}
		r := tx.Where("id=? AND user_id=? AND state='deleting'", id, uid).Delete(&models.ExternalDomain{})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return extRemoveUncertain
		}
		return nil
	})
	if e != nil {
		// A concurrent identical invocation might already have finalized.
		if r, err := extRemovalReceipt(db, uid, id); err == nil && r != nil && r.Name == arg.Name {
			c.JSON(200, gin.H{"removed": true, "name": r.Name})
			return
		}
		extRespond(c, e)
		return
	}
	c.JSON(200, gin.H{"removed": true, "name": z.Name})
}
