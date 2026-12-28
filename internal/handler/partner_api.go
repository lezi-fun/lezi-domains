package handler

// 方向 B 合作方 API（Noxc 合作方协议 v2）：合作方服务端以专用服务账号 key
// 调用本站 /api/partner/v1/*，在本站根域名下注册子域名并改 NS 委派。
// 当前合作方 partnerId = lezidomains（Zerexa / nic.fj.kg）。
// 失败响应统一 {success:false, message, <布尔标志>:true}，与协议一致。

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

const (
	// PartnerIDLeziDomains 是本站在合作方（Zerexa）侧的 partnerId。
	PartnerIDLeziDomains   = "lezidomains"
	partnerAPIEnabledKey   = "partner_api_enabled"
	partnerServiceUsername = "partner-lezidomains"
	partnerServiceEmail    = "partner-lezidomains@service.feok.uk"
	// 专用服务账号域名配额：-1 为无限哨兵（合作方配额不限量，
	// 真正的约束是合作方侧结算）。
	partnerServiceQuota = -1
	// points 字段对合作方回的大数（配合 unlimited=true），避免对方
	// 按 points>=cost 判定不足。
	partnerUnlimitedPoints = 999999999
)

type PartnerAPIHandler struct {
	db     *gorm.DB
	cfg    *config.Config
	domain *DomainHandler
}

func NewPartnerAPIHandler(db *gorm.DB, cfg *config.Config, domain *DomainHandler) *PartnerAPIHandler {
	return &PartnerAPIHandler{db: db, cfg: cfg, domain: domain}
}

func partnerFail(c *gin.Context, status int, message string, flags gin.H) {
	body := gin.H{"success": false, "message": message}
	for k, v := range flags {
		body[k] = v
	}
	c.JSON(status, body)
}

func hashPartnerKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (h *PartnerAPIHandler) partnerEnabled() bool {
	return models.GetSettingValue(h.db, partnerAPIEnabledKey, "false") == "true"
}

// PartnerAuthMiddleware 校验专用服务账号 Bearer key。
// 缺 key 401 needApiKey；key 无效/已撤销/账号封禁 403 partnerKeyMismatch；
// 总开关未开 403 partnerDisabled。
func (h *PartnerAPIHandler) PartnerAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		auth := c.GetHeader("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") || strings.TrimSpace(auth[7:]) == "" {
			partnerFail(c, http.StatusUnauthorized, "需要 Bearer API key", gin.H{"needApiKey": true})
			c.Abort()
			return
		}
		key := strings.TrimSpace(auth[7:])
		var record models.PartnerAPIKey
		if err := h.db.Where("key_hash = ?", hashPartnerKey(key)).First(&record).Error; err != nil {
			partnerFail(c, http.StatusForbidden, "该 key 不是合作方专用服务账号的密钥", gin.H{"partnerKeyMismatch": true})
			c.Abort()
			return
		}
		if record.RevokedAt != nil {
			partnerFail(c, http.StatusForbidden, "该 key 已被撤销", gin.H{"partnerKeyMismatch": true})
			c.Abort()
			return
		}
		if !h.partnerEnabled() {
			partnerFail(c, http.StatusForbidden, "合作方接口尚未启用", gin.H{"partnerDisabled": true})
			c.Abort()
			return
		}
		var serviceUser models.User
		if err := h.db.First(&serviceUser, record.ServiceUserID).Error; err != nil || serviceUser.Status != "active" {
			partnerFail(c, http.StatusForbidden, "合作方服务账号不可用", gin.H{"partnerKeyMismatch": true})
			c.Abort()
			return
		}
		now := time.Now()
		h.db.Model(&models.PartnerAPIKey{}).Where("id = ?", record.ID).Update("last_used_at", now)
		c.Set("partner_key", &record)
		c.Set("partner_service_user", &serviceUser)
		c.Next()
	}
}

func partnerContext(c *gin.Context) (*models.PartnerAPIKey, *models.User) {
	key, _ := c.Get("partner_key")
	user, _ := c.Get("partner_service_user")
	return key.(*models.PartnerAPIKey), user.(*models.User)
}

func (h *PartnerAPIHandler) audit(c *gin.Context, action, detail string) {
	key, _ := partnerContext(c)
	log.Printf("partner-api %s key=%s %s %s", key.PartnerID, key.KeyPrefix, action, detail)
}

// Inbound partners may register names only on zones we own. Forwarding a
// partner registration to an outbound registrar would bypass checkout.
func (h *PartnerAPIHandler) localRoots() *gorm.DB {
	return h.db.Where("provider = ? OR provider = ? OR provider IS NULL", "local", "")
}

// activeRoots 返回启用的根域名（priority 降序）。
func (h *PartnerAPIHandler) activeRoots() ([]models.RootDomain, error) {
	var roots []models.RootDomain
	err := h.localRoots().Where("is_active = ?", true).Order("priority DESC, id ASC").Find(&roots).Error
	return roots, err
}

// resolveRoot 按 root 参数找根域名；为空用默认（第一个启用根域名）。
func (h *PartnerAPIHandler) resolveRoot(root string) (*models.RootDomain, error) {
	root = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(root, ".")))
	var rd models.RootDomain
	if root == "" {
		err := h.localRoots().Where("is_active = ?", true).Order("priority DESC, id ASC").First(&rd).Error
		if err != nil {
			return nil, err
		}
		return &rd, nil
	}
	if err := h.localRoots().Where("domain = ?", root).First(&rd).Error; err != nil {
		return nil, err
	}
	return &rd, nil
}

func rootPrice(rd *models.RootDomain) float64 {
	if rd.PricePerYear == nil {
		return 0
	}
	return *rd.PricePerYear
}

// quotaRemaining 服务账号剩余配额（活跃域名数计）。
func (h *PartnerAPIHandler) quotaRemaining(user *models.User) (used int64, remaining int) {
	h.db.Model(&models.Domain{}).Where("user_id = ? AND status = ?", user.ID, "active").Count(&used)
	if user.DomainQuota < 0 {
		return used, -1
	}
	remaining = user.DomainQuota - int(used)
	if remaining < 0 {
		remaining = 0
	}
	return used, remaining
}

func partnerPoints(remaining int) int {
	if remaining < 0 {
		return partnerUnlimitedPoints
	}
	return remaining
}

// Roots GET /api/partner/v1/roots
func (h *PartnerAPIHandler) Roots(c *gin.Context) {
	roots, err := h.activeRoots()
	if err != nil {
		partnerFail(c, http.StatusInternalServerError, "查询后缀失败", nil)
		return
	}
	names := make([]string, 0, len(roots))
	for _, r := range roots {
		names = append(names, r.Domain)
	}
	def := ""
	if len(names) > 0 {
		def = names[0]
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "default": def, "roots": names})
}

var partnerLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
var pureNumericRe = regexp.MustCompile(`^[0-9]+$`)

// validatePartnerLabel 按协议 2.3 + 本站根域名长度规则校验 label，返回问题描述（空=通过）。
func validatePartnerLabel(label string, rd *models.RootDomain) string {
	if label == "" {
		return "请输入子域名"
	}
	if len(label) > 63 {
		return "子域名最多 63 个字符"
	}
	if !partnerLabelRe.MatchString(label) {
		return "只能使用小写字母、数字和连字符，且不能以连字符开头或结尾"
	}
	if len(label) > 1 && pureNumericRe.MatchString(label) {
		return "多字符纯数字子域名不允许"
	}
	if len(label) < rd.MinLength || len(label) > rd.MaxLength {
		return fmt.Sprintf("子域名长度须在 %d–%d 个字符之间", rd.MinLength, rd.MaxLength)
	}
	return ""
}

// Check GET /api/partner/v1/check?label=&root=
func (h *PartnerAPIHandler) Check(c *gin.Context) {
	_, serviceUser := partnerContext(c)
	label := strings.ToLower(strings.TrimSpace(c.Query("label")))
	rd, err := h.resolveRoot(c.Query("root"))
	if err != nil {
		partnerFail(c, http.StatusBadRequest, "根域名未配置或不存在", nil)
		return
	}
	price := rootPrice(rd)
	used, remaining := h.quotaRemaining(serviceUser)
	resp := gin.H{
		"success":         true,
		"available":       false,
		"applyPaused":     false,
		"rootApplyPaused": !rd.IsActive,
		"root":            rd.Domain,
		"fqdn":            label + "." + rd.Domain,
		"status":          "unavailable",
		"cost":            price,
		"short":           len(label) < 3,
		"pool":            "normal",
		"poolLabel":       "普通积分",
		// 本站无积分池：points 回剩余配额，enough 表示配额是否够注册一个。
		"points":         partnerPoints(remaining),
		"unlimited":      remaining < 0,
		"pay":            price,
		"enough":         remaining != 0,
		"nlOnly":         false,
		"partnerHidden":  false,
		"partnerManaged": false,
		"partnerQuota":   gin.H{"quota": serviceUser.DomainQuota, "used": used, "remaining": remaining, "unlimited": remaining < 0},
		"discount":       0,
		"discountValid":  false,
		"via":            "partner-api",
	}
	if c.Query("discountCode") != "" {
		resp["message"] = "本站合作方接口不支持优惠码"
		c.JSON(http.StatusOK, resp)
		return
	}
	if !rd.IsActive {
		resp["message"] = "该后缀已暂停新申请"
		c.JSON(http.StatusOK, resp)
		return
	}
	if msg := validatePartnerLabel(label, rd); msg != "" {
		resp["message"] = msg
		c.JSON(http.StatusOK, resp)
		return
	}
	if isBlacklisted(h.db, label) {
		resp["message"] = "该子域名为保留名"
		resp["reserved"] = true
		c.JSON(http.StatusOK, resp)
		return
	}
	var existing models.Domain
	if err := h.db.Where("full_domain = ?", label+"."+rd.Domain).First(&existing).Error; err == nil {
		resp["message"] = "该子域名已被注册"
		resp["status"] = "taken"
		c.JSON(http.StatusOK, resp)
		return
	}
	// remaining=-1 为无限哨兵，不能用 <=0 判定（会把无限误报配额已满）。
	if remaining == 0 {
		resp["message"] = "合作方服务账号配额已满"
		c.JSON(http.StatusOK, resp)
		return
	}
	resp["available"] = true
	resp["status"] = "available"
	resp["message"] = "可以注册"
	c.JSON(http.StatusOK, resp)
}

type partnerRegisterRequest struct {
	Label        string `json:"label"`
	Root         string `json:"root"`
	Note         string `json:"note"`
	DiscountCode string `json:"discountCode"`
}

// Register POST /api/partner/v1/domains
func (h *PartnerAPIHandler) Register(c *gin.Context) {
	key, serviceUser := partnerContext(c)
	var req partnerRegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		partnerFail(c, http.StatusBadRequest, "请求体不是合法 JSON", nil)
		return
	}
	label := strings.ToLower(strings.TrimSpace(req.Label))
	if req.DiscountCode != "" {
		partnerFail(c, http.StatusBadRequest, "本站合作方接口不支持优惠码", gin.H{"discountInvalid": true, "pool": "normal"})
		return
	}
	rd, err := h.resolveRoot(req.Root)
	if err != nil {
		partnerFail(c, http.StatusBadRequest, "根域名未配置或不存在", nil)
		return
	}
	if !rd.IsActive {
		partnerFail(c, http.StatusForbidden, "该后缀已暂停新申请", gin.H{"rootApplyPaused": true, "root": rd.Domain})
		return
	}
	if msg := validatePartnerLabel(label, rd); msg != "" {
		partnerFail(c, http.StatusBadRequest, msg, nil)
		return
	}
	if isBlacklisted(h.db, label) {
		partnerFail(c, http.StatusConflict, "该子域名为保留名", gin.H{"reserved": true})
		return
	}
	note := req.Note
	if len([]rune(note)) > 300 {
		note = string([]rune(note)[:300])
	}
	fullDomain := label + "." + rd.Domain

	var softDeleted models.Domain
	hasSoftDeleted := h.db.Unscoped().
		Where("full_domain = ? AND deleted_at IS NOT NULL", fullDomain).
		First(&softDeleted).Error == nil

	var domain models.Domain
	err = h.db.Transaction(func(tx *gorm.DB) error {
		now := timeutil.Now()
		// 锁服务账号行并权威复核配额，防并发超额。
		var txUser models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&txUser, serviceUser.ID).Error; err != nil {
			return err
		}
		var activeCount int64
		if err := tx.Model(&models.Domain{}).
			Where("user_id = ? AND status = ?", serviceUser.ID, "active").
			Count(&activeCount).Error; err != nil {
			return err
		}
		if txUser.DomainQuota >= 0 && int(activeCount) >= txUser.DomainQuota {
			return errQuotaExceeded
		}
		if hasSoftDeleted {
			updates := map[string]interface{}{
				"user_id":                 serviceUser.ID,
				"root_domain_id":          rd.ID,
				"subdomain":               label,
				"status":                  "active",
				"registered_at":           now,
				"expires_at":              now.AddDate(1, 0, 0),
				"auto_renew":              false,
				"nameservers":             rd.Nameservers,
				"use_default_nameservers": rd.UseDefaultNameservers,
				"dns_synced":              false,
				"dns_sync_error":          nil,
				"first_failed_at":         nil,
				"first_ssl_failed_at":     nil,
				"suspended_at":            nil,
				"suspend_reason":          nil,
				"partner_id":              key.PartnerID,
				"partner_note":            note,
				"deleted_at":              nil,
			}
			if err := tx.Unscoped().Model(&softDeleted).Updates(updates).Error; err != nil {
				return err
			}
			domain = softDeleted
		} else {
			domain = models.Domain{
				UserID:                serviceUser.ID,
				RootDomainID:          rd.ID,
				Subdomain:             label,
				FullDomain:            fullDomain,
				Status:                "active",
				RegisteredAt:          now,
				ExpiresAt:             now.AddDate(1, 0, 0),
				Nameservers:           rd.Nameservers,
				UseDefaultNameservers: rd.UseDefaultNameservers,
				PartnerID:             key.PartnerID,
				PartnerNote:           note,
			}
			if err := tx.Create(&domain).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&models.RootDomain{}).Where("id = ?", rd.ID).
			UpdateColumn("registration_count", gorm.Expr("registration_count + ?", 1)).Error; err != nil {
			return err
		}
		return tx.Preload("RootDomain").First(&domain, domain.ID).Error
	})
	if err != nil {
		switch {
		case errors.Is(err, errQuotaExceeded):
			partnerFail(c, http.StatusConflict, "已达上限，合作方服务账号配额已满", nil)
		case strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique constraint") ||
			strings.Contains(err.Error(), "UNIQUE constraint"):
			partnerFail(c, http.StatusConflict, "该子域名已被注册", nil)
		default:
			partnerFail(c, http.StatusInternalServerError, "注册失败", nil)
		}
		return
	}

	h.audit(c, "register", fullDomain)
	// 同步发布默认 NS 委派：合作方随后会改 NS 到其 DNS，异步发布可能反过来
	// 覆盖合作方委派。失败不回滚注册（域名已开通），以 warning 告知，
	// 后续 nameservers 调用会把委派写对。
	var warnings []string
	var nameservers []string
	if err := json.Unmarshal([]byte(domain.Nameservers), &nameservers); err == nil {
		if err := h.domain.applyDomainNameservers(&domain, nameservers, domain.UseDefaultNameservers); err != nil {
			markDomainDNSSyncFailed(h.db, domain.ID, err)
			warnings = append(warnings, "默认 NS 委派发布失败，可通过 nameservers 接口重试")
		} else {
			refreshDomainDNSSyncStatus(h.db, domain.ID)
		}
	}
	_, remaining := h.quotaRemaining(serviceUser)
	price := rootPrice(rd)
	c.JSON(http.StatusOK, gin.H{
		"success":        true,
		"id":             domain.ID,
		"fqdn":           domain.FullDomain,
		"status":         "approved",
		"approvalSource": "partner-api",
		"aiReviewed":     false,
		"reserved":       false,
		"cost":           price,
		"pay":            price,
		"discount":       0,
		"short":          len(label) < 3,
		"pool":           "normal",
		"poolLabel":      "普通积分",
		"points":         partnerPoints(remaining),
		"unlimited":      remaining < 0,
		"partnerManaged": false,
		"warnings":       warnings,
	})
}

// ListDomains GET /api/partner/v1/domains
func (h *PartnerAPIHandler) ListDomains(c *gin.Context) {
	key, serviceUser := partnerContext(c)
	var domains []models.Domain
	if err := h.db.Preload("RootDomain").
		Where("user_id = ? AND partner_id = ?", serviceUser.ID, key.PartnerID).
		Order("created_at DESC").Limit(200).Find(&domains).Error; err != nil {
		partnerFail(c, http.StatusInternalServerError, "查询域名列表失败", nil)
		return
	}
	items := make([]gin.H, 0, len(domains))
	for _, d := range domains {
		status := "approved"
		if d.Status == "suspended" {
			status = "suspended"
		} else if d.Status != "active" {
			status = d.Status
		}
		root := ""
		if d.RootDomain != nil {
			root = d.RootDomain.Domain
		}
		items = append(items, gin.H{
			"id":         d.ID,
			"fqdn":       d.FullDomain,
			"label":      d.Subdomain,
			"root":       root,
			"status":     status,
			"note":       d.PartnerNote,
			"created_at": d.CreatedAt.UnixMilli(),
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}

// loadPartnerDomain 按 fqdn 或 id 定位合作方名下域名。
func (h *PartnerAPIHandler) loadPartnerDomain(c *gin.Context, fqdn string, id uint) (*models.Domain, bool) {
	key, serviceUser := partnerContext(c)
	var domain models.Domain
	q := h.db.Preload("RootDomain")
	var err error
	if id > 0 {
		err = q.First(&domain, id).Error
	} else {
		err = q.Where("full_domain = ?", strings.ToLower(strings.TrimSpace(fqdn))).First(&domain).Error
	}
	if err != nil {
		partnerFail(c, http.StatusNotFound, "域名不存在", gin.H{"domainNotFound": true})
		return nil, false
	}
	if domain.UserID != serviceUser.ID || domain.PartnerID != key.PartnerID {
		partnerFail(c, http.StatusForbidden, "该域名不属于合作方专用服务账号", gin.H{"notPartnerDomain": true})
		return nil, false
	}
	return &domain, true
}

func domainNameservers(domain *models.Domain) []string {
	var ns []string
	if domain.Nameservers != "" {
		_ = json.Unmarshal([]byte(domain.Nameservers), &ns)
	}
	if ns == nil {
		ns = []string{}
	}
	return ns
}

// GetNameservers GET /api/partner/v1/nameservers?fqdn=
func (h *PartnerAPIHandler) GetNameservers(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Query("id"), 10, 64)
	domain, ok := h.loadPartnerDomain(c, c.Query("fqdn"), uint(id))
	if !ok {
		return
	}
	out := gin.H{
		"success":     true,
		"fqdn":        domain.FullDomain,
		"nameservers": domainNameservers(domain),
		"delegated":   !domain.UseDefaultNameservers,
	}
	if state := domain.ReconciliationCode(); state != "" {
		out["dns_reconciliation"] = state
	}
	c.JSON(http.StatusOK, out)
}

type partnerNameserversRequest struct {
	FQDN        string          `json:"fqdn"`
	ID          uint            `json:"id"`
	Nameservers json.RawMessage `json:"nameservers"`
}

// parseNameserversInput 接受数组或逗号分隔字符串。
func parseNameserversInput(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("nameservers 必填")
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.Split(s, ","), nil
	}
	return nil, fmt.Errorf("nameservers 格式不合法")
}

// SetNameservers POST /api/partner/v1/nameservers（整体替换委派）
func (h *PartnerAPIHandler) SetNameservers(c *gin.Context) {
	var req partnerNameserversRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		partnerFail(c, http.StatusBadRequest, "请求体不是合法 JSON", nil)
		return
	}
	rawNS, err := parseNameserversInput(req.Nameservers)
	if err != nil {
		partnerFail(c, http.StatusBadRequest, "nameservers 需要 2–10 台合法主机名", gin.H{"nsInvalid": true})
		return
	}
	normalized, err := normalizeNameservers(rawNS)
	if err != nil || len(normalized) < 2 || len(normalized) > 10 {
		partnerFail(c, http.StatusBadRequest, "nameservers 需要 2–10 台合法主机名", gin.H{"nsInvalid": true})
		return
	}
	domain, ok := h.loadPartnerDomain(c, req.FQDN, req.ID)
	if !ok {
		return
	}
	if domain.Status == "suspended" {
		partnerFail(c, http.StatusForbidden, "该域名已被停用", gin.H{"domainSuspended": true})
		return
	}
	isDefault := sameNameservers(normalized, plugins.DefaultNS(h.cfg, domain.RootDomain))
	// The partner API shares the same acknowledgement semantics as the portal.
	// A child-zone failure after accepted delegation is not a parent rollback.
	var problem string
	err = withNameserverTransaction(c.Request.Context(), h.db, func(tx, workTx *gorm.DB) error {
		var current models.Domain
		if err := workTx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("RootDomain").
			Where("id = ? AND user_id = ? AND partner_id = ? AND status = ?",
				domain.ID, domain.UserID, domain.PartnerID, "active").Take(&current).Error; err != nil {
			return err
		}
		if current.RootDomain == nil || plugins.External(current.RootDomain) || current.FullDomain != domain.FullDomain ||
			current.RootDomainID != domain.RootDomainID || !current.RegisteredAt.Equal(domain.RegisteredAt) {
			return gorm.ErrRecordNotFound
		}
		var persistErr error
		problem, persistErr = h.domain.persistNameserverChange(tx, workTx, &current, normalized, isDefault, true)
		return persistErr
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		partnerFail(c, http.StatusConflict, "域名状态已变化，请刷新后重试", nil)
		return
	}
	if err != nil {
		partnerFail(c, http.StatusInternalServerError, "保存 NS 未确认，请核对实际委派", nil)
		return
	}
	if problem != "" {
		partnerFail(c, http.StatusBadGateway, "DNS 同步未完成，请核对实际父区与子区状态", gin.H{"nsUpstreamFailed": true, "code": problem})
		return
	}
	h.audit(c, "nameservers", domain.FullDomain+" -> "+strings.Join(normalized, ","))
	c.JSON(http.StatusOK, gin.H{
		"success":     true,
		"fqdn":        domain.FullDomain,
		"nameservers": normalized,
		"delegated":   !isDefault,
		"warnings":    []string{},
		"note":        "子域委派后，本站该子域的其它记录将不再被上游递归解析；解析记录请改由委派目标 DNS 管理。",
	})
}

// ---- 后台管理（管理员 JWT） ----

// ensureServiceAccount 取或建专用服务账号。
func (h *PartnerAPIHandler) ensureServiceAccount() (*models.User, error) {
	var user models.User
	if err := h.db.Where("username = ?", partnerServiceUsername).First(&user).Error; err == nil {
		if user.DomainQuota != partnerServiceQuota {
			h.db.Model(&user).Update("domain_quota", partnerServiceQuota)
			user.DomainQuota = partnerServiceQuota
		}
		return &user, nil
	}
	inviteCode, err := generateInviteCode()
	if err != nil {
		return nil, err
	}
	user = models.User{
		Username:      partnerServiceUsername,
		Email:         partnerServiceEmail,
		EmailVerified: true,
		Provider:      "partner",
		UserLevel:     "leader",
		DomainQuota:   partnerServiceQuota,
		InviteCode:    inviteCode,
		Status:        "active",
	}
	if err := h.db.Create(&user).Error; err != nil {
		// 并发下可能已被创建
		if err2 := h.db.Where("username = ?", partnerServiceUsername).First(&user).Error; err2 == nil {
			return &user, nil
		}
		return nil, err
	}
	return &user, nil
}

func (h *PartnerAPIHandler) setPartnerEnabled(enabled bool) error {
	value := "false"
	if enabled {
		value = "true"
	}
	var setting models.SystemSetting
	err := h.db.Where("setting_key = ?", partnerAPIEnabledKey).First(&setting).Error
	if err == gorm.ErrRecordNotFound {
		return h.db.Create(&models.SystemSetting{
			SettingKey:   partnerAPIEnabledKey,
			SettingValue: value,
			Description:  "合作方 API（方向 B）总开关",
		}).Error
	}
	if err != nil {
		return err
	}
	return h.db.Model(&setting).Update("setting_value", value).Error
}

// AdminStatus GET /api/admin/partner-api
func (h *PartnerAPIHandler) AdminStatus(c *gin.Context) {
	var keys []models.PartnerAPIKey
	h.db.Where("partner_id = ?", PartnerIDLeziDomains).Order("id DESC").Find(&keys)
	var serviceUser *models.User
	var user models.User
	if err := h.db.Where("username = ?", partnerServiceUsername).First(&user).Error; err == nil {
		serviceUser = &user
	}
	resp := gin.H{
		"partner_id": PartnerIDLeziDomains,
		"enabled":    h.partnerEnabled(),
		"keys":       keys,
		"base_url":   "https://feok.uk/api/partner/v1",
	}
	if serviceUser != nil {
		used, remaining := h.quotaRemaining(serviceUser)
		resp["service_account"] = gin.H{
			"id": serviceUser.ID, "username": serviceUser.Username,
			"email": serviceUser.Email, "quota": serviceUser.DomainQuota,
			"used": used, "remaining": remaining, "unlimited": remaining < 0,
		}
	}
	c.JSON(http.StatusOK, resp)
}

// AdminCreateKey POST /api/admin/partner-api/keys —— 明文 key 只返回这一次。
func (h *PartnerAPIHandler) AdminCreateKey(c *gin.Context) {
	var req struct {
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&req)
	serviceUser, err := h.ensureServiceAccount()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建服务账号失败"})
		return
	}
	var activeCount int64
	h.db.Model(&models.PartnerAPIKey{}).
		Where("partner_id = ? AND revoked_at IS NULL", PartnerIDLeziDomains).Count(&activeCount)
	if activeCount >= 10 {
		c.JSON(http.StatusConflict, gin.H{"error": "有效 key 已达上限 10 把，请先撤销旧 key"})
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成 key 失败"})
		return
	}
	plain := "nk_" + hex.EncodeToString(raw)
	adminID, _ := middleware.GetUserID(c)
	record := models.PartnerAPIKey{
		PartnerID:     PartnerIDLeziDomains,
		Name:          strings.TrimSpace(req.Name),
		KeyHash:       hashPartnerKey(plain),
		KeyPrefix:     plain[:11] + "…",
		ServiceUserID: serviceUser.ID,
		CreatedBy:     &adminID,
	}
	if err := h.db.Create(&record).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存 key 失败"})
		return
	}
	// 生成第一把 key 即视为启用合作方接入。
	if err := h.setPartnerEnabled(true); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "启用合作方接口失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"key":        plain,
		"key_prefix": record.KeyPrefix,
		"partner_id": PartnerIDLeziDomains,
		"base_url":   "https://feok.uk/api/partner/v1",
		"message":    "明文 key 只显示这一次，请立即通过安全渠道交给合作方",
	})
}

// AdminRevokeKey DELETE /api/admin/partner-api/keys/:id —— 立即生效。
func (h *PartnerAPIHandler) AdminRevokeKey(c *gin.Context) {
	id := c.Param("id")
	now := time.Now()
	res := h.db.Model(&models.PartnerAPIKey{}).
		Where("id = ? AND partner_id = ? AND revoked_at IS NULL", id, PartnerIDLeziDomains).
		Update("revoked_at", now)
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "撤销失败"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "key 不存在或已撤销"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已撤销，立即生效"})
}

// AdminSetEnabled PUT /api/admin/partner-api
func (h *PartnerAPIHandler) AdminSetEnabled(c *gin.Context) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求不合法"})
		return
	}
	if err := h.setPartnerEnabled(req.Enabled); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": req.Enabled})
}
