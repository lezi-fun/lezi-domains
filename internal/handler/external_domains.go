package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

const extSetting = "allow_external_domains"

type ExternalDomainHandler struct {
	db              *gorm.DB
	cfg             *config.Config
	pdns            *powerdns.Client
	lookup          extLookup
	flattenLookup   flatLookup
	delegationCache *delegationHealthCache
	delegationAsk   delegationAsk
	removalLimiter  *externalRemovalLimiter
}

func NewExternalDomainHandler(db *gorm.DB, cfg *config.Config) *ExternalDomainHandler {
	return &ExternalDomainHandler{db: db, cfg: cfg, pdns: powerdns.NewClientWithTSIG(cfg.PowerDNS.APIURL, cfg.PowerDNS.APIKey, cfg.PowerDNS.TSIGKeyName), lookup: extPublicLookup(), flattenLookup: tlsFlatLookup, delegationCache: newDelegationHealthCache(), delegationAsk: delegationWireAsk, removalLimiter: newExternalRemovalLimiter()}
}

// Never mutate the shared transport or issue a registrar/PowerDNS write after
// the member disconnects. A lost response is reconciled from the stored plan
// and ownership marker, not by continuing work without a request.
func (h *ExternalDomainHandler) forRequest(c *gin.Context) (*ExternalDomainHandler, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	c.Request = c.Request.WithContext(ctx)
	clone := *h
	clone.pdns = h.pdns.WithContext(ctx)
	return &clone, cancel
}

func (h *ExternalDomainHandler) Register(r *gin.RouterGroup) {
	g := r.Group("/external-domains")
	g.GET("", h.List)
	g.GET("/status", h.Status)
	g.POST("/claims", h.Start)
	g.POST("/claims/:id/preview", h.Preview)
	g.POST("/claims/:id/confirm", h.Confirm)
	g.GET("/:domainId/records", h.ListRecords)
	g.GET("/:domainId/delegation-health", h.DelegationHealth)
	g.GET("/:domainId/removal-info", h.RemovalInfo)
	g.DELETE("/:domainId", h.Remove)
	g.POST("/:domainId/records", h.CreateRRset)
	g.PUT("/:domainId/records", h.UpdateRRset)
	g.DELETE("/:domainId/records", h.DeleteRRset)
}

type extFailure struct {
	code int
	text string
}

func (f extFailure) Error() string     { return f.text }
func extFail(code int, s string) error { return extFailure{code, s} }
func extRespond(c *gin.Context, e error) {
	var f extFailure
	if errors.As(e, &f) {
		c.JSON(f.code, gin.H{"error": f.text})
	} else {
		c.JSON(503, gin.H{"error": "无法确认托管服务状态，请核对后重试。"})
	}
}
func extActor(c *gin.Context) (uint, bool) {
	id, ok := middleware.GetUserID(c)
	if !ok || id == 0 {
		c.JSON(401, gin.H{"error": "请先登录。"})
		return 0, false
	}
	return id, true
}
func extBody(c *gin.Context, out any) bool {
	b := http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	d := json.NewDecoder(b)
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(&struct{}{}) != io.EOF {
		c.JSON(400, gin.H{"error": "请求内容无效或过大。"})
		return false
	}
	return true
}
func (h *ExternalDomainHandler) allowed(db *gorm.DB) bool {
	return models.GetSettingValue(db, extSetting, "false") == "true"
}
func (h *ExternalDomainHandler) gate(c *gin.Context) bool {
	if !h.allowed(h.db.WithContext(c.Request.Context())) {
		c.JSON(403, gin.H{"error": "管理员尚未开放新的外部域名接入。"})
		return false
	}
	return true
}
func extID(c *gin.Context, param string) (uint, bool) {
	n, e := strconv.ParseUint(c.Param(param), 10, 32)
	if e != nil || n == 0 {
		c.JSON(404, gin.H{"error": "未找到。"})
		return 0, false
	}
	return uint(n), true
}
func (h *ExternalDomainHandler) nameservers() ([]string, error) {
	ns, e := normalizeNameservers(h.cfg.DNS.DefaultNameservers())
	if e != nil || len(ns) < 2 || len(ns) > 8 {
		return nil, extFail(503, "站点未配置有效的权威 NS。")
	}
	return ns, nil
}
func extReserved(tx *gorm.DB, n string) error {
	// Go check also works in SQLite tests. PostgreSQL migration 45 serializes
	// concurrent INSERTs on both namespaces via two DB triggers.
	var cnt int64
	if e := tx.Model(&models.RootDomain{}).Where("lower(rtrim(domain,'.')) = ? OR ? LIKE '%.' || replace(replace(replace(lower(rtrim(domain,'.')), '!', '!!'),'%', '!%'),'_', '!_') ESCAPE '!' OR lower(rtrim(domain,'.')) LIKE ?", n, n, "%."+n).Count(&cnt).Error; e != nil {
		return e
	}
	if cnt != 0 {
		return extFail(409, "该域名与站点管理的后缀重叠。")
	}
	// A verified child must never shadow another hosted parent (or vice
	// versa). Sibling zones do not overlap. The existing PostgreSQL trigger
	// repeats this check under its namespace lock at INSERT to cover races.
	if e := tx.Model(&models.ExternalDomain{}).Where("name IN ? OR name LIKE ?", extParents(n), "%."+n).Count(&cnt).Error; e != nil {
		return e
	}
	if cnt != 0 {
		return extFail(409, "该域名与已托管的区域重叠，请检查父域或子域的托管设置。")
	}
	return nil
}

type extZoneView struct {
	models.ExternalDomain
	DelegationTarget string `json:"delegation_target"`
}

func extZoneDTO(z models.ExternalDomain) extZoneView { return extZoneView{z, extDelegation(z.Name)} }
func extClaimDTO(x models.ExternalDomainClaim) gin.H {
	return gin.H{"id": x.ID, "name": x.Name, "delegation_target": extDelegation(x.Name), "txt_name": "_lezi-verify." + x.Name, "txt_value": x.Token, "expires_at": x.ExpiresAt}
}
func (h *ExternalDomainHandler) List(c *gin.Context) {
	uid, ok := extActor(c)
	if !ok {
		return
	}
	db := h.db.WithContext(c.Request.Context())
	var zones []models.ExternalDomain
	// The portfolio needs metadata, not verification tokens, private import plans,
	// or per-zone authority reads. Existing zones stay visible with intake off.
	if db.Select("id", "name", "state", "created_at", "updated_at").Where("user_id=?", uid).Order("name").Find(&zones).Error != nil {
		extRespond(c, errors.New("database"))
		return
	}
	zoneRows := make([]extZoneView, 0, len(zones))
	for _, z := range zones {
		zoneRows = append(zoneRows, extZoneDTO(z))
	}
	c.Header("Cache-Control", "private, no-store")
	if c.Query("view") == "inventory" {
		c.JSON(200, gin.H{"enabled": h.allowed(db), "domains": zoneRows})
		return
	}
	var claims []models.ExternalDomainClaim
	if db.Where("user_id=? AND expires_at>?", uid, time.Now().UTC()).Order("id").Find(&claims).Error != nil {
		extRespond(c, errors.New("database"))
		return
	}
	rows := []gin.H{}
	for _, q := range claims {
		rows = append(rows, extClaimDTO(q))
	}
	ns, _ := h.nameservers()
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"enabled": h.allowed(db), "domains": zoneRows, "claims": rows, "nameservers": ns})
}
func (h *ExternalDomainHandler) Start(c *gin.Context) {
	uid, ok := extActor(c)
	if !ok || !h.gate(c) {
		return
	}
	var arg struct {
		Name string `json:"name"`
	}
	if !extBody(c, &arg) {
		return
	}
	name, ok := extName(arg.Name)
	if !ok {
		c.JSON(400, gin.H{"code": "invalid_dns_zone", "error": "请输入你拥有的公开域名或子域名，不要包含网址、通配符或公共后缀。"})
		return
	}
	if _, e := h.nameservers(); e != nil {
		extRespond(c, e)
		return
	}
	now := time.Now().UTC()
	token, e := extToken()
	if e != nil {
		extRespond(c, e)
		return
	}
	var claim models.ExternalDomainClaim
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var u models.User
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&u, uid).Error; e != nil {
			return e
		}
		if e := extReserved(tx, name); e != nil {
			return e
		}
		var zone models.ExternalDomain
		if e := tx.Where("name=?", name).First(&zone).Error; e == nil && (zone.UserID != uid || zone.State != "preparing") {
			return extFail(409, "域名已被托管或占用。")
		} else if e != nil && !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		// Only replace an expired claim. A second account cannot reserve a name by
		// requesting a token; unique ownership begins after DNS proof.
		if e := tx.Where("user_id=? AND expires_at<=?", uid, now).Delete(&models.ExternalDomainClaim{}).Error; e != nil {
			return e
		}
		e := tx.Where("user_id=? AND name=?", uid, name).First(&claim).Error
		if e == nil {
			return nil
		}
		if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		var n int64
		if e := tx.Model(&models.ExternalDomainClaim{}).Where("user_id=?", uid).Count(&n).Error; e != nil {
			return e
		}
		if n >= 8 {
			return extFail(429, "待验证域名过多，请稍后重试。")
		}
		claim = models.ExternalDomainClaim{UserID: uid, Name: name, Token: "lezi-domain=" + token, ExpiresAt: now.Add(30 * time.Minute), NextCheck: now, NextConfirm: now, PreviewUntil: now}
		return tx.Create(&claim).Error
	})
	if err != nil {
		extRespond(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(201, extClaimDTO(claim))
}
func (h *ExternalDomainHandler) claim(c *gin.Context, uid, id uint, preview bool) (models.ExternalDomainClaim, error) {
	var q models.ExternalDomainClaim
	now := time.Now().UTC()
	e := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND user_id=? AND expires_at>?", id, uid, now).First(&q).Error; e != nil {
			return extFail(404, "验证请求不存在或已过期。")
		}
		if preview && q.NextCheck.After(now) || !preview && q.NextConfirm.After(now) {
			return extFail(429, "刚检查过，请稍后重试。")
		}
		if !preview && (q.Preview == "" || !q.PreviewUntil.After(now)) {
			return extFail(409, "请重新扫描并预览记录。")
		}
		// Separate preview and confirm are not forced to wait; both require proof.
		if preview {
			return tx.Model(&q).Update("next_check", now.Add(30*time.Second)).Error
		}
		return tx.Model(&q).Update("next_confirm", now.Add(10*time.Second)).Error
	})
	return q, e
}

var extSlots = make(chan struct{}, 8)

func extSlot(c *gin.Context) bool {
	select {
	case extSlots <- struct{}{}:
		return true
	default:
		c.JSON(429, gin.H{"error": "验证服务正忙，请稍后再试。"})
		return false
	}
}
func (h *ExternalDomainHandler) Preview(c *gin.Context) {
	uid, ok := extActor(c)
	if !ok || !h.gate(c) {
		return
	}
	id, ok := extID(c, "id")
	if !ok || !extSlot(c) {
		return
	}
	defer func() { <-extSlots }()
	q, e := h.claim(c, uid, id, true)
	if e != nil {
		extRespond(c, e)
		return
	}
	ctx := c.Request.Context()
	if !extProve(ctx, h.lookup, q.Name, q.Token) {
		c.JSON(409, gin.H{"error": "公开 DNS 尚未返回本次验证 TXT。"})
		return
	}
	var p externalPreview
	var pending models.ExternalDomain
	er := h.db.WithContext(ctx).Where("user_id=? AND name=? AND state=?", uid, q.Name, "preparing").First(&pending).Error
	if er == nil {
		p = externalPreview{Warnings: []string{"resume"}, DS: "unknown"}
		if json.Unmarshal([]byte(pending.ImportPlan), &p.Records) != nil {
			extRespond(c, extInvalid)
			return
		}
	} else if errors.Is(er, gorm.ErrRecordNotFound) {
		p, e = extDiscover(ctx, h.lookup, q.Name)
		if e != nil {
			extRespond(c, e)
			return
		}
	} else {
		extRespond(c, er)
		return
	}
	data, e := json.Marshal(p)
	if e != nil || len(data) > 64<<10 {
		extRespond(c, extFail(422, "发现的记录过多，需要管理员协助迁移。"))
		return
	}
	now := time.Now().UTC()
	until := now.Add(10 * time.Minute)
	if until.After(q.ExpiresAt) {
		until = q.ExpiresAt
	}
	res := h.db.WithContext(ctx).Model(&q).Where("user_id=? AND token=? AND expires_at>?", uid, q.Token, now).Updates(map[string]any{"preview": string(data), "preview_until": until})
	if res.Error != nil || res.RowsAffected != 1 {
		extRespond(c, extFail(409, "验证已过期，请重新发起。"))
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"name": q.Name, "records": p.Records, "warnings": p.Warnings, "ds": p.DS, "revision": extHash(string(data)), "expires_at": until})
}
func (h *ExternalDomainHandler) Confirm(c *gin.Context) {
	h, cancel := h.forRequest(c)
	defer cancel()
	uid, ok := extActor(c)
	if !ok || !h.gate(c) {
		return
	}
	id, ok := extID(c, "id")
	if !ok {
		return
	}
	var arg struct {
		Revision string   `json:"revision"`
		Name     string   `json:"confirm_name"`
		Selected []string `json:"selected"`
	}
	if !extBody(c, &arg) {
		return
	}
	if len(arg.Selected) > extMaxSets || arg.Selected == nil || len(arg.Revision) != 64 {
		extRespond(c, extFail(400, "请明确选择需要导入的记录。"))
		return
	}
	if !extSlot(c) {
		return
	}
	defer func() { <-extSlots }()
	q, e := h.claim(c, uid, id, false)
	if e != nil {
		extRespond(c, e)
		return
	}
	if q.Name != arg.Name || extHash(q.Preview) != arg.Revision {
		extRespond(c, extFail(409, "预览或域名不匹配，请重新扫描。"))
		return
	}
	if !extProve(c.Request.Context(), h.lookup, q.Name, q.Token) {
		extRespond(c, extFail(409, "所有权验证已失效；没有更改委派。"))
		return
	}
	ns, e := h.nameservers()
	if e != nil {
		extRespond(c, e)
		return
	}
	marker, e := extToken()
	if e != nil {
		extRespond(c, e)
		return
	}
	var p externalPreview
	if json.Unmarshal([]byte(q.Preview), &p) != nil {
		extRespond(c, extInvalid)
		return
	}
	selected := map[string]bool{}
	for _, r := range arg.Selected {
		selected[r] = true
	}
	sets := []ExternalRRset{}
	for _, r := range p.Records {
		if selected[r.Revision] {
			sets = append(sets, r)
			delete(selected, r.Revision)
		}
	}
	if len(selected) > 0 || len(arg.Selected) != len(sets) {
		extRespond(c, extFail(409, "选项不是当前预览中的记录。"))
		return
	}
	plan, _ := json.Marshal(sets)
	var z models.ExternalDomain
	e = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var u models.User
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&u, uid).Error; e != nil {
			return e
		}
		if !h.allowed(tx) {
			return extFail(403, "新接入已关闭。")
		}
		if e := extReserved(tx, q.Name); e != nil {
			return e
		}
		var fresh models.ExternalDomainClaim
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND user_id=? AND expires_at>? AND preview_until>?", q.ID, uid, time.Now().UTC(), time.Now().UTC()).First(&fresh).Error; e != nil || fresh.Preview != q.Preview || fresh.Token != q.Token {
			return extFail(409, "预览已失效。")
		}
		e := tx.Where("name=?", q.Name).First(&z).Error
		if e == nil {
			if z.UserID != uid {
				return extFail(409, "域名已被托管。")
			}
			if z.State == "preparing" && z.ImportPlan != string(plan) {
				return extFail(409, "请重新预览并完整确认首次已提交的记录。")
			}
			return nil
		}
		if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		var count int64
		if e = tx.Model(&models.ExternalDomain{}).Where("user_id=?", uid).Count(&count).Error; e != nil {
			return e
		}
		if count >= 20 {
			return extFail(429, "免费外部域名数量已达上限。")
		}
		// Never adopt an unrelated pre-existing PowerDNS zone, even after real TXT proof.
		if _, e := h.pdns.GetZoneInfo(q.Name); e == nil {
			return extFail(409, "该权威区已存在，请联系管理员。")
		} else if !powerdns.IsNotFound(e) {
			return extFail(502, "无法核对权威服务器中的区域。")
		}
		// An out-of-band authoritative parent need not have a database row.
		// Provisioning a child there could silently mask its existing data.
		// Check only metadata for this zone's ancestors, never list all zones.
		for _, parent := range extParents(q.Name) {
			if _, err := h.pdns.GetZoneInfo(parent); err == nil {
				return extFail(409, "上级权威区已在本站托管，请联系管理员核对委派。")
			} else if !powerdns.IsNotFound(err) {
				return extFail(502, "未能核对上级权威区，请稍后重试。")
			}
		}
		z = models.ExternalDomain{UserID: uid, Name: q.Name, State: "preparing", Marker: extCompactMarker("feok-ext-" + marker), ImportPlan: string(plan)}
		if e = tx.Create(&z).Error; e != nil {
			return extFail(409, "域名已被占用或命名空间冲突。")
		}
		return nil
	})
	if e != nil {
		extRespond(c, e)
		return
	}
	// Durable reservation and the original plan survive a lost response. A retry
	// only reconciles that plan on a zone with the exact private ownership marker.
	e = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&z, z.ID).Error; e != nil {
			return e
		}
		if z.UserID != uid {
			return extFail(403, "没有权限。")
		}
		if z.State == "ready" {
			return nil
		}
		if z.State != "preparing" {
			return extFail(409, "该托管区域的删除结果仍待确认。")
		}
		if !h.allowed(tx) {
			return extFail(403, "新接入已关闭。")
		}
		var saved []ExternalRRset
		if json.Unmarshal([]byte(z.ImportPlan), &saved) != nil {
			return extInvalid
		}
		if err := h.provision(z, ns, saved); err != nil {
			return err
		}
		if e := tx.Model(&z).Updates(map[string]any{"state": "ready", "import_plan": ""}).Error; e != nil {
			return e
		}
		return tx.Delete(&models.ExternalDomainClaim{}, q.ID).Error
	})
	if e != nil {
		extRespond(c, e)
		return
	}
	z.State = "ready"
	c.JSON(200, gin.H{"domain": extZoneDTO(z), "nameservers": ns, "delegation_changed": false})
}
func extCheckZone(v *powerdns.Zone, z models.ExternalDomain) bool {
	return v != nil && strings.EqualFold(strings.TrimSuffix(v.Name, "."), z.Name) && z.Marker != "" && (v.Account == z.Marker || v.Account == extCompactMarker(z.Marker))
}

// The user records can be empty; SOA and the apex NS, supplied automatically by
// the authoritative backend, still have to be present before we mark a zone ready.
func extCheckAuthority(name string, z *powerdns.Zone, ns []string) bool {
	if z == nil || !sameNameservers(ns, extZoneNS(name, z)) {
		return false
	}
	for _, s := range z.RRsets {
		if s.Type != "SOA" || !strings.EqualFold(s.Name, name+".") {
			continue
		}
		if len(s.Records) != 1 || s.Records[0].Disabled {
			return false
		}
		fields := strings.Fields(s.Records[0].Content)
		if len(fields) != 7 {
			return false
		}
		// SOA mname, rname and five unsigned 32-bit time/serial values.
		for _, field := range fields[2:] {
			if _, e := strconv.ParseUint(field, 10, 32); e != nil {
				return false
			}
		}
		return fields[0] != "." && fields[1] != "."
	}
	return false
}

func (h *ExternalDomainHandler) provision(z models.ExternalDomain, ns []string, desired []ExternalRRset) error {
	info, e := h.pdns.GetZoneInfo(z.Name)
	createUncertain := false
	if powerdns.IsNotFound(e) {
		marker := extCompactMarker(z.Marker)
		if marker == "" || len(marker) > 40 {
			return extFail(409, "该区域的归属标记不兼容，请联系管理员核对。")
		}
		// A failure response can arrive after the backend committed the POST.
		// Read back exactly once; never repair an unmarked or differently marked zone.
		createUncertain = h.pdns.CreateExternalZone(z.Name, marker, ensureCanonicalNS(ns)) != nil
	} else if e != nil {
		return e
	} else if !extCheckZone(info, z) {
		return extFail(409, "该权威区不属于本次申请，已停止。")
	}
	zone, e := h.pdns.GetZone(z.Name)
	if e != nil {
		if createUncertain {
			return extFail(502, "建区结果尚未确认，请核对后重试，不要切换 NS。")
		}
		return extFail(502, "未能确认区域，请勿切换 NS。")
	}
	if !extCheckZone(zone, z) {
		return extFail(409, "权威区标记不匹配，请联系管理员核对，不要切换 NS。")
	}
	if !extCheckAuthority(z.Name, zone, ns) {
		return extFail(502, "未能确认权威区的 SOA 和 NS，请勿切换 NS。")
	}
	if h.pdns.TSIGKeyName != "" {
		if e = h.pdns.ActivateTSIGKey(z.Name, h.pdns.TSIGKeyName); e != nil {
			return extFail(502, "从服务器同步配置尚未确认。")
		}
	}
	var need []powerdns.RRset
	for _, r := range desired {
		v, state := extFind(z.Name, zone, r.Name, r.Type)
		if state == "missing" {
			if err := extConflictingRecord(z.Name, zone, r); err != nil {
				return err
			}
			need = append(need, r.pdns(z.Name))
			continue
		}
		if state != "ok" || v.Revision != r.Revision {
			return extFail(409, "权威服务器已有不同的记录，已停止覆盖。")
		}
	}
	if len(need) > 0 {
		if e = h.pdns.ReplaceExternalSets(z.Name, need); e != nil {
			return extFail(502, "导入结果尚未确认，请重新预览后重试。")
		}
	}
	read, e := h.pdns.GetZone(z.Name)
	if e != nil || !extCheckZone(read, z) {
		return extFail(502, "未能确认区域，请勿切换 NS。")
	}
	for _, r := range desired {
		v, state := extFind(z.Name, read, r.Name, r.Type)
		if state != "ok" || v.Revision != r.Revision {
			return extFail(502, "未能确认导入的记录，请勿切换 NS。")
		}
	}
	// Confirm the published authoritative NS RRset as well as imported records.
	if !extCheckAuthority(z.Name, read, ns) {
		return extFail(502, "未能确认权威区的 SOA 和 NS，请勿切换 NS。")
	}
	return nil
}

// Never tell a member to switch to current site defaults for an older zone.
// Read this zone's actual authoritative records, not the deployment config.
func extZoneNS(name string, z *powerdns.Zone) []string {
	found := []string{}
	for _, s := range z.RRsets {
		if strings.EqualFold(s.Name, name+".") && s.Type == "NS" {
			for _, v := range s.Records {
				if !v.Disabled {
					found = append(found, v.Content)
				}
			}
		}
	}
	ns, err := normalizeNameservers(found)
	if err != nil || len(ns) < 2 || len(ns) > 8 {
		return []string{}
	}
	return ns
}
func extFind(zone string, z *powerdns.Zone, name, t string) (ExternalRRset, string) {
	for _, s := range z.RRsets {
		if strings.EqualFold(s.Name, extFQ(name, zone)) && s.Type == t {
			v := ExternalRRset{Name: name, Type: t, TTL: s.TTL}
			for _, rr := range s.Records {
				if rr.Disabled {
					return v, "protected"
				}
				v.Values = append(v.Values, rr.Content)
			}
			n, ok := extNormalize(zone, v)
			if !ok {
				return v, "protected"
			}
			return n, "ok"
		}
	}
	return ExternalRRset{}, "missing"
}
func (h *ExternalDomainHandler) withZone(c *gin.Context, lock bool, fn func(*gorm.DB, models.ExternalDomain, *powerdns.Zone) error) error {
	uid, ok := middleware.GetUserID(c)
	if !ok || uid == 0 {
		return extFail(401, "请先登录。")
	}
	num, e := strconv.ParseUint(c.Param("domainId"), 10, 32)
	if e != nil || num == 0 {
		return extFail(404, "未找到托管域名。")
	}
	return h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var z models.ExternalDomain
		db := tx
		if lock {
			db = tx.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if e := db.Where("id=? AND user_id=? AND state=?", num, uid, "ready").First(&z).Error; e != nil {
			return extFail(404, "未找到可操作的本人托管域名。")
		}
		zone, e := h.pdns.GetZone(z.Name)
		if e != nil {
			return extFail(502, "未能读取权威区。")
		}
		if !extCheckZone(zone, z) {
			return extFail(409, "权威区已变化，已停止操作。")
		}
		return fn(tx, z, zone)
	})
}
func (h *ExternalDomainHandler) ListRecords(c *gin.Context) {
	h, cancel := h.forRequest(c)
	defer cancel()
	var records = []ExternalRRset{}
	var domain models.ExternalDomain
	hidden := 0
	var alias extAliasCapability
	var flattened *flatView
	ns := []string{}
	e := h.withZone(c, false, func(tx *gorm.DB, z models.ExternalDomain, v *powerdns.Zone) error {
		domain = z
		state, err := readFlat(z)
		if err != nil {
			return err
		}
		if state != nil {
			actual, err := flatSnapshot(z, v)
			view := flatDescribe(state, actual, err == nil, time.Now().UTC())
			flattened = &view
			records = append(records, state.Intent)
		}
		alias = h.apexAliasCapability(v)
		policy := strings.ToLower(strings.TrimSpace(h.cfg.PowerDNS.HostedApexAlias))
		if state != nil && (policy == "" || policy == "auto" || policy == "confirmed") && h.signedFlattenReady(v) {
			alias = extAliasCapability{Available: true, Mode: "managed"}
		}
		ns = extZoneNS(z.Name, v)
		for _, s := range v.RRsets {
			abs := strings.ToLower(strings.TrimSuffix(s.Name, "."))
			name := "@"
			if abs != z.Name {
				if !strings.HasSuffix(abs, "."+z.Name) {
					continue
				}
				name = strings.TrimSuffix(abs, "."+z.Name)
			}
			if s.Type == "SOA" || s.Type == "NS" || state != nil && name == "@" && (s.Type == "ALIAS" || s.Type == "A" || s.Type == "AAAA") {
				continue
			}
			r, state := extFind(z.Name, v, name, s.Type)
			if state == "ok" {
				records = append(records, r)
			} else {
				hidden++
			}
		}
		sort.Slice(records, func(i, j int) bool { return records[i].Name+records[i].Type < records[j].Name+records[j].Type })
		return nil
	})
	if e != nil {
		extRespond(c, e)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"records": records, "domain": extZoneDTO(domain), "protected_sets": hidden, "nameservers": ns, "apex_alias": alias, "apex_flatten": flattened})
}
func (h *ExternalDomainHandler) CreateRRset(c *gin.Context) { h.changeRecord(c, "create") }
func (h *ExternalDomainHandler) UpdateRRset(c *gin.Context) { h.changeRecord(c, "update") }
func (h *ExternalDomainHandler) DeleteRRset(c *gin.Context) { h.changeRecord(c, "delete") }
func (h *ExternalDomainHandler) changeRecord(c *gin.Context, mode string) {
	h, cancel := h.forRequest(c)
	defer cancel()
	var req ExternalRRset
	if !extBody(c, &req) {
		return
	}
	var stageID uint
	var stagedRev string
	e := h.withZone(c, true, func(tx *gorm.DB, z models.ExternalDomain, zone *powerdns.Zone) error {
		oldRev := req.Revision
		// The UI and API may spell this CNAME; a real CNAME is never
		// written at an apex. Expose the actual ALIAS type on readback.
		if strings.EqualFold(req.Type, "CNAME") && strings.TrimSpace(req.Name) == "@" {
			req.Type = "ALIAS"
		}
		if mode == "delete" {
			n, ok := extOwner(req.Name, z.Name)
			if !ok {
				return extInvalid
			}
			req.Name = n
			req.Type = strings.ToUpper(req.Type)
		} else {
			n, ok := extNormalize(z.Name, req)
			if !ok {
				return extFail(422, "记录名、类型、TTL 或记录值无效。")
			}
			req = n
		}
		s, err := readFlat(z)
		if err != nil {
			return err
		}
		if req.Name == "@" {
			if req.Type == "ALIAS" && (s != nil || mode != "delete" && zone.DNSSECStatusKnown && zone.DNSsec && h.signedFlattenReady(zone)) {
				if mode == "create" && len(zone.RRsets) >= extMaxSets+1 {
					return extFail(422, "记录集数量已达上限。")
				}
				stagedRev, err = h.stageFlat(tx, z, zone, s, req, mode, oldRev)
				if err == nil {
					stageID = z.ID
				}
				return err
			}
			if s != nil && (req.Type == "A" || req.Type == "AAAA" || req.Type == "CNAME" || req.Type == "ALIAS" || req.Type == "LUA" || req.Type == "DNAME") {
				return extFail(409, "根域地址由别名管理，请编辑或删除根域别名；不会覆盖。")
			}
		}
		if mode != "delete" && req.Type == "ALIAS" {
			cap := h.apexAliasCapability(zone)
			if !cap.Available {
				return extFail(422, cap.description())
			}
			if cap.Mode != "native" {
				return extFail(409, "签名状态已变化，请刷新后重试。")
			}
		}
		prev, state := extFind(z.Name, zone, req.Name, req.Type)
		if mode == "create" {
			if state != "missing" {
				return extFail(409, "记录集已存在，请用更新操作。")
			}
			if len(zone.RRsets) >= extMaxSets+2 {
				return extFail(422, "记录集数量已达上限。")
			}
		} else if state != "ok" || oldRev == "" || prev.Revision != oldRev {
			return extFail(409, "记录已变化或受保护；请刷新后重试。")
		}
		if mode != "delete" {
			if err := extConflictingRecord(z.Name, zone, req); err != nil {
				return err
			}
			if (req.Type == "ALIAS" || req.Type == "CNAME") && extAliasLoop(z.Name, flatWithIntent(zone, z.Name, s), req) {
				return extFail(422, "目标会形成循环，或当前区域的别名链无法安全展开。请选择其他目标。")
			}
		}
		r := req.pdns(z.Name)
		if mode == "delete" {
			r = powerdns.RRset{Name: extFQ(req.Name, z.Name), Type: req.Type, ChangeType: "DELETE"}
		}
		if err := h.pdns.ReplaceExternalSets(z.Name, []powerdns.RRset{r}); err != nil {
			return extFail(502, "写入结果未知，请先刷新核对。")
		}
		v, err := h.pdns.GetZone(z.Name)
		if err != nil || !extCheckZone(v, z) {
			return extFail(502, "未能核对权威区，请先刷新。")
		}
		// Never acknowledge a confirmed alias if an out-of-band authority change
		// altered signing, introduced another address, or made a local loop.
		// Return an uncertain result, not a compensating destructive write.
		if mode != "delete" && req.Type == "ALIAS" && (h.apexAliasCapability(v).Mode != "native" ||
			extConflictingRecord(z.Name, v, req) != nil || extAliasLoop(z.Name, v, req)) {
			return extFail(502, "写入后权威配置已变化，未能确认根域别名。请刷新核对，不要重复提交。")
		}
		after, st := extFind(z.Name, v, req.Name, req.Type)
		if mode == "delete" && st != "missing" || mode != "delete" && (st != "ok" || after.Revision != req.Revision) {
			return extFail(502, "尚未确认权威记录，请先刷新。")
		}
		return nil
	})
	if e == nil && stageID != 0 {
		e = h.flatApply(c.Request.Context(), stageID, stagedRev, time.Now().UTC())
	}
	if e != nil {
		extRespond(c, e)
		return
	}
	c.Status(204)
}

func (h *ExternalDomainHandler) Status(c *gin.Context) {
	uid, ok := extActor(c)
	if !ok {
		return
	}
	var n int64
	if err := h.db.WithContext(c.Request.Context()).Model(&models.ExternalDomain{}).Where("user_id=?", uid).Count(&n).Error; err != nil {
		extRespond(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"has_zones": n > 0})
}
