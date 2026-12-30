package handler

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"opendomain/plugins"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/pkg/timeutil"
)

// OrderHandler 订单处理器
type OrderHandler struct {
	db  *gorm.DB
	cfg *config.Config
}

// NewOrderHandler 创建订单处理器
func NewOrderHandler(db *gorm.DB, cfg *config.Config) *OrderHandler {
	return &OrderHandler{
		db:  db,
		cfg: cfg,
	}
}

// CalculatePrice 计算价格
func (h *OrderHandler) CalculatePrice(c *gin.Context) {
	var req models.OrderCalculateRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 获取根域名
	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, req.RootDomainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return
	}

	if req.Scene != "renewal" && !allowNewOrder(c, h.db, h.cfg, &rootDomain) {
		return
	}

	// 检查是否为免费域名
	if rootDomain.IsFree {
		if len(req.CouponIDs) > 0 || req.CouponCode != nil && *req.CouponCode != "" {
			bad(c, 400, "No discount coupon is needed for a free domain")
			return
		}
		c.JSON(http.StatusOK, models.PriceCalculationResponse{
			BasePrice:      0,
			DiscountAmount: 0,
			FinalPrice:     0,
			CouponApplied:  false,
		})
		return
	}

	// 计算基础价格
	var basePrice float64
	if req.IsLifetime {
		if rootDomain.LifetimePrice == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Lifetime pricing not available for this domain"})
			return
		}
		basePrice = *rootDomain.LifetimePrice
	} else {
		if rootDomain.PricePerYear == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Pricing not configured for this domain"})
			return
		}
		basePrice = *rootDomain.PricePerYear * float64(req.Years)
	}

	uid, ok := middleware.GetUserID(c)
	if !ok {
		bad(c, 401, "Unauthorized")
		return
	}
	if req.CouponCode != nil && *req.CouponCode != "" {
		bad(c, 400, "Redeem codes in the coupon wallet; select coupon_ids at checkout")
		return
	}
	scene := req.Scene
	if scene == "" {
		scene = "registration"
	}
	if scene != "registration" && scene != "renewal" {
		bad(c, 400, "Unknown coupon scenario")
		return
	}
	if scene == "renewal" {
		var d models.Domain
		if req.DomainID == 0 || h.db.Select("id").Where("id=? AND user_id=? AND root_domain_id=?", req.DomainID, uid, rootDomain.ID).Take(&d).Error != nil {
			bad(c, 404, "Domain not found")
			return
		}
	}
	if !req.IsLifetime && req.Years < 1 {
		bad(c, 400, "Years must be between 1 and 10")
		return
	}
	base := int64(math.Round(basePrice * 100))
	if base < 0 || base > 9999999999 {
		bad(c, 400, "Invalid price")
		return
	}
	lines, rem, e := calculateWallet(h.db.WithContext(c.Request.Context()), uid, req.CouponIDs, &rootDomain, scene, req.Years, req.IsLifetime, base, false)
	if e != nil {
		walletFailure(c, e)
		return
	}
	if len(lines) > 0 {
		if e := compatibleWalletPayment(h.db, h.cfg, rem); e != nil {
			walletFailure(c, e)
			return
		}
	}
	c.JSON(200, models.PriceCalculationResponse{BasePrice: float64(base) / 100, FinalPrice: float64(rem) / 100, DiscountAmount: float64(base-rem) / 100, CouponApplied: len(lines) > 0, Coupons: lines})
}

// CreateOrder 创建订单
func (h *OrderHandler) CreateOrder(c *gin.Context) {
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

	var req models.OrderCreateRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	hash := walletIntent(req)
	if prev, e := existingWalletOrder(h.db, userID, req.RequestKey, hash, false); e != nil {
		walletFailure(c, e)
		return
	} else if prev != nil {
		c.JSON(200, gin.H{"order": prev.ToResponse(), "replayed": true})
		return
	}
	if req.InitialNS != nil {
		c.JSON(http.StatusConflict, gin.H{"code": "default_nameservers_only", "error": checkoutDefaultNSOnly})
		return
	}

	// 获取根域名并检查等级要求
	var rootDomain models.RootDomain
	if err := h.db.First(&rootDomain, req.RootDomainID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Root domain not found"})
		return
	}
	if userLevelOrder(user.UserLevel) < userLevelOrder(rootDomain.MinUserLevel) {
		c.JSON(http.StatusForbidden, gin.H{
			"error":          "Your account level is too low to register under this domain",
			"required_level": rootDomain.MinUserLevel,
			"your_level":     user.UserLevel,
		})
		return
	}

	// 检查是否为免费域名
	if rootDomain.IsFree {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "This domain is free. Please use the regular registration endpoint.",
		})
		return
	}

	// 构建完整域名
	fullDomain := fmt.Sprintf("%s.%s", req.Subdomain, rootDomain.Domain)

	orderNumber := h.generateOrderNumber()
	registrarSnapshot, snapErr := plugins.PrepareRegistrar(h.db, h.cfg, &rootDomain, userID, req.Subdomain, req.Registrar, orderNumber)
	if snapErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": snapErr.Error()})
		return
	}
	// 检查域名是否已被注册
	var existingDomain models.Domain
	if err := h.db.Where("full_domain = ?", fullDomain).First(&existingDomain).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "Domain already registered"})
		return
	}

	if !rootDomain.IsActive {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Root domain is not active"})
		return
	}
	if !precheckPlugin(c, h.db, h.cfg, &rootDomain, req.Subdomain) {
		return
	}

	// 检查子域名格式及黑名单
	if isBlacklisted(h.db, req.Subdomain) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("Subdomain '%s' is reserved and cannot be registered", req.Subdomain),
		})
		return
	}

	// 计算价格
	var basePrice float64
	if req.IsLifetime {
		if rootDomain.LifetimePrice == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Lifetime pricing not available"})
			return
		}
		basePrice = *rootDomain.LifetimePrice
	} else {
		if rootDomain.PricePerYear == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Pricing not configured"})
			return
		}
		basePrice = *rootDomain.PricePerYear * float64(req.Years)
	}

	if req.CouponCode != nil && *req.CouponCode != "" {
		bad(c, 400, "Redeem codes in the coupon wallet; select coupon_ids at checkout")
		return
	}
	if !req.IsLifetime && req.Years < 1 {
		bad(c, 400, "Years must be between 1 and 10")
		return
	}
	// 设置年数：如果是lifetime，使用100年满足数据库约束
	years := req.Years
	if req.IsLifetime {
		years = 100
	}

	// 创建订单（15分钟后过期）
	order := &models.Order{
		WalletRequestKey: req.RequestKey, WalletRequestHash: hash, RegistrarSnapshot: registrarSnapshot,
		OrderNumber:  orderNumber,
		UserID:       userID,
		Subdomain:    req.Subdomain,
		RootDomainID: req.RootDomainID,
		FullDomain:   fullDomain,
		Years:        years,
		IsLifetime:   req.IsLifetime,
		BasePrice:    basePrice,
		Status:       "pending",
		ExpiresAt:    timeutil.Now().Add(15 * time.Minute),
	}

	if e := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if prev, e := existingWalletOrder(tx, userID, req.RequestKey, hash, true); e != nil {
			return e
		} else if prev != nil {
			*order = *prev
			return nil
		}
		return createWalletOrder(tx, order, req.CouponIDs, &rootDomain, "registration", req.ExpectedFinalMinor, h.cfg)
	}); e != nil {
		walletFailure(c, e)
		return
	}
	// 预加载关联数据
	h.db.Preload("RootDomain").First(order, order.ID)

	c.JSON(http.StatusCreated, gin.H{
		"message": "Order created successfully",
		"order":   order.ToResponse(),
	})
}

// GetOrder 获取订单详情
func (h *OrderHandler) GetOrder(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	orderID := c.Param("id")

	var order models.Order
	if err := h.db.Preload("RootDomain").Preload("Payment").
		Where("id = ? AND user_id = ?", orderID, userID).
		First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	c.JSON(http.StatusOK, order.ToResponse())
}

// ListMyOrders 列出我的订单
func (h *OrderHandler) ListMyOrders(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	// 分页参数
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := c.Query("status")

	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	offset := (page - 1) * pageSize

	// 构建查询
	query := h.db.Model(&models.Order{}).Where("user_id = ?", userID)
	if status != "" {
		query = query.Where("status = ?", status)
	}

	// 获取总数
	var total int64
	query.Count(&total)

	// 获取订单列表
	var orders []models.Order
	if err := query.Preload("RootDomain").Preload("Payment").
		Order("created_at DESC").
		Limit(pageSize).Offset(offset).
		Find(&orders).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch orders"})
		return
	}

	// 转换为响应格式
	var orderResponses []*models.OrderResponse
	for i := range orders {
		orderResponses = append(orderResponses, orders[i].ToResponse())
	}

	c.JSON(http.StatusOK, gin.H{
		"orders":    orderResponses,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// CancelOrder 取消订单
func (h *OrderHandler) CancelOrder(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	orderID := c.Param("id")

	var order models.Order
	if err := h.db.Where("id = ? AND user_id = ?", orderID, userID).First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	// 只能取消待支付或已过期的订单
	if order.Status != "pending" && order.Status != "expired" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Only pending or expired orders can be cancelled"})
		return
	}

	e := h.db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(rowLock).Where("id=? AND user_id=?", order.ID, userID).Take(&order).Error; e != nil {
			return e
		}
		if order.Status != "pending" && order.Status != "expired" {
			return walletErr("Order status changed; refresh before cancelling")
		}
		if order.WalletCheckout {
			var n int64
			if e := tx.Model(&adapterRoute{}).Where("order_id=?", order.ID).Count(&n).Error; e != nil {
				return e
			}
			if n == 0 {
				// Pre-adapter native attempts may have a payment but no adapter route.
				if e := tx.Model(&models.Payment{}).Where("order_id=? AND status NOT IN ?", order.ID, []string{"failed", "refunded"}).Count(&n).Error; e != nil {
					return e
				}
			}
			if n > 0 {
				return walletErr("Payment already initiated; confirm the result before cancelling")
			}
		}
		if e := tx.Model(&order).Update("status", "cancelled").Error; e != nil {
			return e
		}
		order.Status = "cancelled"
		return releaseSafe(tx, &order)
	})
	if e != nil {
		walletFailure(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "Order cancelled successfully",
		"order":   order.ToResponse(),
	})
}

// CleanupExpiredOrders 清理过期订单（后台任务）
func (h *OrderHandler) CleanupExpiredOrders() error {
	result := h.db.Model(&models.Order{}).
		Where("status = ? AND expires_at < ?", "pending", timeutil.Now()).
		Update("status", "expired")

	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected > 0 {
		fmt.Printf("Cleaned up %d expired orders\n", result.RowsAffected)
	}

	return nil
}

// generateOrderNumber 生成订单号
func (h *OrderHandler) generateOrderNumber() string {
	// 格式: ORD + 时间戳 + 随机字符
	timestamp := timeutil.Now().Unix()
	randomBytes := make([]byte, 4)
	rand.Read(randomBytes)
	randomStr := hex.EncodeToString(randomBytes)
	return fmt.Sprintf("ORD%d%s", timestamp, randomStr[:8])
}

// ListAllOrders 管理员：获取所有订单
func (h *OrderHandler) ListAllOrders(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := c.Query("status")
	search := c.Query("search")

	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	offset := (page - 1) * pageSize

	query := h.db.Model(&models.Order{}).
		Preload("User").
		Preload("RootDomain")

	if status != "" {
		query = query.Where("status = ?", status)
	}

	// 搜索功能：支持按订单号、用户名、邮箱、域名搜索
	if search != "" {
		query = query.Joins("LEFT JOIN users ON users.id = orders.user_id").
			Where("orders.order_number LIKE ? OR orders.subdomain LIKE ? OR users.username LIKE ? OR users.email LIKE ?",
				"%"+search+"%", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}

	var total int64
	query.Count(&total)

	var orders []models.Order
	if err := query.Order("created_at DESC").
		Limit(pageSize).
		Offset(offset).
		Find(&orders).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch orders"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"orders": orders,
		"pagination": gin.H{
			"page":       page,
			"page_size":  pageSize,
			"total":      total,
			"total_page": int(math.Ceil(float64(total) / float64(pageSize))),
		},
	})
}
