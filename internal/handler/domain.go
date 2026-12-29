package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/pkg/powerdns"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

type DomainHandler struct {
	db        *gorm.DB
	cfg       *config.Config
	pdns      *powerdns.Client
	cpHandler *CyberPanelHandler
}

// errQuotaExceeded 表示注册会超出用户域名配额（需要购买或使用额度券）。
var errQuotaExceeded = errors.New("domain quota exceeded")

// errCouponExhausted 表示优惠券已被用尽（并发下条件更新失败）。
var errCouponExhausted = errors.New("coupon usage limit reached")

func NewDomainHandler(db *gorm.DB, cfg *config.Config) *DomainHandler {
	return &DomainHandler{
		db:   db,
		cfg:  cfg,
		pdns: powerdns.NewClientWithTSIG(cfg.PowerDNS.APIURL, cfg.PowerDNS.APIKey, cfg.PowerDNS.TSIGKeyName),
	}
}

// SetCyberPanelHandler 注入 CyberPanel 处理器，实现域名联动
func (h *DomainHandler) SetCyberPanelHandler(cp *CyberPanelHandler) {
	h.cpHandler = cp
}

// ListRootDomains 获取根域名列表
// @Summary 获取根域名列表
// @Tags Public
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/public/root-domains [get]
func (h *DomainHandler) ListRootDomains(c *gin.Context) {
	var rootDomains []models.RootDomain
	if err := h.db.Where("is_active = ?", true).Order("priority DESC, id ASC").Find(&rootDomains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": middleware.T(c, "error.internal_server")})
		return
	}

	if err := h.annotateProviders(rootDomains); err != nil {
		pluginResult(c, err)
		return
	}
	rootDomains = slices.DeleteFunc(rootDomains, func(rd models.RootDomain) bool { return rd.ProviderPaused })
	c.JSON(http.StatusOK, gin.H{"root_domains": rootDomains})
}

// Load all providers in one query. Administrators can still manage paused
// suffixes, but they are never offered for a new registration.
func (h *DomainHandler) annotateProviders(roots []models.RootDomain) error {
	if !slices.ContainsFunc(roots, func(rd models.RootDomain) bool { return plugins.External(&rd) }) {
		return nil
	}
	list, err := plugins.All(h.db, h.cfg)
	if err != nil {
		return err
	}
	byID := make(map[string]plugins.Plugin, len(list))
	for _, p := range list {
		byID[p.Manifest.ID] = p
	}
	for i := range roots {
		rd := &roots[i]
		if plugins.External(rd) {
			plugin := byID[rd.Provider]
			rd.ProviderName = plugin.Manifest.Name
			if plugin.Manifest.Backend != nil && plugin.Kind == plugins.Registrar {
				rd.RegistrarDigest = plugin.Manifest.BackendDigest
				rd.RegistrarSchema = plugin.Manifest.Backend.OrderSchema
				rd.RegistrarProtocol = plugin.Manifest.Backend.Protocol
			}
			rd.ProviderPaused = plugin.Kind != plugins.Registrar || !plugin.Enabled
		}
	}
	return nil
}

// SearchDomain 搜索域名可用性
// @Summary 搜索域名可用性
// @Tags Domain
// @Produce json
// @Param subdomain query string true "子域名"
// @Param root_domain_id query int true "根域名ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/domains/search [get]
// @Security Bearer
func (h *DomainHandler) SearchDomain(c *gin.Context) {
	var req models.DomainSearchRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": middleware.T(c, "error.validation")})
		return
	}

	// 获取根域名
	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, req.RootDomainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": middleware.T(c, "error.root_domain_not_found")})
		return
	}

	if !rootDomain.IsActive {
		c.JSON(http.StatusBadRequest, gin.H{"error": middleware.T(c, "error.root_domain_inactive")})
		return
	}

	// 验证子域名格式
	if !isValidSubdomain(req.Subdomain) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":     middleware.T(c, "error.domain_invalid"),
			"available": false,
		})
		return
	}

	// 检查长度
	if len(req.Subdomain) < rootDomain.MinLength || len(req.Subdomain) > rootDomain.MaxLength {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("Subdomain length must be between %d and %d characters",
				rootDomain.MinLength, rootDomain.MaxLength),
			"available": false,
		})
		return
	}

	// 检查黑名单
	if isBlacklisted(h.db, req.Subdomain) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":     "This subdomain is reserved",
			"available": false,
		})
		return
	}

	fullDomain := fmt.Sprintf("%s.%s", req.Subdomain, rootDomain.Domain)

	// 检查是否已被注册（仅检查未软删除的记录，软删除的域名可重新注册）
	var existingDomain models.Domain
	err := h.db.Where("full_domain = ?", fullDomain).First(&existingDomain).Error

	available := err == gorm.ErrRecordNotFound

	// 合作方后缀：本地无记录不等于可用，再查上游
	if available && plugins.External(&rootDomain) {
		up, upErr := plugins.Check(c.Request.Context(), h.db, h.cfg, &rootDomain, req.Subdomain, false)
		if errors.Is(upErr, plugins.ErrDisabled) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": plugins.ErrDisabled.Error(), "available": false})
			return
		}
		if upErr != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "upstream check failed", "available": false})
			return
		}
		available = up
	}

	reserved := false

	response := gin.H{
		"available":   available,
		"subdomain":   req.Subdomain,
		"root_domain": rootDomain.Domain,
		"full_domain": fullDomain,
	}

	if reserved {
		response["reserved"] = true
		response["message"] = "This domain is reserved and can only be activated by syncing from FOSSBilling"
	}

	if !available && !reserved {
		response["domain_info"] = gin.H{
			"status":         existingDomain.Status,
			"registered_at":  existingDomain.RegisteredAt,
			"expires_at":     existingDomain.ToResponse().ExpiresAt,
			"is_lifetime":    existingDomain.IsLifetime(),
			"suspended_at":   existingDomain.SuspendedAt,
			"suspend_reason": existingDomain.SuspendReason,
		}
	}

	c.JSON(http.StatusOK, response)
}

// WhoisDomain 查询域名 WHOIS 信息（公开）
func (h *DomainHandler) WhoisDomain(c *gin.Context) {
	fullDomain := c.Param("domain")
	if fullDomain == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "domain is required"})
		return
	}

	var domain models.Domain
	if err := h.db.Where("full_domain = ?", fullDomain).First(&domain).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
		return
	}

	now := time.Now()

	// 计算待挂起/待删除剩余天数
	var daysSinceFailure float64
	var daysUntilSuspension *int
	var daysUntilDeletion *int

	if domain.FirstFailedAt != nil {
		daysSinceFailure = now.Sub(*domain.FirstFailedAt).Hours() / 24
		if domain.Status != "suspended" {
			d := 7 - int(daysSinceFailure)
			if d < 0 {
				d = 0
			}
			daysUntilSuspension = &d
		} else {
			d := 30 - int(daysSinceFailure)
			if d < 0 {
				d = 0
			}
			daysUntilDeletion = &d
		}
	}

	// SSL 无效独立倒计时：30 天 suspend / 90 天删除
	var sslDaysUntilSuspension *int
	var sslDaysUntilDeletion *int
	if domain.FirstSSLFailedAt != nil {
		daysSinceSSLFailure := int(now.Sub(*domain.FirstSSLFailedAt).Hours() / 24)
		if domain.Status != "suspended" {
			d := 30 - daysSinceSSLFailure
			if d < 0 {
				d = 0
			}
			sslDaysUntilSuspension = &d
		}
		d := 90 - daysSinceSSLFailure
		if d < 0 {
			d = 0
		}
		sslDaysUntilDeletion = &d
	}

	// 查询扫描摘要
	var scanInfo gin.H
	var summary models.DomainScanSummary
	if err := h.db.Where("domain_id = ?", domain.ID).First(&summary).Error; err == nil {
		var uptime float64
		if summary.TotalScans > 0 {
			uptime = float64(summary.SuccessfulScans) / float64(summary.TotalScans) * 100
		}
		scanInfo = gin.H{
			"overall_health":       summary.OverallHealth,
			"http_status":          summary.HTTPStatus,
			"dns_status":           summary.DNSStatus,
			"ssl_status":           summary.SSLStatus,
			"safe_browsing_status": summary.SafeBrowsingStatus,
			"virustotal_status":    summary.VirusTotalStatus,
			"uptime_percentage":    uptime,
			"total_scans":          summary.TotalScans,
			"successful_scans":     summary.SuccessfulScans,
			"last_scanned_at":      summary.LastScannedAt,
		}
	}

	// 解析 nameservers JSON 数组
	var nameservers []string
	if domain.Nameservers != "" {
		_ = json.Unmarshal([]byte(domain.Nameservers), &nameservers)
	}

	c.JSON(http.StatusOK, gin.H{
		"full_domain":               domain.FullDomain,
		"status":                    domain.Status,
		"registered_at":             domain.RegisteredAt,
		"expires_at":                domain.ToResponse().ExpiresAt,
		"is_lifetime":               domain.IsLifetime(),
		"suspended_at":              domain.SuspendedAt,
		"suspend_reason":            domain.SuspendReason,
		"first_failed_at":           domain.FirstFailedAt,
		"days_until_suspension":     daysUntilSuspension,
		"days_until_deletion":       daysUntilDeletion,
		"first_ssl_failed_at":       domain.FirstSSLFailedAt,
		"ssl_days_until_suspension": sslDaysUntilSuspension,
		"ssl_days_until_deletion":   sslDaysUntilDeletion,
		"nameservers":               nameservers,
		"scan":                      scanInfo,
	})
}

// RegisterDomain 注册域名（仅适用于免费域名）
// @Summary 注册域名
// @Tags Domain
// @Accept json
// @Produce json
// @Param request body models.DomainRegisterRequest true "注册信息"
// @Success 200 {object} models.DomainResponse
// @Router /api/domains [post]
// @Security Bearer
func (h *DomainHandler) RegisterDomain(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	// 获取用户信息
	var user models.User
	if err := h.db.First(&user, userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if !requireVerifiedEmail(c, &user) {
		return
	}

	var req models.DomainRegisterRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.InitialNS != nil {
		c.JSON(http.StatusConflict, gin.H{"code": "default_nameservers_only", "error": checkoutDefaultNSOnly})
		return
	}

	// 获取根域名
	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, req.RootDomainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return
	}

	if !rootDomain.IsActive {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Root domain is not active"})
		return
	}

	// 检查用户等级是否满足根域名要求
	if userLevelOrder(user.UserLevel) < userLevelOrder(rootDomain.MinUserLevel) {
		c.JSON(http.StatusForbidden, gin.H{
			"error":          "Your account level is too low to register under this domain",
			"required_level": rootDomain.MinUserLevel,
			"your_level":     user.UserLevel,
		})
		return
	}

	// 检查是否为付费域名
	if !rootDomain.IsFree {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":            "This domain requires payment. Please create an order first.",
			"requires_payment": true,
			"price_per_year":   rootDomain.PricePerYear,
			"lifetime_price":   rootDomain.LifetimePrice,
		})
		return
	}

	// 验证域名
	if !isValidSubdomain(req.Subdomain) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid subdomain format"})
		return
	}

	if isBlacklisted(h.db, req.Subdomain) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "This subdomain is reserved"})
		return
	}

	fullDomain := fmt.Sprintf("%s.%s", req.Subdomain, rootDomain.Domain)

	registrarSnapshot, snapErr := plugins.PrepareRegistrar(h.db, h.cfg, &rootDomain, userID, req.Subdomain, req.Registrar)
	if snapErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": snapErr.Error()})
		return
	}
	if e := plugins.FreezeRegistrationDefaults(h.cfg, &rootDomain, registrarSnapshot); e != nil {
		pluginResult(c, e)
		return
	}
	// 检查是否已存在活跃记录（未软删除）
	var existingDomain models.Domain
	if err := h.db.Where("full_domain = ?", fullDomain).First(&existingDomain).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "Domain already registered"})
		return
	}

	// 检查是否存在软删除记录（唯一约束仍生效，需在事务内恢复而非新建）
	var softDeletedDomain models.Domain
	hasSoftDeleted := h.db.Unscoped().Where("full_domain = ? AND deleted_at IS NOT NULL", fullDomain).First(&softDeletedDomain).Error == nil

	// 检查用户配额
	var userDomainCount int64
	h.db.Model(&models.Domain{}).Where("user_id = ? AND status = ?", userID, "active").Count(&userDomainCount)

	var usedCoupon *models.Coupon
	quotaExceeded := int(userDomainCount) >= user.DomainQuota

	// 如果配额超限，检查优惠券
	if quotaExceeded {
		if req.CouponCode == nil || *req.CouponCode == "" {
			c.JSON(http.StatusForbidden, gin.H{
				"error":          "Domain quota exceeded. Please use a coupon or purchase a domain.",
				"quota_exceeded": true,
			})
			return
		}

		// 查找优惠券
		var coupon models.Coupon
		if err := h.db.Where("UPPER(code) = UPPER(?)", *req.CouponCode).First(&coupon).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Coupon not found"})
			return
		}

		// 验证优惠券
		if err := h.validateCouponForFreeRegistration(&coupon, userID); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		// 只接受 quota_increase 类型
		if coupon.DiscountType != "quota_increase" {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "This coupon type cannot be used for free domain registration",
			})
			return
		}

		// 优惠券带来的额度必须足以覆盖“已用 + 本次新增”，否则拒绝
		// （旧逻辑只判断“已用 >= 配额”，当用户持有域名数已超过配额时，
		//   任意 +1 的券都会让判断永久为真，从而可以无限领域名）
		effectiveQuota := user.DomainQuota + coupon.QuotaIncrease
		if int(userDomainCount)+1 > effectiveQuota {
			c.JSON(http.StatusForbidden, gin.H{
				"error":          "This coupon does not add enough quota for another domain.",
				"quota_exceeded": true,
				"quota":          effectiveQuota,
				"used":           userDomainCount,
			})
			return
		}

		usedCoupon = &coupon
	}

	// A previous adapter write may have completed before the host transaction
	// committed. Fulfillment rechecks owner, intent and NS under the dispatch fence.
	if registrarSnapshot == "" && !precheckPlugin(c, h.db, h.cfg, &rootDomain, req.Subdomain) {
		return
	}

	// 开始事务注册域名
	err := h.db.Transaction(func(tx *gorm.DB) error {
		now := timeutil.Now()
		var domain *models.Domain

		// 在事务内锁定用户行并重新校验配额，避免并发请求同时通过上面的预检
		// 而超额注册（quota 只在这里被权威地判定一次）。
		var txUser models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&txUser, userID).Error; err != nil {
			return err
		}
		var activeCount int64
		if err := tx.Model(&models.Domain{}).
			Where("user_id = ? AND status = ?", userID, "active").
			Count(&activeCount).Error; err != nil {
			return err
		}
		if usedCoupon == nil {
			if int(activeCount) >= txUser.DomainQuota {
				return errQuotaExceeded
			}
		} else {
			// 重新加载优惠券并在锁内复核（使用次数 / 每人一次 / 有效期）
			var freshCoupon models.Coupon
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&freshCoupon, usedCoupon.ID).Error; err != nil {
				return err
			}
			if err := validateCouponTx(tx, &freshCoupon, userID, now); err != nil {
				return err
			}
			if int(activeCount)+1 > txUser.DomainQuota+freshCoupon.QuotaIncrease {
				return errQuotaExceeded
			}
			usedCoupon = &freshCoupon
		}

		// New registrations and restored names both inherit the suffix policy.
		nameserverJSON, useDefault := rootDomain.Nameservers, rootDomain.UseDefaultNameservers
		if hasSoftDeleted {
			// 恢复软删除记录并重新分配给当前用户
			updates := map[string]interface{}{
				"user_id":                 userID,
				"root_domain_id":          req.RootDomainID,
				"subdomain":               req.Subdomain,
				"status":                  "active",
				"registered_at":           now,
				"expires_at":              now.AddDate(1, 0, 0),
				"auto_renew":              false,
				"nameservers":             nameserverJSON,
				"use_default_nameservers": useDefault,
				"dns_synced":              false,
				"dns_sync_error":          plugins.RegistrarPending(registrarSnapshot),
				"first_failed_at":         nil,
				"first_ssl_failed_at":     nil,
				"suspended_at":            nil,
				"suspend_reason":          nil,
				"deleted_at":              nil,
			}
			if err := tx.Unscoped().Model(&softDeletedDomain).Updates(updates).Error; err != nil {
				return err
			}
			domain = &softDeletedDomain
		} else {
			// 创建新域名记录
			domain = &models.Domain{
				UserID:                userID,
				RootDomainID:          req.RootDomainID,
				Subdomain:             req.Subdomain,
				FullDomain:            fullDomain,
				Status:                "active",
				RegisteredAt:          now,
				ExpiresAt:             now.AddDate(1, 0, 0), // 1 年后过期
				AutoRenew:             false,
				Nameservers:           nameserverJSON,
				UseDefaultNameservers: useDefault,
				DNSSynced:             false,
				DNSSyncError:          plugins.RegistrarPending(registrarSnapshot),
			}
			if err := tx.Create(domain).Error; err != nil {
				return err
			}
			// GORM's default:true tag otherwise substitutes true for a Go false.
			if !useDefault {
				if err := tx.Model(domain).UpdateColumn("use_default_nameservers", false).Error; err != nil {
					return err
				}
			}
		}

		// 如果使用了优惠券，记录使用
		if usedCoupon != nil {
			usage := &models.CouponUsage{
				CouponID: usedCoupon.ID,
				UserID:   userID,
				DomainID: &domain.ID,
			}
			if err := tx.Create(usage).Error; err != nil {
				return err
			}

			// 更新优惠券使用次数（条件更新，防止并发下超过 MaxUses）
			res := tx.Model(&models.Coupon{}).
				Where("id = ? AND (max_uses = 0 OR used_count < max_uses)", usedCoupon.ID).
				UpdateColumn("used_count", gorm.Expr("used_count + ?", 1))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return errCouponExhausted
			}

			// 如果是 quota_increase 类型，更新用户配额
			if usedCoupon.DiscountType == "quota_increase" && usedCoupon.QuotaIncrease > 0 {
				if err := tx.Model(&models.User{}).Where("id = ?", userID).
					UpdateColumn("domain_quota", gorm.Expr("domain_quota + ?", usedCoupon.QuotaIncrease)).Error; err != nil {
					return err
				}
			}
		}

		// 更新根域名注册计数
		if err := tx.Model(&rootDomain).
			UpdateColumn("registration_count", gorm.Expr("registration_count + ?", 1)).Error; err != nil {
			return err
		}

		if err := plugins.RegisterWithIntent(tx, h.cfg, &rootDomain, user.ID, req.Subdomain, true, registrarSnapshot, nil); err != nil {
			return err
		}
		// 重新加载域名关联数据
		return tx.Preload("RootDomain").First(domain, domain.ID).Error
	})

	if err != nil {
		switch {
		case errors.Is(err, plugins.ErrBackendUnknown):
			c.JSON(http.StatusConflict, gin.H{"error": plugins.ErrBackendUnknown.Error(), "code": "provider_unconfirmed"})
		case errors.Is(err, errQuotaExceeded):
			c.JSON(http.StatusForbidden, gin.H{
				"error":          "Domain quota exceeded. Please use a coupon or purchase a domain.",
				"quota_exceeded": true,
			})
		case errors.Is(err, errCouponExhausted):
			c.JSON(http.StatusBadRequest, gin.H{"error": "coupon usage limit reached"})
		case strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique constraint"):
			c.JSON(http.StatusConflict, gin.H{"error": "Domain already registered"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to register domain"})
		}
		return
	}

	// 获取最新的域名数据
	var domain models.Domain
	h.db.Preload("RootDomain").Where("full_domain = ?", fullDomain).First(&domain)

	// 在 PowerDNS 中配置域名
	if domain.RootDomain != nil {
		var nameservers []string
		if err := json.Unmarshal([]byte(domain.Nameservers), &nameservers); err == nil {
			// 如果使用默认 NS 或自定义 NS，都调用此函数进行配置
			go h.updateDomainNSRecordsInPowerDNS(&domain, nameservers, domain.UseDefaultNameservers)
		}
	}

	response := gin.H{
		"message": "Domain registered successfully",
		"domain":  domain.ToResponse(),
	}

	if usedCoupon != nil {
		response["coupon_applied"] = true
		response["coupon_code"] = usedCoupon.Code
	}

	c.JSON(http.StatusOK, response)
}

// validateCouponForFreeRegistration 验证免费注册时的优惠券
func (h *DomainHandler) validateCouponForFreeRegistration(coupon *models.Coupon, userID uint) error {
	now := timeutil.Now()

	// 检查是否激活
	if !coupon.IsActive {
		return fmt.Errorf("coupon is not active")
	}

	// 检查有效期
	if now.Before(coupon.ValidFrom) {
		return fmt.Errorf("coupon not yet valid")
	}
	if coupon.ValidUntil != nil && now.After(*coupon.ValidUntil) {
		return fmt.Errorf("coupon has expired")
	}

	// 检查使用次数
	if coupon.MaxUses > 0 && coupon.UsedCount >= coupon.MaxUses {
		return fmt.Errorf("coupon usage limit reached")
	}

	// 检查用户是否已使用（quota 类型的优惠券每人只能用一次）
	var usage models.CouponUsage
	if err := h.db.Where("coupon_id = ? AND user_id = ?", coupon.ID, userID).
		First(&usage).Error; err == nil {
		return fmt.Errorf("you have already used this coupon")
	}

	return nil
}

// validateCouponTx 在注册事务内复核优惠券，使用 tx 读取以便与后续写入同属一个
// 事务。额度券（quota_increase）每人只能使用一次，无论 IsReusable 如何设置，
// 否则单个用户可无限叠加额度从而突破域名上限。
func validateCouponTx(tx *gorm.DB, coupon *models.Coupon, userID uint, now time.Time) error {
	if !coupon.IsActive {
		return fmt.Errorf("coupon is not active")
	}
	if now.Before(coupon.ValidFrom) {
		return fmt.Errorf("coupon not yet valid")
	}
	if coupon.ValidUntil != nil && now.After(*coupon.ValidUntil) {
		return fmt.Errorf("coupon has expired")
	}
	if coupon.MaxUses > 0 && coupon.UsedCount >= coupon.MaxUses {
		return fmt.Errorf("coupon usage limit reached")
	}
	// 额度券每人仅限一次（不因 IsReusable 而放开）。
	var usage models.CouponUsage
	if err := tx.Where("coupon_id = ? AND user_id = ?", coupon.ID, userID).
		First(&usage).Error; err == nil {
		return fmt.Errorf("you have already used this coupon")
	}
	return nil
}

// ListMyDomains 获取我的域名列表
// @Summary 获取我的域名列表
// @Tags Domain
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/domains [get]
// @Security Bearer
func (h *DomainHandler) ListMyDomains(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	var domains []models.Domain
	if err := h.db.Preload("RootDomain").Where("user_id = ?", userID).
		Order("created_at DESC").Find(&domains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch domains"})
		return
	}

	// Only a host-verified public label appears in a domain list, never
	// manifests, provider credentials, or upstream URLs.
	roots := make([]models.RootDomain, 0, len(domains))
	for _, d := range domains {
		if d.RootDomain != nil {
			roots = append(roots, *d.RootDomain)
		}
	}
	// Unknown or unavailable registrars must not advertise a transfer which
	// the host cannot confirm. Local suffixes retain existing transfer support.
	transferable := make(map[uint]bool, len(roots))
	if err := h.annotateProviders(roots); err == nil {
		labels := make(map[uint]string, len(roots))
		for _, rd := range roots {
			labels[rd.ID] = rd.ProviderName
			transferable[rd.ID] = rd.ProviderName != "" && rd.RegistrarDigest == ""
		}
		for i := range domains {
			if rd := domains[i].RootDomain; rd != nil {
				rd.ProviderName = labels[rd.ID]
			}
		}
	}
	// 获取域名的扫描摘要
	domainIDs := make([]uint, len(domains))
	for i, domain := range domains {
		domainIDs[i] = domain.ID
	}

	var summaries []models.DomainScanSummary
	if len(domainIDs) > 0 {
		h.db.Where("domain_id IN ?", domainIDs).Find(&summaries)
	}

	// 创建域名ID到扫描摘要的映射
	summaryMap := make(map[uint]*models.DomainScanSummary)
	for i := range summaries {
		summaryMap[summaries[i].DomainID] = &summaries[i]
	}

	responses := make([]map[string]interface{}, len(domains))
	for i, domain := range domains {
		resp := domain.ToResponse()
		// Default delegations follow current site/provider settings. The
		// registration-time snapshot can predate a nameserver rotation.
		if domain.UseDefaultNameservers {
			if ns := plugins.DefaultNS(h.cfg, domain.RootDomain); len(ns) > 0 {
				encoded, _ := json.Marshal(ns)
				resp.Nameservers = string(encoded)
			}
		}
		domainMap := map[string]interface{}{
			"id":                      resp.ID,
			"user_id":                 resp.UserID,
			"root_domain_id":          resp.RootDomainID,
			"can_transfer":            domain.RootDomain != nil && (!plugins.External(domain.RootDomain) || transferable[domain.RootDomainID]) && domain.ReconciliationCode() == "" && domain.Status != "abuse",
			"subdomain":               resp.Subdomain,
			"full_domain":             resp.FullDomain,
			"status":                  resp.Status,
			"registered_at":           resp.RegisteredAt,
			"expires_at":              resp.ExpiresAt,
			"is_lifetime":             resp.IsLifetime,
			"auto_renew":              resp.AutoRenew,
			"nameservers":             resp.Nameservers,
			"use_default_nameservers": resp.UseDefaultNameservers,
			"dns_synced":              resp.DNSSynced,
			"first_failed_at":         resp.FirstFailedAt,
			"first_ssl_failed_at":     resp.FirstSSLFailedAt,
			"suspended_at":            resp.SuspendedAt,
			"suspend_reason":          resp.SuspendReason,
			"root_domain":             resp.RootDomain,
		}

		if resp.DNSReconciliation != "" {
			domainMap["dns_reconciliation"] = resp.DNSReconciliation
		}
		// 添加扫描状态
		if summary, ok := summaryMap[domain.ID]; ok {
			domainMap["scan_summary"] = map[string]interface{}{
				"overall_health":       summary.OverallHealth,
				"http_status":          summary.HTTPStatus,
				"dns_status":           summary.DNSStatus,
				"ssl_status":           summary.SSLStatus,
				"safe_browsing_status": summary.SafeBrowsingStatus,
				"virustotal_status":    summary.VirusTotalStatus,
				"last_scanned_at":      summary.LastScannedAt,
				"total_scans":          summary.TotalScans,
				"successful_scans":     summary.SuccessfulScans,
			}
			if summary.TotalScans > 0 {
				uptime := float64(summary.SuccessfulScans) / float64(summary.TotalScans) * 100
				domainMap["scan_summary"].(map[string]interface{})["uptime_percentage"] = uptime
			}
		} else {
			domainMap["scan_summary"] = nil
		}

		responses[i] = domainMap
	}

	c.JSON(http.StatusOK, gin.H{"domains": responses})
}

// GetDomain 获取域名详情
func (h *DomainHandler) GetDomain(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	domainID := c.Param("id")

	var domain models.Domain
	if err := h.db.Preload("RootDomain").First(&domain, domainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
		return
	}

	// 验证所有权
	if domain.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	c.JSON(http.StatusOK, domain.ToResponse())
}

// dnssecKeyView 将 PowerDNS 密钥转换为前端展示格式（仅 active+published）
func dnssecKeyView(keys []powerdns.CryptoKey) []interface{} {
	out := []interface{}{}
	for _, k := range keys {
		if k.Active && k.Published {
			out = append(out, gin.H{
				"id":        k.ID,
				"keytype":   k.KeyType,
				"algorithm": k.Algorithm,
				"bits":      k.Bits,
				"dnskey":    k.DNSKey,
				"ds":        k.DS,
			})
		}
	}
	return out
}

// domainDNSSECStatus 汇总子域名的 DNSSEC 信任链状态：
// 子 zone 是否签名、父 zone 是否签名、父 zone 中是否发布了与当前密钥一致的 DS。
func (h *DomainHandler) domainDNSSECStatus(domain *models.Domain) gin.H {
	supported := plugins.DNSSECSupported(h.db, h.cfg, domain.RootDomain) && domain.UseDefaultNameservers
	status := gin.H{
		"supported":     supported,
		"can_enable":    supported && canAutoPublishDS(domain),
		"enabled":       false,
		"keys":          []interface{}{},
		"parent_zone":   "",
		"parent_signed": false,
		"ds_published":  false,
		"chain_valid":   false,
	}
	pdns, resolveErr := plugins.DNSForDomain(h.db, h.cfg, domain, h.pdns)
	if resolveErr != nil {
		status["can_enable"] = false
		status["error"] = "DNS provider unavailable"
		return status
	}
	if domain.RootDomain != nil && !plugins.RemoteParent(domain.RootDomain) {
		status["parent_zone"] = domain.RootDomain.Domain
		if parent, err := pdns.GetZoneInfo(domain.RootDomain.Domain); err == nil {
			status["parent_signed"] = parent.DNSsec
		} else {
			status["can_enable"] = false
		}
	}

	status["external_parent"] = plugins.RemoteParent(domain.RootDomain)
	zone, err := pdns.GetZoneInfo(domain.FullDomain)
	if err != nil {
		if !powerdns.IsNotFound(err) {
			status["can_enable"] = false
			status["error"] = "Could not read signing status"
		}
		return status
	}
	if !zone.DNSsec {
		return status
	}
	status["enabled"] = true

	cryptoKeys, err := pdns.GetCryptoKeys(domain.FullDomain)
	if err != nil {
		status["ds_check_failed"] = true
		return status
	}
	status["keys"] = dnssecKeyView(cryptoKeys)

	if domain.RootDomain == nil || plugins.RemoteParent(domain.RootDomain) {
		return status
	}
	published, err := pdns.GetRRset(domain.RootDomain.Domain, domain.FullDomain, "DS")
	if err != nil {
		status["ds_check_failed"] = true
		return status
	}
	dsPublished, missing := dsCoverage(cryptoKeys, published)
	status["ds_pending"] = missing && canAutoPublishDS(domain)
	status["ds_published"] = dsPublished
	status["chain_valid"] = dsPublished && status["parent_signed"] == true
	return status
}

// loadOwnedDomain 加载域名并校验所有权；失败时已写入响应
func (h *DomainHandler) loadOwnedDomain(c *gin.Context) (*models.Domain, bool) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return nil, false
	}

	var domain models.Domain
	if err := h.db.Preload("RootDomain").First(&domain, c.Param("id")).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
		return nil, false
	}

	if domain.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return nil, false
	}
	return &domain, true
}

// GetDomainDNSSEC 获取域名 DNSSEC 状态和密钥信息
// @Summary 获取域名 DNSSEC 状态
// @Tags Domain
// @Produce json
// @Param id path int true "域名 ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/domains/{id}/dnssec [get]
// @Security Bearer
func (h *DomainHandler) GetDomainDNSSEC(c *gin.Context) {
	domain, ok := h.loadOwnedDomain(c)
	if !ok {
		return
	}
	status := h.domainDNSSECStatus(domain)
	if status["error"] != nil {
		c.JSON(http.StatusBadGateway, status)
		return
	}
	c.JSON(http.StatusOK, status)
}

// EnableDomainDNSSEC 为域名启用 DNSSEC
// @Summary 启用域名 DNSSEC
// @Tags Domain
// @Produce json
// @Param id path int true "域名 ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/domains/{id}/dnssec/enable [post]
// @Security Bearer
func (h *DomainHandler) EnableDomainDNSSEC(c *gin.Context) {
	domain, ok := h.loadOwnedDomain(c)
	if !ok {
		return
	}
	if !canAutoPublishDS(domain) || !plugins.DNSSECSupported(h.db, h.cfg, domain.RootDomain) {
		c.JSON(http.StatusBadRequest, gin.H{"error": errDNSSECUnsupported.Error(), "can_enable": false})
		return
	}

	// Publish immediately after activation. The periodic reconciler repairs
	// delayed key availability, provider errors and subsequent key changes.
	pending := false
	err := h.withDNSSECUpdate(c.Request.Context(), domain, true, func(d *models.Domain, pdns *powerdns.Client) error {
		// Prevent local signing without an accessible parent that can hold DS.
		if _, err := pdns.GetZoneInfo(d.RootDomain.Domain); err != nil {
			return errDNSSECUnsupported
		}
		nameservers := ensureCanonicalNS(plugins.DefaultNS(h.cfg, d.RootDomain))
		if err := ensureDomainZone(pdns, d, nameservers); err != nil {
			return err
		}
		if err := pdns.EnableDNSSEC(d.FullDomain); err != nil {
			return err
		}
		if !plugins.RemoteParent(d.RootDomain) {
			pending = pdns.PublishDSToParentZone(d.FullDomain, d.RootDomain.Domain) != nil
		}
		return nil
	})
	if errors.Is(err, errDNSSECUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{"error": errDNSSECUnsupported.Error(), "can_enable": false})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Could not confirm DNSSEC activation. Refresh the domain status."})
		return
	}
	status := h.domainDNSSECStatus(domain)
	if pending {
		status["ds_pending"] = true
		c.JSON(http.StatusAccepted, status)
		return
	}
	c.JSON(http.StatusOK, status)
}

// DisableDomainDNSSEC 为域名禁用 DNSSEC
// @Summary 禁用域名 DNSSEC
// @Tags Domain
// @Produce json
// @Param id path int true "域名 ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/domains/{id}/dnssec/disable [post]
// @Security Bearer
func (h *DomainHandler) DisableDomainDNSSEC(c *gin.Context) {
	domain, ok := h.loadOwnedDomain(c)
	if !ok {
		return
	}

	err := h.withDNSSECUpdate(c.Request.Context(), domain, false, func(d *models.Domain, pdns *powerdns.Client) error {
		// Keep the registration locked until both steps finish, so a
		// concurrent repair cannot republish DS between them.
		if !plugins.RemoteParent(d.RootDomain) {
			if err := pdns.UnpublishDSFromParentZone(d.FullDomain, d.RootDomain.Domain); err != nil {
				return err
			}
		}
		if err := pdns.DisableDNSSEC(d.FullDomain); err != nil && !powerdns.IsNotFound(err) {
			return err
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Could not confirm DNSSEC deactivation. Refresh the domain status."})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":      "DNSSEC disabled successfully",
		"enabled":      false,
		"keys":         []interface{}{},
		"ds_published": false,
		"chain_valid":  false,
	})
}

// DeleteDomain 删除域名
func (h *DomainHandler) DeleteDomain(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	domainID := c.Param("id")

	_, err := h.deleteDomainExclusive(domainID, func(domain *models.Domain) error {
		if domain.UserID != userID {
			return errDomainAccessDenied
		}
		return nil
	}, true)
	if err != nil {
		writeDomainDeleteError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Domain deleted successfully"})
}

var (
	errDomainAccessDenied       = errors.New("access denied")
	errDomainDeletionInProgress = errors.New("domain deletion already in progress")
	errDomainAlreadyDeleted     = errors.New("domain already deleted")
	errDomainCleanupUnconfirmed = errors.New(models.DNSCleanupUnconfirmed)
	errParentApplied            = errors.New(models.DNSChildSyncPending)
)

var errWasmPreviewChanged = errors.New("插件返回的 NS 已变化，请重新预览并确认")

const postgresLockNotAvailableError = "55P03"

// deleteDomainExclusive holds a row lock on the domain from before the external
// cleanup until the soft delete commits. Without it, a slow cleanup (PowerDNS
// can take 10s+ to fail) lets duplicate delete requests pile up, and one that
// finishes after the domain was re-registered (restoring the same soft-deleted
// row) deletes the new registration and its DNS data.
func (h *DomainHandler) deleteDomainExclusive(domainID interface{}, authorize func(*models.Domain) error, terminateHosting bool) (*models.Domain, error) {
	var domain models.Domain
	cleanupUnconfirmed := false
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).
			First(&domain, domainID).Error; err != nil {
			return err
		}
		if authorize != nil {
			if err := authorize(&domain); err != nil {
				return err
			}
		}
		// Never blindly repeat a registrar release after an unknown outcome in
		// scheduled expiry cleanup. Explicit user/admin deletion remains possible
		// after checking the provider's current state.
		if !terminateHosting && domain.DNSSyncError != nil && *domain.DNSSyncError == models.DNSCleanupUnconfirmed {
			return errDomainCleanupUnconfirmed
		}
		// A missing or unreadable binding is not a local-only domain. Never
		// forget the record that tells an operator which name to reconcile.
		var root models.RootDomain
		if err := tx.First(&root, domain.RootDomainID).Error; err != nil {
			cleanupUnconfirmed = true
		} else {
			domain.RootDomain = &root
			cleanupUnconfirmed = h.deleteAllDNSRecordsForDomain(tx, &domain) != nil
		}
		if cleanupUnconfirmed {
			// Commit the flag while holding the same registration lock. Do not
			// tear down hosting, remove records, or claim release on failure.
			return tx.Model(&domain).Updates(map[string]any{
				"dns_synced": false, "dns_sync_error": models.DNSCleanupUnconfirmed,
			}).Error
		}

		if terminateHosting && h.cpHandler != nil {
			h.cpHandler.TerminateAccountByDomain(domain.ID)
		}

		result := tx.Delete(&domain)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errDomainAlreadyDeleted
		}
		return nil
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == postgresLockNotAvailableError {
			return nil, errDomainDeletionInProgress
		}
		return nil, err
	}
	if cleanupUnconfirmed {
		return nil, errDomainCleanupUnconfirmed
	}
	return &domain, nil
}

func writeDomainDeleteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, errDomainAlreadyDeleted):
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
	case errors.Is(err, errDomainAccessDenied):
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	case errors.Is(err, errDomainCleanupUnconfirmed):
		c.JSON(http.StatusBadGateway, gin.H{"error": "外部清理未确认，域名已保留。请先核对注册商及 DNS 状态。", "code": models.DNSCleanupUnconfirmed})
	case errors.Is(err, errDomainDeletionInProgress):
		c.JSON(http.StatusConflict, gin.H{"error": "Domain deletion is already in progress"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete domain"})
	}
}

// ModifyNameservers 修改域名 Nameservers
func (h *DomainHandler) ModifyNameservers(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	domainID := c.Param("id")

	var domain models.Domain
	if err := h.db.Preload("RootDomain").Where("id = ?", domainID).First(&domain).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
		return
	}

	// 验证所有权
	if domain.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if domain.Status != "active" || domain.RootDomain == nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only active domains can change nameservers"})
		return
	}

	var req struct {
		Nameservers  []string        `json:"nameservers"`
		UseDefault   bool            `json:"use_default_nameservers"`
		Preset       string          `json:"plugin_id"`
		Personal     string          `json:"user_plugin_id"`
		WasmPersonal string          `json:"wasm_user_plugin_id"`
		WasmSite     string          `json:"wasm_plugin_id"`
		DomainInput  json.RawMessage `json:"domain_input,omitempty"`
	}

	// Even the manual legacy form only needs a few hostnames. Bound the
	// request before JSON decoding; allow ample space for existing clients.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	defaultNS := plugins.DefaultNS(h.cfg, domain.RootDomain)
	// Native and executable plugins have separate namespaces. Site WASM data
	// is private to operators and cannot be selected in a member operation.
	selectors := 0
	for _, selector := range []string{req.Personal, req.Preset, req.WasmPersonal} {
		if selector != "" {
			selectors++
		}
	}
	if (len(req.DomainInput) > 0 && req.WasmPersonal == "") || req.WasmSite != "" || selectors > 1 || (req.UseDefault && (selectors != 0 || len(req.Nameservers) > 0)) {
		pluginResult(c, plugins.ErrSettings)
		return
	}
	synchronous := selectors > 0 ||
		plugins.RemoteParent(domain.RootDomain) || domain.RootDomain.DNSPluginID != ""
	if synchronous {
		defer providerDeadline(c)()
	}
	if req.UseDefault {
		req.Nameservers = defaultNS
	}
	if req.Preset != "" || req.Personal != "" {
		var selected []string
		tx := h.db.WithContext(c.Request.Context())
		if req.Personal != "" {
			ns, err := plugins.PersonalNS(tx, h.cfg, userID, req.Personal, domain.FullDomain)
			if err != nil {
				pluginResult(c, err)
				return
			}
			selected = ns
		} else {
			p, err := plugins.Get(tx, h.cfg, req.Preset)
			if err != nil || p.Kind != plugins.Nameservers || !p.Enabled {
				pluginResult(c, plugins.ErrMissing)
				return
			}
			selected = p.Nameservers
		}
		if !sameNameservers(req.Nameservers, selected) {
			c.JSON(409, gin.H{"error": "NS 列表已更新，请重新确认"})
			return
		}
		req.Nameservers = selected
	}
	// 验证并规范化 nameservers（去空白、小写、去重、校验主机名）
	var approvedWasmNS []string
	if req.WasmPersonal != "" {
		if len(req.Nameservers) < 2 || len(req.Nameservers) > 8 {
			wasmResult(c, wasmstore.ErrInvalid)
			return
		}
		// Preserve the exact approved list until compared with the server's
		// newly computed result. Do not silently drop a repeated element.
		approvedWasmNS = append([]string(nil), req.Nameservers...)
	}
	normalized, err := normalizeNameservers(req.Nameservers)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.Nameservers = normalized

	isDefault := sameNameservers(normalized, defaultNS)
	// A provider preview may take several seconds. Lock and re-check ownership
	// before writing to any upstream. If the parent acknowledged the change,
	// retain that fact even when the local child operation fails.
	var syncProblem string
	err = withNameserverTransaction(c.Request.Context(), h.db, func(tx, workTx *gorm.DB) error {
		var current models.Domain
		if err := workTx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND user_id = ? AND status = ?", domain.ID, userID, "active").
			Take(&current).Error; err != nil {
			return err
		}
		if current.FullDomain != domain.FullDomain || current.RootDomainID != domain.RootDomainID ||
			!current.RegisteredAt.Equal(domain.RegisteredAt) {
			return gorm.ErrRecordNotFound
		}
		if req.WasmPersonal != "" {
			// Lock order: owned domain, then immutable package. State changes and
			// personal config writes take an exclusive package lock. Never hold
			// an execution slot while waiting on a DNS provider.
			ns, err := func() ([]string, error) {
				release, err := wasmstore.Acquire()
				if err != nil {
					return nil, err
				}
				defer release()
				return wasmstore.ResolveBound(workTx.Statement.Context, workTx, h.cfg, req.WasmPersonal, "user", userID, current.FullDomain, false, &wasmstore.ZoneContext{Domain: current.FullDomain, Kind: "registered", Status: "active"}, req.DomainInput)
			}()
			if err != nil {
				return err
			}
			if !sameNameservers(approvedWasmNS, ns) {
				return errWasmPreviewChanged
			}
		}
		current.RootDomain = domain.RootDomain
		var persistErr error
		syncProblem, persistErr = h.persistNameserverChange(tx, workTx, &current, normalized, isDefault, synchronous)
		return persistErr
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(409, gin.H{"error": "域名状态已变化，请刷新后重试"})
		return
	}
	if errors.Is(err, errWasmPreviewChanged) {
		c.JSON(409, gin.H{"error": errWasmPreviewChanged.Error()})
		return
	}
	if req.WasmPersonal != "" && wasmstore.IsPluginError(err) {
		wasmResult(c, err)
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to confirm nameservers; refresh the domain and verify DNS before retrying"})
		return
	}
	if syncProblem != "" {
		message := "委派未确认。请先核对父区当前 NS 和本地子区，不要假设更改已撤销。"
		switch syncProblem {
		case models.DNSChildSyncPending:
			message = "父区已接受新的 NS，但本站子区尚未同步。请核对解析状态，勿重复切换。"
		case models.DNSCleanupUnconfirmed:
			message = "此域名的释放或清理结果未确认，未发起新的委派。请先核对注册商及 DNS 状态。"
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": message, "code": syncProblem})
		return
	}
	if !synchronous {
		go h.updateDomainNSRecordsInPowerDNS(&domain, normalized, isDefault)
	}

	c.JSON(http.StatusOK, gin.H{
		"message":     "Nameservers updated successfully",
		"nameservers": req.Nameservers,
	})
}

// Keep the registration lock until its outcome has been saved. Provider calls
// and lock acquisition still honor the request's deadline and cancellation;
// only the local outcome update/commit gets a short independent grace window.
func withNameserverTransaction(ctx context.Context, db *gorm.DB, run func(tx, workTx *gorm.DB) error) error {
	workCtx, cancelWork := context.WithTimeout(ctx, 50*time.Second)
	defer cancelWork()
	if err := workCtx.Err(); err != nil {
		return err
	}
	deadline, _ := workCtx.Deadline()
	commitCtx, cancelCommit := context.WithDeadline(context.WithoutCancel(ctx), deadline.Add(5*time.Second))
	defer cancelCommit()
	return db.WithContext(commitCtx).Transaction(func(tx *gorm.DB) error {
		return run(tx, tx.WithContext(workCtx))
	})
}

// persistNameserverChange is called with the authorized current registration
// row locked for update. A provider rejection is reported *after* committing
// the reconciliation marker, not by rolling it back with the DB transaction.
func (h *DomainHandler) persistNameserverChange(tx, workTx *gorm.DB, current *models.Domain, ns []string, isDefault, synchronous bool) (string, error) {
	// A registrar release may already have taken effect. Do not send NS writes
	// for a registration whose ownership is now uncertain.
	if current.DNSSyncError != nil && *current.DNSSyncError == models.DNSCleanupUnconfirmed {
		return models.DNSCleanupUnconfirmed, nil
	}
	if err := workTx.Statement.Context.Err(); err != nil {
		return "", err // no remote operation has started
	}
	encoded, _ := json.Marshal(ns)
	changes := map[string]any{"nameservers": string(encoded), "use_default_nameservers": isDefault}
	failed := func(problem string, parentAcknowledged bool) (string, error) {
		state := map[string]any{"dns_synced": false, "dns_sync_error": problem}
		if parentAcknowledged {
			state["nameservers"], state["use_default_nameservers"] = string(encoded), isDefault
		}
		return problem, tx.Model(current).Updates(state).Error
	}
	parentAcknowledged := false
	if plugins.External(current.RootDomain) {
		pdns, e := plugins.DNSForDomain(workTx, h.cfg, current, h.pdns)
		if e != nil {
			return failed(models.DNSDelegationUnconfirmed, false)
		}
		if e = pdns.PreflightClaim(current.FullDomain); e != nil {
			return failed(models.DNSDelegationUnconfirmed, false)
		}
		if pdns.HasChildClaim() && isDefault && !current.UseDefaultNameservers {
			// Stage the local answers before redirecting an existing custom delegation.
			var previous []string
			if json.Unmarshal([]byte(current.Nameservers), &previous) != nil {
				return failed(models.DNSDelegationUnconfirmed, false)
			}
			if e := plugins.ConfirmRegistrarDelegation(workTx, h.cfg, current, previous); e != nil {
				// The previous change may already have succeeded; independently read
				// the requested state before treating it as an acknowledged switch.
				if e = plugins.ConfirmRegistrarDelegation(workTx, h.cfg, current, ns); e != nil {
					return failed(models.DNSDelegationUnconfirmed, false)
				}
			}
			if e := ensureRegistrarChildRecords(workTx, pdns.WithContext(workTx.Statement.Context), current, ns); e != nil {
				return failed(models.DNSDelegationUnconfirmed, false)
			}
		}
		if err := plugins.UpdateNameservers(workTx, h.cfg, current, ns); err != nil {
			return failed(models.DNSDelegationUnconfirmed, false)
		}
		parentAcknowledged = true
	}
	if synchronous {
		worker := *h
		worker.db = workTx
		if err := worker.applyDomainNameservers(current, ns, isDefault); err != nil {
			if parentAcknowledged || errors.Is(err, errParentApplied) {
				return failed(models.DNSChildSyncPending, true)
			}
			// Providers may write individual records. Do not infer rollback
			// from a timeout or an unconfirmed parent write.
			return failed(models.DNSDelegationUnconfirmed, false)
		}
	}
	if err := tx.Model(current).Updates(changes).Error; err != nil || !synchronous {
		return "", err
	}
	return "", refreshDomainDNSSyncStatus(tx, current.ID)
}

// RenewDomain 续费域名
func (h *DomainHandler) RenewDomain(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	domainID := c.Param("id")

	var domain models.Domain
	if err := h.db.Preload("RootDomain").First(&domain, domainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
		return
	}

	// 验证所有权
	if domain.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if domain.Status == "abuse" {
		c.JSON(http.StatusForbidden, gin.H{"error": "This domain has been flagged for abuse. All operations are disabled."})
		return
	}

	if domain.IsLifetime() {
		c.JSON(http.StatusConflict, gin.H{"code": "domain_is_lifetime", "error": "Lifetime domains do not require renewal"})
		return
	}

	var req struct {
		Years      int     `json:"years"`
		IsLifetime bool    `json:"is_lifetime"`
		CouponCode *string `json:"coupon_code"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 验证参数
	if !req.IsLifetime && (req.Years < 1 || req.Years > 10) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Years must be between 1 and 10"})
		return
	}

	// 如果是付费域名，需要创建续费订单
	if !domain.RootDomain.IsFree {
		// 计算价格
		var basePrice float64
		if req.IsLifetime {
			if domain.RootDomain.LifetimePrice == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Lifetime pricing not available"})
				return
			}
			basePrice = *domain.RootDomain.LifetimePrice
		} else {
			if domain.RootDomain.PricePerYear == nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Pricing not configured"})
				return
			}
			basePrice = *domain.RootDomain.PricePerYear * float64(req.Years)
		}

		// 应用优惠券
		var discountAmount float64
		var couponID *uint
		var couponCode *string

		if req.CouponCode != nil && *req.CouponCode != "" {
			var coupon models.Coupon
			if err := h.db.Where("UPPER(code) = UPPER(?)", *req.CouponCode).First(&coupon).Error; err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": "Coupon not found"})
				return
			}

			// 新注册优惠码不能续费叠加（MEETLEZIDOMAIN 仅限新注册）
			if err := couponRenewalError(&coupon); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}

			// 验证优惠券
			if err := h.validateCouponForOrder(&coupon, userID); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			if err := couponScopeError(&coupon, domain.RootDomain.Domain, req.Years, req.IsLifetime); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}

			// 应用折扣
			if coupon.DiscountType == "percentage" && coupon.DiscountValue != nil {
				discountAmount = basePrice * (*coupon.DiscountValue / 100.0)
			} else if coupon.DiscountType == "fixed" && coupon.DiscountValue != nil {
				discountAmount = math.Min(*coupon.DiscountValue, basePrice)
			} else if coupon.DiscountType == "quota_increase" {
				c.JSON(http.StatusBadRequest, gin.H{
					"error": "This coupon type cannot be used for renewals",
				})
				return
			}

			couponID = &coupon.ID
			couponCode = &coupon.Code
		}

		finalPrice := math.Max(0, basePrice-discountAmount)

		// 生成订单号
		orderNumber := h.generateOrderNumber()

		// 设置年数：如果是lifetime，使用100年满足数据库约束
		years := req.Years
		if req.IsLifetime {
			years = 100
		}

		// 创建续费订单（15分钟后过期）
		order := &models.Order{
			OrderNumber:    orderNumber,
			UserID:         userID,
			RootDomainID:   domain.RootDomainID,
			Subdomain:      domain.Subdomain,
			FullDomain:     domain.FullDomain,
			DomainID:       &domain.ID,
			Years:          years,
			IsLifetime:     req.IsLifetime,
			BasePrice:      basePrice,
			DiscountAmount: discountAmount,
			FinalPrice:     finalPrice,
			Status:         "pending",
			CouponID:       couponID,
			CouponCode:     couponCode,
			ExpiresAt:      timeutil.Now().Add(15 * time.Minute),
		}

		if err := h.db.Create(order).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create order"})
			return
		}

		// 如果最终价格为0或接近0（处理浮点精度问题），直接完成续费
		if finalPrice < 0.01 {
			now := timeutil.Now()
			order.Status = "paid"
			order.PaidAt = &now
			if err := h.db.Save(order).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update order status"})
				return
			}

			// 更新域名过期时间
			maxExpiry := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
			var newExpiry time.Time
			if req.IsLifetime {
				// Lifetime: 设置为100年后
				newExpiry = domain.ExpiresAt.AddDate(100, 0, 0)
			} else {
				newExpiry = domain.ExpiresAt.AddDate(req.Years, 0, 0)
			}
			if newExpiry.After(maxExpiry) {
				newExpiry = maxExpiry
			}

			if err := h.db.Model(&domain).Update("expires_at", newExpiry).Error; err != nil {
				fmt.Printf("Failed to update domain expires_at: %v\n", err)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to renew domain", "details": err.Error()})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"message":          "Domain renewed successfully",
				"requires_payment": false,
				"order_id":         order.ID,
				"order_number":     order.OrderNumber,
				"base_price":       basePrice,
				"discount_amount":  discountAmount,
				"final_price":      finalPrice,
				"coupon_applied":   couponID != nil,
				"years":            years,
				"new_expiry":       newExpiry,
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message":          "Renewal order created successfully",
			"requires_payment": finalPrice >= 0.01,
			"order_id":         order.ID,
			"order_number":     order.OrderNumber,
			"base_price":       basePrice,
			"discount_amount":  discountAmount,
			"final_price":      finalPrice,
			"coupon_applied":   couponID != nil,
			"years":            years,
		})
		return
	}

	// 免费域名直接续费
	maxExpiry := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	newExpiry := domain.ExpiresAt.AddDate(req.Years, 0, 0)
	if newExpiry.After(maxExpiry) {
		newExpiry = maxExpiry
	}
	if err := h.db.Model(&domain).Update("expires_at", newExpiry).Error; err != nil {
		fmt.Printf("Failed to update free domain expires_at: %v\n", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to renew domain", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":    "Domain renewed successfully",
		"new_expiry": newExpiry,
		"years":      req.Years,
	})
}

// validateCouponForOrder 验证订单优惠券
func (h *DomainHandler) validateCouponForOrder(coupon *models.Coupon, userID uint) error {
	now := timeutil.Now()

	// 检查是否激活
	if !coupon.IsActive {
		return fmt.Errorf("coupon is not active")
	}

	// 检查有效期
	if now.Before(coupon.ValidFrom) {
		return fmt.Errorf("coupon not yet valid")
	}
	if coupon.ValidUntil != nil && now.After(*coupon.ValidUntil) {
		return fmt.Errorf("coupon has expired")
	}

	// 检查使用次数
	if coupon.MaxUses > 0 && coupon.UsedCount >= coupon.MaxUses {
		return fmt.Errorf("coupon usage limit reached")
	}

	// 如果优惠券不可重复使用，检查用户是否已使用
	if !coupon.IsReusable {
		var usage models.CouponUsage
		if err := h.db.Where("coupon_id = ? AND user_id = ?", coupon.ID, userID).
			First(&usage).Error; err == nil {
			return fmt.Errorf("you have already used this coupon")
		}
	}

	return nil
}

// generateOrderNumber 生成订单号
func (h *DomainHandler) generateOrderNumber() string {
	// 格式: ORD + 时间戳 + 随机字符
	timestamp := timeutil.Now().Unix()
	randomBytes := make([]byte, 4)
	rand.Read(randomBytes)
	randomStr := hex.EncodeToString(randomBytes)
	return fmt.Sprintf("ORD%d%s", timestamp, randomStr[:8])
}

// TransferDomain 转移域名（站内转移）
func (h *DomainHandler) TransferDomain(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	domainID, e := strconv.ParseUint(c.Param("id"), 10, 64)
	if e != nil || domainID == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
		return
	}
	var req struct {
		Target string `json:"target" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Recipient required"})
		return
	}
	code := http.StatusInternalServerError
	var owner models.User
	var d models.Domain
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("RootDomain").First(&d, domainID).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				code = http.StatusNotFound
				return errors.New("Domain not found")
			}
			return e
		}
		if d.UserID != userID {
			code = http.StatusForbidden
			return errors.New("Access denied")
		}
		if d.Status == "abuse" {
			code = http.StatusForbidden
			return errors.New("This domain has been flagged for abuse. All operations are disabled.")
		}
		if d.RootDomain == nil || d.ReconciliationCode() != "" {
			code = http.StatusConflict
			return errors.New("Registration ownership is not confirmed")
		}
		if plugins.External(d.RootDomain) {
			provider, e := plugins.Get(tx, h.cfg, d.RootDomain.Provider)
			if e != nil || provider.Kind != plugins.Registrar || provider.Manifest.Backend != nil {
				// BackendRegistrar ownerRef is tied to the local account. Never just
				// change user_id: this ABI does not implement confirmed upstream transfer.
				code = http.StatusConflict
				return errors.New("The provider does not support verified account transfers")
			}
		}
		if e := tx.Where("email = ? OR username = ?", req.Target, req.Target).First(&owner).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				code = http.StatusNotFound
				return errors.New("Target user not found")
			}
			return e
		}
		if owner.ID == userID {
			code = http.StatusBadRequest
			return errors.New("Cannot transfer domain to yourself")
		}
		r := tx.Model(&models.Domain{}).Where("id=? AND user_id=?", d.ID, userID).Update("user_id", owner.ID)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			code = http.StatusConflict
			return errors.New("Domain ownership changed. Refresh and retry.")
		}
		return nil
	})
	if err != nil {
		message := "Failed to transfer domain"
		if code != http.StatusInternalServerError {
			message = err.Error()
		}
		c.JSON(code, gin.H{"error": message})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Domain transferred successfully", "new_owner": owner.Email, "domain": d.FullDomain})
}

// ListAllDomains 管理员：获取所有域名列表（所有用户的域名）
func (h *DomainHandler) ListAllDomains(c *gin.Context) {
	search := c.Query("search")
	status := c.Query("status") // 按状态筛选
	email := c.Query("email")   // 按邮箱精确筛选
	page := 1
	pageSize := 20

	if p := c.Query("page"); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			page = parsed
		}
	}
	if ps := c.Query("page_size"); ps != "" {
		if parsed, err := strconv.Atoi(ps); err == nil && parsed > 0 && parsed <= 100 {
			pageSize = parsed
		}
	}

	// 注意：管理员查看所有域名，不限制user_id
	query := h.db.Model(&models.Domain{})

	// 状态筛选
	if status != "" && (status == "active" || status == "expired" || status == "suspended") {
		query = query.Where("status = ?", status)
	}

	// 邮箱精确筛选
	if email != "" {
		query = query.Joins("LEFT JOIN users ON users.id = domains.user_id").
			Where("users.email = ?", email)
	}

	// 搜索功能：支持按域名、子域名、用户名、邮箱搜索
	if search != "" {
		query = query.Joins("LEFT JOIN users ON users.id = domains.user_id").
			Where("domains.full_domain LIKE ? OR domains.subdomain LIKE ? OR users.username LIKE ? OR users.email LIKE ?",
				"%"+search+"%", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}

	// 计算总数
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count domains"})
		return
	}

	// 分页查询（重新构建query以包含Preload）
	var domains []models.Domain

	domainQuery := h.db.Preload("RootDomain").Preload("User")

	// 状态筛选
	if status != "" && (status == "active" || status == "expired" || status == "suspended" || status == "abuse") {
		domainQuery = domainQuery.Where("status = ?", status)
	}

	// 邮箱精确筛选
	if email != "" {
		domainQuery = domainQuery.Joins("LEFT JOIN users ON users.id = domains.user_id").
			Where("users.email = ?", email)
	}

	if search != "" {
		domainQuery = domainQuery.Joins("LEFT JOIN users ON users.id = domains.user_id").
			Where("domains.full_domain LIKE ? OR domains.subdomain LIKE ? OR users.username LIKE ? OR users.email LIKE ?",
				"%"+search+"%", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}

	// 如果指定了 email，不分页，返回所有匹配结果
	if email != "" {
		if err := domainQuery.Order("domains.created_at DESC").Find(&domains).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch domains"})
			return
		}
	} else {
		// 没有指定 email，正常分页
		offset := (page - 1) * pageSize
		if err := domainQuery.Order("domains.created_at DESC").Offset(offset).Limit(pageSize).Find(&domains).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch domains"})
			return
		}
	}

	responses := make([]*models.DomainResponse, len(domains))
	for i, domain := range domains {
		responses[i] = domain.ToResponse()
	}

	// 构建响应
	response := gin.H{
		"domains": responses,
	}

	// 只有没有指定 email 时才返回分页信息
	if email == "" {
		totalPages := int(total) / pageSize
		if int(total)%pageSize != 0 {
			totalPages++
		}
		response["pagination"] = gin.H{
			"page":        page,
			"page_size":   pageSize,
			"total":       total,
			"total_pages": totalPages,
		}
	} else {
		// 指定 email 时，只返回总数
		response["total"] = total
	}

	c.JSON(http.StatusOK, response)
}

// GetDomainStatusStats 管理员：获取域名状态统计
func (h *DomainHandler) GetDomainStatusStats(c *gin.Context) {
	type StatusCount struct {
		Status string `json:"status"`
		Count  int64  `json:"count"`
	}

	var stats []StatusCount
	if err := h.db.Model(&models.Domain{}).
		Select("status, COUNT(*) as count").
		Group("status").
		Find(&stats).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get status stats"})
		return
	}

	// 构建统计结果，确保所有状态都有值
	statusMap := map[string]int64{
		"active":    0,
		"expired":   0,
		"suspended": 0,
		"abuse":     0,
	}

	for _, stat := range stats {
		statusMap[stat.Status] = stat.Count
	}

	// 计算总数
	total := int64(0)
	for _, count := range statusMap {
		total += count
	}

	c.JSON(http.StatusOK, gin.H{
		"total":     total,
		"active":    statusMap["active"],
		"expired":   statusMap["expired"],
		"suspended": statusMap["suspended"],
		"abuse":     statusMap["abuse"],
	})
}

// userLevelOrder 返回用户等级对应的数值（数值越大等级越高）
func userLevelOrder(level string) int {
	switch level {
	case "basic":
		return 1
	case "member":
		return 2
	case "regular":
		return 3
	case "leader":
		return 4
	default: // normal
		return 0
	}
}

// isValidSubdomain 验证子域名格式
func isValidSubdomain(subdomain string) bool {
	// 长度检查
	if len(subdomain) < 3 || len(subdomain) > 63 {
		return false
	}

	// 格式检查：字母、数字、连字符，不能以连字符开头或结尾
	pattern := `^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
	matched, _ := regexp.MatchString(pattern, subdomain)
	return matched
}

// defaultBlacklist is the fallback when no DB setting is found
var defaultBlacklist = []string{
	"abuse", "account", "accounts", "admin", "airdrop", "alipay", "alpha", "amazon",
	"api", "app", "apple", "assets", "auth", "autoconfig", "autodiscover", "bank",
	"bbs", "beta", "bilibili", "billing", "binance", "blog", "bonus", "bravo",
	"cdn", "charlie", "checkout", "claim", "console", "crypto", "dashboard", "demo",
	"dev", "dns", "dns1", "dns2", "docs", "douyin", "exchange", "feok",
	"forum", "free", "ftp", "gift", "git", "github", "google", "grafana",
	"health", "help", "hostmaster", "huobi", "imap", "internal", "invoice", "jd",
	"lezi", "lezi-fun", "loc", "localhost", "login", "mail", "manage", "microsoft",
	"moderator", "monitor", "mx", "nloc", "noc", "nodeloc", "nodeloc-official", "ns",
	"ns1", "ns2", "ns3", "oauth", "official", "okx", "order", "panel",
	"pay", "payment", "paypal", "pop", "postmaster", "private", "prize", "prod",
	"prometheus", "proxy", "qq", "rdap", "refund", "registrar", "registry", "root",
	"secure", "security", "security-check", "service", "shop", "signin", "signup", "smtp",
	"ssh", "sso", "staff", "stage", "staging", "static", "status", "store",
	"support", "system", "taobao", "team", "test", "token", "verification", "verify",
	"vpn", "wallet", "webmail", "webmaster", "wechat", "whois", "wiki", "www",
	"yunamo",
}

// isBlacklisted 检查子域名是否在黑名单中（黑名单从 system_settings 读取）
func isBlacklisted(db *gorm.DB, subdomain string) bool {
	raw := models.GetSettingValue(db, "subdomain_blacklist", "")

	var list []string
	if raw == "" {
		list = defaultBlacklist
	} else {
		for _, entry := range strings.Split(raw, ",") {
			entry = strings.TrimSpace(entry)
			if entry != "" {
				list = append(list, entry)
			}
		}
	}

	for _, word := range list {
		if subdomain == word {
			return true
		}
	}
	return false
}

// Admin Root Domain Management

// ListAllRootDomains 管理员：获取所有根域名列表
func (h *DomainHandler) ListAllRootDomains(c *gin.Context) {
	var rootDomains []models.RootDomain
	if err := h.db.Order("priority DESC, id ASC").Find(&rootDomains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch root domains"})
		return
	}

	if err := h.annotateProviders(rootDomains); err != nil {
		pluginResult(c, err)
		return
	}

	// Older API versions silently default an unknown lifetime grant to one year.
	c.JSON(http.StatusOK, gin.H{"root_domains": rootDomains, "supports_lifetime_grants": true})
}

// CreateRootDomain 管理员：创建根域名
func (h *DomainHandler) CreateRootDomain(c *gin.Context) {
	var req struct {
		Domain                string   `json:"domain" binding:"required"`
		Provider              string   `json:"provider"`
		DNSPluginID           string   `json:"dns_plugin_id"`
		ParentPluginID        string   `json:"parent_plugin_id"`
		Description           *string  `json:"description"`
		Priority              int      `json:"priority"`
		IsActive              bool     `json:"is_active"`
		IsHot                 bool     `json:"is_hot"`
		IsNew                 bool     `json:"is_new"`
		IsFree                bool     `json:"is_free"`
		MinUserLevel          string   `json:"min_user_level"`
		PricePerYear          *float64 `json:"price_per_year"`
		LifetimePrice         *float64 `json:"lifetime_price"`
		UseDefaultNameservers bool     `json:"use_default_nameservers"`
		Nameservers           []string `json:"nameservers"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 检查域名是否已存在
	var existing models.RootDomain
	if err := h.db.Where("domain = ?", req.Domain).First(&existing).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "Root domain already exists"})
		return
	}

	// 设置 nameservers
	var nameserversJSON string
	if req.UseDefaultNameservers {
		// 使用默认 NS
		defaultNS := h.cfg.DNS.DefaultNameservers()
		nsBytes, err := json.Marshal(defaultNS)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to encode default nameservers"})
			return
		}
		nameserversJSON = string(nsBytes)
	} else {
		// 使用自定义 NS
		if len(req.Nameservers) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Nameservers required when not using default"})
			return
		}
		normalized, err := normalizeNameservers(req.Nameservers)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		nsBytes, err := json.Marshal(normalized)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to encode nameservers"})
			return
		}
		nameserversJSON = string(nsBytes)
	}

	minLevel := req.MinUserLevel
	if minLevel == "" {
		minLevel = "normal"
	}

	rootDomain := &models.RootDomain{
		Domain:                req.Domain,
		Provider:              req.Provider,
		DNSPluginID:           req.DNSPluginID,
		ParentPluginID:        req.ParentPluginID,
		Description:           req.Description,
		Priority:              req.Priority,
		IsActive:              req.IsActive,
		IsHot:                 req.IsHot,
		IsNew:                 req.IsNew,
		IsFree:                req.IsFree,
		MinUserLevel:          minLevel,
		PricePerYear:          req.PricePerYear,
		LifetimePrice:         req.LifetimePrice,
		UseDefaultNameservers: req.UseDefaultNameservers,
		Nameservers:           nameserversJSON,
	}

	if plugins.External(rootDomain) && !req.IsFree && (req.PricePerYear == nil || *req.PricePerYear <= 0) && (req.LifetimePrice == nil || *req.LifetimePrice <= 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "付费后缀需填写年价或终身价格"})
		return
	}
	// Only bind new roots. Changing a live provider would redirect owner data
	// and existing orders to a different upstream.
	if (req.ParentPluginID != "" || req.DNSPluginID != "") && (!req.UseDefaultNameservers || !plugins.ValidZone(req.Domain) || (req.ParentPluginID != "" && plugins.External(rootDomain))) {
		pluginResult(c, plugins.ErrSettings)
		return
	}
	if req.ParentPluginID != "" || req.DNSPluginID != "" {
		defer providerDeadline(c)()
	}
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		lock := func(id string) (plugins.Plugin, error) {
			return plugins.Get(tx.Clauses(clause.Locking{Strength: "UPDATE"}), h.cfg, id)
		}
		if req.ParentPluginID != "" {
			parent, err := lock(req.ParentPluginID)
			if err != nil {
				return err
			}
			if !parent.Enabled || parent.Kind != plugins.Delegation {
				return plugins.ErrSettings
			}
			if _, err := parent.ZoneNS(c.Request.Context(), req.Domain); err != nil {
				return err
			}
		}
		var server plugins.Plugin
		if req.DNSPluginID != "" {
			p, err := lock(req.DNSPluginID)
			if err != nil {
				return err
			}
			if !p.Enabled || p.Kind != plugins.DNS {
				return plugins.ErrSettings
			}
			server = p
			data, _ := json.Marshal(p.Nameservers)
			rootDomain.Nameservers = string(data)
		}
		if plugins.External(rootDomain) {
			p, err := plugins.Get(tx.Clauses(clause.Locking{Strength: "UPDATE"}), h.cfg, req.Provider)
			if err != nil {
				return err
			}
			if p.Kind != plugins.Registrar || !p.Enabled || !slices.Contains(p.Manifest.Suffixes, req.Domain) || !req.UseDefaultNameservers {
				return plugins.ErrSuffix
			}
		}
		if err := tx.Create(rootDomain).Error; err != nil {
			return err
		}
		if req.DNSPluginID != "" && !plugins.RemoteParent(rootDomain) {
			client, err := server.DNSClient()
			if err != nil {
				return err
			}
			if err = client.CreateZone(req.Domain, ensureCanonicalNS(server.Nameservers)); err != nil {
				return plugins.ErrDNSUnavailable
			}
		}
		// GORM applies default:true to zero bool fields on Create.
		if !req.IsFree || !req.IsActive {
			rootDomain.IsFree, rootDomain.IsActive = req.IsFree, req.IsActive
			return tx.Model(rootDomain).Updates(map[string]any{"is_free": req.IsFree, "is_active": req.IsActive}).Error
		}
		return nil
	})
	if err != nil {
		pluginResult(c, err)
		return
	}

	// 在 PowerDNS 中创建 Zone
	var nameservers []string
	if err := json.Unmarshal([]byte(nameserversJSON), &nameservers); err == nil && !plugins.RemoteParent(rootDomain) && req.DNSPluginID == "" {
		if err := h.pdns.CreateZone(req.Domain, ensureCanonicalNS(nameservers)); err != nil {
			fmt.Printf("Warning: Failed to create PowerDNS zone for %s: %v\n", req.Domain, err)
		}
	}

	c.JSON(http.StatusCreated, gin.H{
		"message":     "Root domain created successfully",
		"root_domain": rootDomain,
	})
}

// UpdateRootDomain 管理员：更新根域名
func (h *DomainHandler) UpdateRootDomain(c *gin.Context) {
	id := c.Param("id")

	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return
	}

	var req struct {
		DNSPluginID           *string  `json:"dns_plugin_id"`
		ParentPluginID        *string  `json:"parent_plugin_id"`
		Description           *string  `json:"description"`
		Priority              *int     `json:"priority"`
		IsActive              *bool    `json:"is_active"`
		IsHot                 *bool    `json:"is_hot"`
		IsNew                 *bool    `json:"is_new"`
		IsFree                *bool    `json:"is_free"`
		MinUserLevel          *string  `json:"min_user_level"`
		PricePerYear          *float64 `json:"price_per_year"`
		LifetimePrice         *float64 `json:"lifetime_price"`
		UseDefaultNameservers *bool    `json:"use_default_nameservers"`
		Nameservers           []string `json:"nameservers"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if (req.DNSPluginID != nil && *req.DNSPluginID != rootDomain.DNSPluginID) || (req.ParentPluginID != nil && *req.ParentPluginID != rootDomain.ParentPluginID) {
		pluginResult(c, plugins.ErrPinned)
		return
	}
	if (plugins.RemoteParent(&rootDomain) || rootDomain.DNSPluginID != "") && req.UseDefaultNameservers != nil && !*req.UseDefaultNameservers {
		c.JSON(400, gin.H{"error": "插件后缀必须使用本站默认 NS"})
		return
	}
	// 更新字段
	updates := make(map[string]interface{})
	selectFields := []string{}

	if req.Description != nil {
		updates["description"] = *req.Description
		selectFields = append(selectFields, "description")
	}
	if req.Priority != nil {
		updates["priority"] = *req.Priority
		selectFields = append(selectFields, "priority")
	}
	if req.IsActive != nil {
		updates["is_active"] = *req.IsActive
		selectFields = append(selectFields, "is_active")
	}
	if req.IsHot != nil {
		updates["is_hot"] = *req.IsHot
		selectFields = append(selectFields, "is_hot")
	}
	if req.IsNew != nil {
		updates["is_new"] = *req.IsNew
		selectFields = append(selectFields, "is_new")
	}
	if req.IsFree != nil {
		updates["is_free"] = *req.IsFree
		selectFields = append(selectFields, "is_free")
	}
	if req.PricePerYear != nil {
		updates["price_per_year"] = *req.PricePerYear
		selectFields = append(selectFields, "price_per_year")
	}
	if req.LifetimePrice != nil {
		updates["lifetime_price"] = *req.LifetimePrice
		selectFields = append(selectFields, "lifetime_price")
	}
	if req.MinUserLevel != nil {
		updates["min_user_level"] = *req.MinUserLevel
		selectFields = append(selectFields, "min_user_level")
	}
	if req.UseDefaultNameservers != nil {
		updates["use_default_nameservers"] = *req.UseDefaultNameservers
		selectFields = append(selectFields, "use_default_nameservers")

		// 如果切换到使用默认 NS，更新 nameservers
		if *req.UseDefaultNameservers {
			defaultNS := plugins.DefaultNS(h.cfg, &rootDomain)
			nsBytes, err := json.Marshal(defaultNS)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to encode default nameservers"})
				return
			}
			updates["nameservers"] = string(nsBytes)
			selectFields = append(selectFields, "nameservers")
		} else {
			// 如果切换到自定义 NS，需要提供 nameservers
			if len(req.Nameservers) > 0 {
				normalized, err := normalizeNameservers(req.Nameservers)
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				nsBytes, err := json.Marshal(normalized)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to encode nameservers"})
					return
				}
				updates["nameservers"] = string(nsBytes)
				selectFields = append(selectFields, "nameservers")
			}
		}
	}

	if err := h.db.Model(&rootDomain).Select(selectFields).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update root domain"})
		return
	}

	// Reload the root domain to get fresh data
	if err := h.db.First(&rootDomain, id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload root domain"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":     "Root domain updated successfully",
		"root_domain": rootDomain,
	})
}

// DeleteRootDomain 管理员：删除根域名
func (h *DomainHandler) DeleteRootDomain(c *gin.Context) {
	id := c.Param("id")

	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return
	}

	// 检查是否有子域名在使用
	var count int64
	h.db.Model(&models.Domain{}).Where("root_domain_id = ?", id).Count(&count)
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("Cannot delete: %d domains are using this root domain", count)})
		return
	}

	pdns, resolveErr := plugins.DNSForRoot(h.db, h.cfg, &rootDomain, h.pdns)
	if resolveErr != nil {
		pluginResult(c, resolveErr)
		return
	}
	if err := h.db.Delete(&rootDomain).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete root domain"})
		return
	}

	// 从 PowerDNS 删除 Zone
	if !plugins.RemoteParent(&rootDomain) {
		if err := pdns.DeleteZone(rootDomain.Domain); err != nil {
			fmt.Printf("Warning: Failed to delete PowerDNS zone for %s: %v\n", rootDomain.Domain, err)
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "Root domain deleted successfully"})
}

// rootDomainDNSSECStatus 汇总根域名 zone 的 DNSSEC 状态。
// 根域名的 DS 需要由管理员手动配置到上级注册商，因此这里返回 DS 内容供复制。
func (h *DomainHandler) rootDomainDNSSECStatus(rootDomain *models.RootDomain) gin.H {
	supported := plugins.DNSSECSupported(h.db, h.cfg, rootDomain)
	status := gin.H{
		"supported":   supported,
		"can_enable":  supported,
		"domain":      rootDomain.Domain,
		"zone_exists": false,
		"enabled":     false,
		"keys":        []interface{}{},
		"ds_records":  []string{},
	}
	pdns, resolveErr := plugins.DNSForRoot(h.db, h.cfg, rootDomain, h.pdns)
	if resolveErr != nil {
		status["can_enable"] = false
		status["error"] = "DNS provider unavailable"
		return status
	}
	zone, err := pdns.GetZoneInfo(rootDomain.Domain)
	if err != nil {
		if !powerdns.IsNotFound(err) {
			status["can_enable"] = false
			status["error"] = "Could not read signing status"
		}
		return status
	}
	status["zone_exists"] = true
	if !zone.DNSsec {
		return status
	}
	status["enabled"] = true

	cryptoKeys, err := pdns.GetCryptoKeys(rootDomain.Domain)
	if err != nil {
		return status
	}
	status["keys"] = dnssecKeyView(cryptoKeys)
	ds := []string{}
	for _, k := range cryptoKeys {
		if k.Active && k.Published {
			ds = append(ds, k.DS...)
		}
	}
	status["ds_records"] = ds
	return status
}

// Plugin drivers own the delegation. Local parent-zone maintenance must
// never create, repair or remove another provider's DNS records.
func (h *DomainHandler) localParent(c *gin.Context) (models.RootDomain, bool) {
	var rd models.RootDomain
	if err := h.db.First(&rd, c.Param("id")).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return rd, false
	}
	if plugins.RemoteParent(&rd) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Parent zone is managed by the registration provider"})
		return rd, false
	}
	return rd, true
}

// GetRootDomainDNSSEC 管理员：获取根域名 DNSSEC 状态与 DS 记录
func (h *DomainHandler) GetRootDomainDNSSEC(c *gin.Context) {
	rootDomain, ok := h.localParent(c)
	if !ok {
		return
	}
	status := h.rootDomainDNSSECStatus(&rootDomain)
	if status["error"] != nil {
		c.JSON(http.StatusBadGateway, status)
		return
	}
	delegationRepairMu.Lock()
	if st := delegationRepairStatus[rootDomain.ID]; st != nil {
		copyStatus := *st
		copyStatus.Errors = append([]string{}, st.Errors...)
		status["repair"] = copyStatus
	}
	if st := orphanCleanupStatus[rootDomain.ID]; st != nil {
		copyStatus := *st
		copyStatus.Errors = append([]string{}, st.Errors...)
		status["orphan_cleanup"] = copyStatus
	}
	delegationRepairMu.Unlock()
	c.JSON(http.StatusOK, status)
}

// EnableRootDomainDNSSEC 管理员：为根域名 zone 启用 DNSSEC。
// 子域名的 DS 只有在根域名自身已签名、且根域名的 DS 已在注册商处配置时才能形成完整信任链。
func (h *DomainHandler) EnableRootDomainDNSSEC(c *gin.Context) {
	rootDomain, ok := h.localParent(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A concurrent admin edit must not change the binding between checking
		// support and sending the authoritative zone mutation.
		var current models.RootDomain
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, rootDomain.ID).Error; err != nil {
			return err
		}
		if current.Domain != rootDomain.Domain || !plugins.DNSSECSupported(tx, h.cfg, &current) {
			return errDNSSECUnsupported
		}
		pdns, err := plugins.DNSForRoot(tx, h.cfg, &current, h.pdns)
		if err != nil {
			return err
		}
		pdns = pdns.WithContext(ctx)
		var nameservers []string
		_ = json.Unmarshal([]byte(current.Nameservers), &nameservers)
		if len(nameservers) == 0 {
			nameservers = plugins.DefaultNS(h.cfg, &current)
		}
		if err := pdns.EnsureZone(current.Domain, ensureCanonicalNS(nameservers)); err != nil {
			return err
		}
		if err := pdns.EnableDNSSEC(current.Domain); err != nil {
			return err
		}
		rootDomain = current
		return nil
	})
	if errors.Is(err, errDNSSECUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{"error": errDNSSECUnsupported.Error(), "can_enable": false})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Could not confirm DNSSEC activation. Refresh the root domain status."})
		return
	}

	status := h.rootDomainDNSSECStatus(&rootDomain)
	status["message"] = fmt.Sprintf("DNSSEC enabled for %s. Publish the DS records at your registrar to complete the chain of trust.", rootDomain.Domain)
	c.JSON(http.StatusOK, status)
}

// DisableRootDomainDNSSEC 管理员：为根域名 zone 禁用 DNSSEC。
// 调用前必须先在注册商处删除 DS 记录，否则整个根域名及其所有子域名都会解析失败。
func (h *DomainHandler) DisableRootDomainDNSSEC(c *gin.Context) {
	rootDomain, ok := h.localParent(c)
	if !ok {
		return
	}

	pdns, resolveErr := plugins.DNSForRoot(h.db, h.cfg, &rootDomain, h.pdns)
	if resolveErr != nil {
		pluginResult(c, resolveErr)
		return
	}
	if err := pdns.DisableDNSSEC(rootDomain.Domain); err != nil && !powerdns.IsNotFound(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to disable DNSSEC: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":     fmt.Sprintf("DNSSEC disabled for %s", rootDomain.Domain),
		"domain":      rootDomain.Domain,
		"zone_exists": true,
		"supported":   plugins.DNSSECSupported(h.db, h.cfg, &rootDomain),
		"can_enable":  plugins.DNSSECSupported(h.db, h.cfg, &rootDomain),
		"enabled":     false,
		"keys":        []interface{}{},
		"ds_records":  []string{},
	})
}

// DelegationRepairStatus 记录一次批量委派修复的进度/结果
type DelegationRepairStatus struct {
	Running    bool      `json:"running"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	Total      int       `json:"total"`
	Delegated  int       `json:"delegated"`
	WithDS     int       `json:"with_ds"`
	NoZone     int       `json:"no_zone"`
	Suspended  int       `json:"suspended"`
	Errors     []string  `json:"errors"`
}

// OrphanCleanupStatus 记录一次孤儿 zone 清理的进度/结果
type OrphanCleanupStatus struct {
	Running    bool      `json:"running"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	Total      int       `json:"total"`
	Deleted    int       `json:"deleted"`
	Errors     []string  `json:"errors"`
}

var orphanCleanupStatus = map[uint]*OrphanCleanupStatus{}

// findOrphanZones 返回 PowerDNS 中位于根域名之下、但数据库里已无对应有效域名的 zone 及根域中的 NS 委派。
func (h *DomainHandler) findOrphanZones(rootDomain *models.RootDomain) ([]string, error) {
	pdns, resolveErr := plugins.DNSForRoot(h.db, h.cfg, rootDomain, h.pdns)
	if resolveErr != nil {
		return nil, resolveErr
	}
	zones, err := pdns.ListZones()
	if err != nil {
		return nil, fmt.Errorf("failed to list PowerDNS zones: %w", err)
	}
	var live []string
	if err := h.db.Model(&models.Domain{}).
		Where("root_domain_id = ? AND status <> ?", rootDomain.ID, "deleted").
		Pluck("full_domain", &live).Error; err != nil {
		return nil, fmt.Errorf("failed to load domains: %w", err)
	}
	liveSet := make(map[string]bool, len(live))
	for _, d := range live {
		liveSet[strings.ToLower(d)] = true
	}
	suffix := "." + strings.ToLower(rootDomain.Domain)
	seen := map[string]bool{}
	var orphans []string
	add := func(fqdn string) {
		name := strings.ToLower(strings.TrimSuffix(fqdn, "."))
		if !strings.HasSuffix(name, suffix) || liveSet[name] || seen[name] {
			return
		}
		seen[name] = true
		orphans = append(orphans, name)
	}
	for _, z := range zones {
		add(z.Name)
	}
	// Delegations of domains using external nameservers have no child zone,
	// so they only show up as NS RRsets in the root zone. Left behind, they
	// keep resolving to whoever now controls those nameservers.
	root, err := pdns.GetZone(rootDomain.Domain)
	if err != nil {
		return nil, fmt.Errorf("failed to load root zone %s: %w", rootDomain.Domain, err)
	}
	for _, rrset := range root.RRsets {
		if rrset.Type == "NS" {
			add(rrset.Name)
		}
	}
	sort.Strings(orphans)
	return orphans, nil
}

// ListOrphanZones 管理员：列出根域名下的孤儿 zone（预览，不做修改）
func (h *DomainHandler) ListOrphanZones(c *gin.Context) {
	rootDomain, ok := h.localParent(c)
	if !ok {
		return
	}
	orphans, err := h.findOrphanZones(&rootDomain)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if orphans == nil {
		orphans = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"root_domain": rootDomain.Domain, "count": len(orphans), "zones": orphans})
}

// CleanupOrphanZones 管理员：删除孤儿 zone 及其在父区中的 NS/DS 委派（异步）。
// 孤儿 zone 仍会被 PowerDNS 应答（已签名的还会因缺少 DS 而 SERVFAIL），
// 但数据库中已没有对应域名，属于历史遗留，应清理为 NXDOMAIN。
func (h *DomainHandler) CleanupOrphanZones(c *gin.Context) {
	rootDomain, ok := h.localParent(c)
	if !ok {
		return
	}
	orphans, err := h.findOrphanZones(&rootDomain)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	pdns, resolveErr := plugins.DNSForRoot(h.db, h.cfg, &rootDomain, h.pdns)
	if resolveErr != nil {
		pluginResult(c, resolveErr)
		return
	}
	delegationRepairMu.Lock()
	if st := orphanCleanupStatus[rootDomain.ID]; st != nil && st.Running {
		delegationRepairMu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "An orphan zone cleanup is already running for this root domain", "orphan_cleanup": st})
		return
	}
	status := &OrphanCleanupStatus{Running: true, StartedAt: time.Now(), Total: len(orphans), Errors: []string{}}
	orphanCleanupStatus[rootDomain.ID] = status
	delegationRepairMu.Unlock()

	go func() {
		addError := func(format string, args ...interface{}) {
			msg := fmt.Sprintf(format, args...)
			fmt.Printf("[orphan-cleanup] %s\n", msg)
			delegationRepairMu.Lock()
			if len(status.Errors) < 50 {
				status.Errors = append(status.Errors, msg)
			}
			delegationRepairMu.Unlock()
		}
		// Parent first: once NS/DS are gone the names fall back to NXDOMAIN
		// even if a zone deletion below fails.
		if err := pdns.RemoveDelegations(rootDomain.Domain, orphans); err != nil {
			addError("failed to remove delegations: %v", err)
		}
		for _, zone := range orphans {
			if err := pdns.DeleteZone(zone); err != nil && !powerdns.IsNotFound(err) {
				addError("%s: %v", zone, err)
				continue
			}
			delegationRepairMu.Lock()
			status.Deleted++
			delegationRepairMu.Unlock()
		}
		delegationRepairMu.Lock()
		status.Running = false
		status.FinishedAt = time.Now()
		delegationRepairMu.Unlock()
		fmt.Printf("[orphan-cleanup] %s: deleted %d/%d orphan zones\n", rootDomain.Domain, status.Deleted, status.Total)
	}()

	c.JSON(http.StatusAccepted, gin.H{
		"message":        fmt.Sprintf("Cleanup of %d orphan zones under %s started", len(orphans), rootDomain.Domain),
		"orphan_cleanup": status,
	})
}

var (
	delegationRepairMu     sync.Mutex
	delegationRepairStatus = map[uint]*DelegationRepairStatus{}
)

// RepairRootDomainDelegations 管理员：为根域名下所有子域名重新发布父区委派。
//
// 历史子 zone 只是在 PowerDNS 里独立存在，父区中没有 NS/DS 记录。父区签名后，
// 验证型解析器无法证明这些子域名是"不安全委派"，已签名的子域名会直接 SERVFAIL。
// 此接口一次性补齐：默认 NS 的子 zone 发布 NS（已签名者附带 DS），
// 自定义 NS 的域名发布其 NS。任务异步执行，进度通过 GET /dnssec 查询。
func (h *DomainHandler) RepairRootDomainDelegations(c *gin.Context) {
	rootDomain, ok := h.localParent(c)
	if !ok {
		return
	}
	if !rootDomain.UseDefaultNameservers {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Root domain is served by external nameservers"})
		return
	}

	var domains []models.Domain
	if err := h.db.Where("root_domain_id = ?", rootDomain.ID).Find(&domains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load domains"})
		return
	}

	delegationRepairMu.Lock()
	if st := delegationRepairStatus[rootDomain.ID]; st != nil && st.Running {
		delegationRepairMu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "A delegation repair is already running for this root domain", "repair": st})
		return
	}
	status := &DelegationRepairStatus{Running: true, StartedAt: time.Now(), Total: len(domains), Errors: []string{}}
	delegationRepairStatus[rootDomain.ID] = status
	delegationRepairMu.Unlock()

	go h.runDelegationRepair(rootDomain, domains, status)

	c.JSON(http.StatusAccepted, gin.H{
		"message": fmt.Sprintf("Delegation repair started for %d domains under %s", len(domains), rootDomain.Domain),
		"repair":  status,
	})
}

func (h *DomainHandler) runDelegationRepair(rootDomain models.RootDomain, domains []models.Domain, status *DelegationRepairStatus) {
	addError := func(format string, args ...interface{}) {
		msg := fmt.Sprintf(format, args...)
		fmt.Printf("[delegation-repair] %s\n", msg)
		delegationRepairMu.Lock()
		if len(status.Errors) < 50 {
			status.Errors = append(status.Errors, msg)
		}
		delegationRepairMu.Unlock()
	}
	finish := func() {
		delegationRepairMu.Lock()
		status.Running = false
		status.FinishedAt = time.Now()
		delegationRepairMu.Unlock()
	}

	pdns, resolveErr := plugins.DNSForRoot(h.db, h.cfg, &rootDomain, h.pdns)
	if resolveErr != nil {
		addError("%v", resolveErr)
		finish()
		return
	}
	zones, err := pdns.ListZones()
	if err != nil {
		addError("failed to list PowerDNS zones: %v", err)
		finish()
		return
	}
	signed := map[string]bool{}
	for _, z := range zones {
		signed[strings.ToLower(strings.TrimSuffix(z.Name, "."))] = z.DNSsec
	}

	defaultNS := ensureCanonicalNS(plugins.DefaultNS(h.cfg, &rootDomain))
	var delegations []powerdns.Delegation
	for _, d := range domains {
		name := strings.ToLower(d.FullDomain)
		if !d.UseDefaultNameservers {
			var ns []string
			if d.Nameservers != "" {
				_ = json.Unmarshal([]byte(d.Nameservers), &ns)
			}
			normalized, err := normalizeNameservers(ns)
			if err != nil {
				addError("%s: invalid custom nameservers %v (%v); skipped", d.FullDomain, ns, err)
				continue
			}
			delegations = append(delegations, powerdns.Delegation{Child: d.FullDomain, Nameservers: ensureCanonicalNS(normalized)})
			continue
		}

		isSigned, hasZone := signed[name]
		if !hasZone {
			// No child zone (domain never had records). A delegation to a
			// nonexistent zone would turn NXDOMAIN into REFUSED, so leave it.
			delegationRepairMu.Lock()
			status.NoZone++
			delegationRepairMu.Unlock()
			continue
		}
		del := powerdns.Delegation{Child: d.FullDomain, Nameservers: defaultNS}
		if isSigned {
			ds, err := pdns.ActiveDSRecords(d.FullDomain)
			if err != nil {
				addError("%s: failed to read DS: %v", d.FullDomain, err)
			} else {
				del.DS = ds
			}
			if err := pdns.EnableAPIRectify(d.FullDomain); err != nil {
				addError("%s: failed to enable api-rectify: %v", d.FullDomain, err)
			}
		}
		delegations = append(delegations, del)
	}

	failed := 0
	if err := pdns.SetDelegations(rootDomain.Domain, delegations); err != nil {
		var partial *powerdns.DelegationErrors
		if errors.As(err, &partial) {
			// The rest of the batch was published; only report the bad ones.
			failed = len(partial.Failures)
			for _, f := range partial.Failures {
				addError("%v", f)
			}
		} else {
			addError("failed to publish delegations in %s: %v", rootDomain.Domain, err)
			finish()
			return
		}
	}

	delegationRepairMu.Lock()
	status.Delegated = len(delegations) - failed
	for _, d := range delegations {
		if len(d.DS) > 0 {
			status.WithDS++
		}
	}
	delegationRepairMu.Unlock()

	// Re-apply suspension: newly published delegations would otherwise make
	// suspended domains resolvable again.
	for i := range domains {
		if domains[i].Status != "suspended" {
			continue
		}
		if err := pdns.SetDomainSuspended(rootDomain.Domain, domains[i].FullDomain, true); err != nil {
			addError("%s: failed to re-apply suspension: %v", domains[i].FullDomain, err)
			continue
		}
		delegationRepairMu.Lock()
		status.Suspended++
		delegationRepairMu.Unlock()
	}
	fmt.Printf("[delegation-repair] %s: %d delegations published (%d with DS, %d without zone)\n",
		rootDomain.Domain, status.Delegated, status.WithDS, status.NoZone)
	finish()
}

// ListDomainsByRootDomain 管理员：获取某个根域名下的所有域名
func (h *DomainHandler) ListDomainsByRootDomain(c *gin.Context) {
	rootDomainID := c.Param("id")
	search := c.Query("search")

	// 验证根域名存在
	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, rootDomainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return
	}

	page := 1
	pageSize := 50
	if p, err := strconv.Atoi(c.Query("page")); err == nil && p > 0 {
		page = p
	}
	if ps, err := strconv.Atoi(c.Query("page_size")); err == nil && ps > 0 && ps <= 200 {
		pageSize = ps
	}

	filtered := func() *gorm.DB {
		q := h.db.Model(&models.Domain{}).Where("root_domain_id = ?", rootDomain.ID)
		if search != "" {
			q = q.Where("subdomain ILIKE ? OR full_domain ILIKE ?",
				"%"+search+"%", "%"+search+"%")
		}
		return q
	}

	var total int64
	if err := filtered().Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count domains"})
		return
	}

	var domains []models.Domain
	if err := filtered().Preload("User").Preload("RootDomain").
		Order("created_at DESC").Order("id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&domains).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch domains"})
		return
	}

	responses := make([]*models.DomainResponse, len(domains))
	for i, domain := range domains {
		responses[i] = domain.ToResponse()
	}

	totalPages := int((total + int64(pageSize) - 1) / int64(pageSize))
	c.JSON(http.StatusOK, gin.H{
		"domains":     responses,
		"root_domain": rootDomain,
		"pagination": gin.H{
			"page":        page,
			"page_size":   pageSize,
			"total":       total,
			"total_pages": totalPages,
		},
	})
}

// AdminUpdateDomainStatus 管理员：更新域名状态
func (h *DomainHandler) AdminUpdateDomainStatus(c *gin.Context) {
	domainID := c.Param("id")

	var req struct {
		Status string  `json:"status" binding:"required,oneof=active suspended"`
		Reason *string `json:"reason"` // 挂起原因（当 status 为 suspended 时可选）
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 如果是挂起操作且没有提供原因，返回错误
	if req.Status == "suspended" && (req.Reason == nil || *req.Reason == "") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Reason is required when suspending a domain"})
		return
	}

	var domain models.Domain
	if err := h.db.Preload("User").Preload("RootDomain").First(&domain, domainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Domain not found"})
		return
	}

	oldStatus := domain.Status
	now := timeutil.Now()

	// 更新域名状态
	updates := map[string]interface{}{
		"status": req.Status,
	}

	if req.Status == "suspended" {
		// 挂起域名：记录时间和原因
		updates["suspended_at"] = now
		updates["suspend_reason"] = *req.Reason

		// 记录到 suspend_history 表
		history := models.SuspendHistory{
			DomainID: domain.ID,
			Reason:   "Manual suspension by admin",
			Details:  *req.Reason,
		}
		h.db.Create(&history)
	} else if req.Status == "active" && oldStatus == "suspended" {
		// 激活域名：清除挂起信息
		updates["suspended_at"] = nil
		updates["suspend_reason"] = nil
		updates["first_failed_at"] = nil // 同时清除失败记录
	}

	if err := h.db.Model(&domain).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update domain status"})
		return
	}

	// 同步 PowerDNS：挂起时停止解析（子 zone 记录 + 父区委派/历史记录），激活时恢复
	if domain.RootDomain != nil {
		suspended := req.Status == "suspended"
		go func() {
			pdns, resolveErr := plugins.DNSForDomain(h.db, h.cfg, &domain, h.pdns)
			if resolveErr != nil {
				markDomainDNSSyncFailed(h.db, domain.ID, resolveErr)
				return
			}
			var err error
			if plugins.RemoteParent(domain.RootDomain) {
				err = plugins.SetSuspended(h.db, h.cfg, pdns, &domain, suspended)
			} else {
				err = pdns.SetDomainSuspended(domain.RootDomain.Domain, domain.FullDomain, suspended)
			}
			if err != nil {
				fmt.Printf("Warning: Failed to %s resolution in PowerDNS for %s: %v\n",
					map[bool]string{true: "suspend", false: "restore"}[suspended], domain.FullDomain, err)
			}
		}()
	}

	// 联动 CyberPanel：同步主机账号状态
	if h.cpHandler != nil {
		go func() {
			if req.Status == "suspended" {
				h.cpHandler.SuspendAccountByDomain(domain.ID)
			} else if req.Status == "active" && oldStatus == "suspended" {
				h.cpHandler.UnsuspendAccountByDomain(domain.ID)
			}
		}()
	}

	// 重新加载域名数据以返回最新信息
	if err := h.db.Preload("User").Preload("RootDomain").First(&domain, domainID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload domain"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Domain status updated",
		"domain":  domain.ToResponse(),
	})
}

// deleteAllDNSRecordsForDomain 删除域名的所有 DNS 记录（从数据库和 PowerDNS）
func (h *DomainHandler) deleteAllDNSRecordsForDomain(db *gorm.DB, domain *models.Domain) error {
	// Delegation and zone cleanup must run even when the domain has no user
	// records. Otherwise empty/stale zones and orphaned DS records accumulate.
	if domain.RootDomain != nil {
		pdns, resolveErr := plugins.DNSForDomain(db, h.cfg, domain, h.pdns)
		if resolveErr != nil {
			return resolveErr
		}
		if plugins.CloudParent(domain.RootDomain) {
			if err := plugins.SetCloudNS(db, h.cfg, domain, nil); err != nil {
				return err
			}
			if domain.UseDefaultNameservers {
				if err := pdns.DeleteZone(domain.FullDomain); err != nil && !powerdns.IsNotFound(err) {
					return err
				}
			}
		} else if plugins.External(domain.RootDomain) {
			// 合作后缀：调上游 delete 释放名字，再删本地 child zone。
			if err := pdns.PreflightClaim(domain.FullDomain); err != nil {
				return err
			}
			if err := plugins.Delete(db, h.cfg, domain, false); err != nil {
				return err
			}
			if err := pdns.DeleteZone(domain.FullDomain); err != nil && !powerdns.IsNotFound(err) {
				return fmt.Errorf("failed to delete child DNS zone: %w", err)
			}
		} else {
			if err := pdns.RemoveDelegation(domain.RootDomain.Domain, domain.FullDomain); err != nil {
				return fmt.Errorf("failed to remove DNS delegation: %w", err)
			}
			if domain.UseDefaultNameservers {
				if err := pdns.DeleteZone(domain.FullDomain); err != nil && !powerdns.IsNotFound(err) {
					return fmt.Errorf("failed to delete child DNS zone: %w", err)
				}
			}
		}
	}

	// 从数据库删除所有 DNS 记录
	if err := db.Where("domain_id = ?", domain.ID).Delete(&models.DNSRecord{}).Error; err != nil {
		return fmt.Errorf("failed to delete DNS records from database: %w", err)
	}

	return nil
}

// AdminDeleteDomain 管理员：删除域名
func (h *DomainHandler) AdminDeleteDomain(c *gin.Context) {
	domainID := c.Param("id")

	domain, err := h.deleteDomainExclusive(domainID, nil, true)
	if err != nil {
		writeDomainDeleteError(c, err)
		return
	}

	// 减少根域名注册计数
	h.db.Model(&models.RootDomain{}).Where("id = ?", domain.RootDomainID).
		UpdateColumn("registration_count", gorm.Expr("GREATEST(registration_count - 1, 0)"))

	c.JSON(http.StatusOK, gin.H{"message": "Domain deleted successfully"})
}

// AdminCreateDomainForUser 管理员为指定用户新增域名（绕过配额和付费限制）
func (h *DomainHandler) AdminCreateDomainForUser(c *gin.Context) {
	var req models.AdminCreateDomainRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 默认注册年限为 1 年
	years := req.Years
	if years <= 0 {
		years = 1
	}

	// 验证目标用户存在
	var user models.User
	if err := h.db.First(&user, req.UserID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	// 验证根域名存在且启用
	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, req.RootDomainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return
	}

	if !rootDomain.IsActive {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Root domain is not active"})
		return
	}

	// 验证子域名格式
	if !isValidSubdomain(req.Subdomain) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid subdomain format"})
		return
	}

	fullDomain := fmt.Sprintf("%s.%s", req.Subdomain, rootDomain.Domain)

	// 检查域名是否已存在（非软删除）
	var activeCheck models.Domain
	if err := h.db.Where("full_domain = ?", fullDomain).First(&activeCheck).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "Domain already registered"})
		return
	}

	registrarSnapshot, snapErr := plugins.PrepareRegistrar(h.db, h.cfg, &rootDomain, user.ID, req.Subdomain, req.Registrar, "admin")
	if snapErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": snapErr.Error()})
		return
	}
	// A previous adapter write may have completed before the host transaction
	// committed. Fulfillment rechecks owner, intent and NS under the dispatch fence.
	if e := plugins.FreezeRegistrationDefaults(h.cfg, &rootDomain, registrarSnapshot); e != nil {
		pluginResult(c, e)
		return
	}
	if registrarSnapshot == "" && !precheckPlugin(c, h.db, h.cfg, &rootDomain, req.Subdomain) {
		return
	}

	// 检查是否存在软删除记录（唯一约束仍生效，需要先恢复再更新）
	var deletedDomain models.Domain
	hasSoftDeleted := h.db.Unscoped().Where("full_domain = ? AND deleted_at IS NOT NULL", fullDomain).First(&deletedDomain).Error == nil

	// 事务创建域名
	var domain models.Domain
	err := h.db.Transaction(func(tx *gorm.DB) error {
		now := timeutil.Now()
		expiresAt := now.AddDate(years, 0, 0)
		if req.IsLifetime {
			expiresAt = models.LifetimeExpiry()
		}
		if hasSoftDeleted {
			// 恢复软删除记录并更新字段
			updates := map[string]interface{}{
				"user_id":                 req.UserID,
				"root_domain_id":          req.RootDomainID,
				"subdomain":               req.Subdomain,
				"status":                  "active",
				"registered_at":           now,
				"expires_at":              expiresAt,
				"auto_renew":              false,
				"nameservers":             rootDomain.Nameservers,
				"use_default_nameservers": rootDomain.UseDefaultNameservers,
				"dns_synced":              false,
				"dns_sync_error":          plugins.RegistrarPending(registrarSnapshot),
				"first_failed_at":         nil,
				"first_ssl_failed_at":     nil,
				"suspended_at":            nil,
				"suspend_reason":          nil,
				"deleted_at":              nil,
				"reminder_sent_30d":       false,
				"reminder_sent_7d":        false,
			}
			if err := tx.Unscoped().Model(&deletedDomain).Updates(updates).Error; err != nil {
				return err
			}
			domain = deletedDomain
		} else {
			domain = models.Domain{
				UserID:                req.UserID,
				RootDomainID:          req.RootDomainID,
				Subdomain:             req.Subdomain,
				FullDomain:            fullDomain,
				Status:                "active",
				RegisteredAt:          now,
				ExpiresAt:             expiresAt,
				AutoRenew:             false,
				Nameservers:           rootDomain.Nameservers,
				UseDefaultNameservers: rootDomain.UseDefaultNameservers,
				DNSSynced:             false,
				DNSSyncError:          plugins.RegistrarPending(registrarSnapshot),
			}
			if err := tx.Create(&domain).Error; err != nil {
				return err
			}
		}

		// 更新根域名注册计数
		if err := tx.Model(&rootDomain).
			UpdateColumn("registration_count", gorm.Expr("registration_count + ?", 1)).Error; err != nil {
			return err
		}

		if err := plugins.RegisterWithIntent(tx, h.cfg, &rootDomain, user.ID, req.Subdomain, true, registrarSnapshot, nil, "admin"); err != nil {
			return err
		}
		return tx.Preload("RootDomain").First(&domain, domain.ID).Error
	})

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create domain"})
		return
	}

	// 在 PowerDNS 中配置域名 NS 记录
	if domain.RootDomain != nil {
		var nameservers []string
		if err := json.Unmarshal([]byte(domain.Nameservers), &nameservers); err == nil {
			go h.updateDomainNSRecordsInPowerDNS(&domain, nameservers, domain.UseDefaultNameservers)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Domain created successfully",
		"domain":  domain.ToResponse(),
	})
}

// CleanupExpiredDomains 自动清理过期域名
// 删除过期超过指定天数的域名及其 DNS 记录
func (h *DomainHandler) CleanupExpiredDomains(daysAfterExpiry int) {
	if daysAfterExpiry <= 0 {
		daysAfterExpiry = 30 // 默认过期 30 天后删除
	}

	cutoffTime := timeutil.Now().AddDate(0, 0, -daysAfterExpiry)

	fmt.Printf("Starting cleanup of domains expired before %s...\n", cutoffTime.Format("2006-01-02 15:04:05"))

	// 查找过期超过指定天数的域名
	var expiredDomains []models.Domain
	if err := h.db.Preload("RootDomain").
		Where("expires_at < ? AND status != ?", cutoffTime, "suspended").
		Find(&expiredDomains).Error; err != nil {
		fmt.Printf("Error querying expired domains: %v\n", err)
		return
	}

	if len(expiredDomains) == 0 {
		fmt.Println("No expired domains to clean up.")
		return
	}

	fmt.Printf("Found %d expired domains to clean up.\n", len(expiredDomains))

	successCount := 0
	failCount := 0

	for _, domain := range expiredDomains {
		fmt.Printf("Cleaning up domain: %s (expired at %s)\n",
			domain.FullDomain, domain.ExpiresAt.Format("2006-01-02"))

		_, err := h.deleteDomainExclusive(domain.ID, func(locked *models.Domain) error {
			if locked.IsLifetime() || !locked.ExpiresAt.Before(cutoffTime) || locked.Status == "suspended" {
				return fmt.Errorf("domain no longer eligible for expiry cleanup")
			}
			return nil
		}, false)
		if err != nil {
			fmt.Printf("Error: Failed to delete domain %s: %v\n", domain.FullDomain, err)
			failCount++
			continue
		}

		// 减少根域名注册计数
		if domain.RootDomainID > 0 {
			h.db.Model(&models.RootDomain{}).Where("id = ?", domain.RootDomainID).
				UpdateColumn("registration_count", gorm.Expr("GREATEST(registration_count - 1, 0)"))
		}

		successCount++
	}

	fmt.Printf("Cleanup completed: %d domains deleted, %d failed.\n", successCount, failCount)
}

// updateDomainNSRecordsInPowerDNS 更新域名在 PowerDNS root zone 中的 NS 记录
// 默认和自定义 nameservers 都必须在 root zone 中存在 NS 委派。
// 默认 NS 另外由本 PowerDNS 实例托管独立的 child zone。
func (h *DomainHandler) updateDomainNSRecordsInPowerDNS(domain *models.Domain, nameservers []string, isDefault bool) {
	if domain.RootDomain != nil && plugins.External(domain.RootDomain) {
		marker, e := plugins.RegistrarChildMarker(h.db, h.cfg, domain)
		if e != nil {
			return
		}
		if marker != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			_ = h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				var current models.Domain
				if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("RootDomain").First(&current, domain.ID).Error; e != nil {
					return e
				}
				if !current.RegisteredAt.Equal(domain.RegisteredAt) || current.UserID != domain.UserID || current.Status != "active" || current.UseDefaultNameservers != isDefault || current.Nameservers != domain.Nameservers || current.RootDomain == nil || current.RootDomain.Provider != domain.RootDomain.Provider {
					return nil
				}
				switch current.ReconciliationCode() {
				case models.DNSCleanupUnconfirmed, models.DNSDelegationUnconfirmed:
					return nil
				}
				worker := *h
				worker.db = tx
				if e := worker.applyDomainNameservers(&current, nameservers, isDefault); e != nil {
					return tx.Model(&current).Updates(map[string]interface{}{"dns_synced": false, "dns_sync_error": models.DNSChildSyncPending}).Error
				}
				return refreshDomainDNSSyncStatus(tx, current.ID)
			})
			return
		}
	}
	if err := h.applyDomainNameservers(domain, nameservers, isDefault); err != nil {
		fmt.Printf("Warning: Failed to update NS records for %s in PowerDNS: %v\n", domain.FullDomain, err)
		markDomainDNSSyncFailed(h.db, domain.ID, err)
		return
	}
	refreshDomainDNSSyncStatus(h.db, domain.ID)
}

// applyDomainNameservers 区分父区已更新与未知结果；远端写入不随数据库回滚。
// （自定义 NS 时先整体替换委派、成功后才删本地 child zone）。
func (h *DomainHandler) applyDomainNameservers(domain *models.Domain, nameservers []string, isDefault bool) error {
	if domain.RootDomain == nil {
		return fmt.Errorf("root domain not loaded for %s", domain.FullDomain)
	}
	pdns, resolveErr := plugins.DNSForDomain(h.db, h.cfg, domain, h.pdns)
	if resolveErr != nil {
		return resolveErr
	}
	pdns = pdns.WithContext(h.db.Statement.Context)
	rootDomain := domain.RootDomain.Domain
	subdomainFQDN := domain.FullDomain

	if pdns.HasChildClaim() {
		if isDefault {
			nameservers = plugins.DefaultNS(h.cfg, domain.RootDomain)
		}
		// The FreeDNS registrar must see the owned child with initial records
		// before switching away from the registry-hosted records.
		if isDefault {
			marker, err := plugins.RegistrarChildMarker(h.db, h.cfg, domain)
			if err != nil {
				return err
			}
			if handled, err := plugins.MaterializeFreeDNS(h.db, h.cfg, domain, nameservers, pdns, marker); handled || err != nil {
				return err
			}
		}
		if err := plugins.ConfirmRegistrarDelegation(h.db, h.cfg, domain, nameservers); err != nil {
			return err
		}
		if isDefault {
			return ensureRegistrarChildRecords(h.db, pdns, domain, nameservers)
		}
		err := pdns.DeleteZone(domain.FullDomain)
		if powerdns.IsNotFound(err) {
			return nil
		}
		return err
	}
	// 默认 NS：先确保 child zone 可提供权威应答，再发布父区委派。
	if isDefault {
		defaultNS := ensureCanonicalNS(plugins.DefaultNS(h.cfg, domain.RootDomain))
		// 合作方后缀父区不在我们手里：只建 child zone，委派由上游注册时写入
		if plugins.RemoteParent(domain.RootDomain) {
			if err := pdns.EnsureZone(subdomainFQDN, defaultNS); err != nil {
				return err
			}
			if plugins.CloudParent(domain.RootDomain) {
				return plugins.SetCloudNS(h.db, h.cfg, domain, defaultNS)
			}
			return nil
		}
		if err := pdns.EnsureDelegatedZone(subdomainFQDN, rootDomain, defaultNS); err != nil {
			return fmt.Errorf("create delegated zone for %s: %w", subdomainFQDN, err)
		}
		return nil
	}

	// 使用自定义 NS
	if plugins.RemoteParent(domain.RootDomain) {
		if plugins.CloudParent(domain.RootDomain) {
			if err := plugins.SetCloudNS(h.db, h.cfg, domain, nameservers); err != nil {
				return err
			}
		}
		// 委派已由上游 update 完成；本地只删 child zone
		if err := pdns.DeleteZone(subdomainFQDN); err != nil && !powerdns.IsNotFound(err) {
			return errParentApplied
		}
		return nil
	}
	// 1. 先移除本地 child zone 的旧 DS，避免自定义服务被旧信任链标记为 BOGUS。
	if err := pdns.UnpublishDSFromParentZone(subdomainFQDN, rootDomain); err != nil {
		return fmt.Errorf("remove old DS records for %s: %w", subdomainFQDN, err)
	}

	// 2. 整体替换父区委派（新 NS 一次写入，失败时旧委派原样保留）。
	if err := pdns.SetDelegation(rootDomain, subdomainFQDN, ensureCanonicalNS(nameservers)); err != nil {
		return fmt.Errorf("set NS records for %s: %w", subdomainFQDN, err)
	}

	// 3. 委派已生效后删除子域名的独立 zone（如果存在；不存在不是错误）。
	if err := pdns.DeleteZone(subdomainFQDN); err != nil && !powerdns.IsNotFound(err) {
		return errParentApplied
	}
	return nil
}
