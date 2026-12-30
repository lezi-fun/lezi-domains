package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

// PaymentHandler 支付处理器
type PaymentHandler struct {
	db               *gorm.DB
	cfg              *config.Config
	pdns             *powerdns.Client
	nativeClient     *http.Client // nil uses the normal gateway transport
	adapterTransport func(context.Context, string, string, string, string, url.Values, []byte) (json.RawMessage, error)
}

// NewPaymentHandler 创建支付处理器
func NewPaymentHandler(db *gorm.DB, cfg *config.Config) *PaymentHandler {
	return &PaymentHandler{
		db:   db,
		cfg:  cfg,
		pdns: powerdns.NewClientWithTSIG(cfg.PowerDNS.APIURL, cfg.PowerDNS.APIKey, cfg.PowerDNS.TSIGKeyName),
	}
}

// InitiatePayment 发起支付
func (h *PaymentHandler) InitiatePayment(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	// 支付通道未配置时友好提示，避免调用 NodeLoc API 报错
	if h.cfg.Payment.NodelocPaymentID == "" || h.cfg.Payment.NodelocSecretKey == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "支付通道尚未开通，请稍后再试",
			"code":  "payment_not_configured",
		})
		return
	}

	orderID := c.Param("orderId")

	// 获取订单
	var order models.Order
	if err := h.db.Preload("RootDomain").Where("id = ? AND user_id = ?", orderID, userID).First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	if order.DomainID == nil && !allowNewOrder(c, h.db, h.cfg, order.RootDomain) {
		return
	}
	if order.DomainID == nil && order.InitialNameservers != "" {
		if _, _, err := orderNS(&order, order.RootDomain); err != nil {
			c.JSON(409, gin.H{"error": errInitialNS.Error()})
			return
		}
	}

	// 部署前已创建的续费订单也不能再用新注册优惠码叠加（尚未扣款时拦截）
	if order.DomainID != nil {
		if err := couponCodeRenewalError(order.CouponCode); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	// 检查订单状态
	if order.Status != "pending" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Order is not pending"})
		return
	}

	// 检查订单是否过期
	if timeutil.Now().After(order.ExpiresAt) {
		h.db.Model(&models.Order{}).Where("id=? AND status=?", order.ID, "pending").Update("status", "expired")
		c.JSON(http.StatusBadRequest, gin.H{"error": "Order has expired"})
		return
	}

	// 检查订单金额是否有效（必须 > 0.01）
	if order.FinalPrice < 0.01 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Order amount is too small for payment. Please use complete-free endpoint for orders under 0.01",
		})
		return
	}

	if !wholeEnergy(order.FinalPrice) {
		bad(c, 400, "NodeLoc accepts whole energy only. Choose a compatible payment method; no charge was initiated.")
		return
	}
	if order.WalletCheckout {
		var p models.Payment
		fresh := false
		e := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			var o models.Order
			if e := tx.Clauses(rowLock).Where("id=? AND user_id=?", order.ID, userID).Take(&o).Error; e != nil {
				return e
			}
			if o.Status != "pending" || !o.ExpiresAt.After(timeutil.Now()) {
				return walletErr("Order is not payable")
			}
			if e := reservePayment(tx, o.ID, "nodeloc"); e != nil {
				return walletErr("This order is bound to another payment method")
			}
			e := tx.Where("order_id=?", o.ID).Order("id").Take(&p).Error
			if e == nil {
				return nil
			}
			if !errors.Is(e, gorm.ErrRecordNotFound) {
				return e
			}
			fresh = true
			p = models.Payment{OrderID: o.ID, NodelocPaymentID: h.cfg.Payment.NodelocPaymentID, Amount: o.FinalPrice, Currency: "CNY", Status: "pending"}
			return tx.Create(&p).Error
		})
		if e != nil {
			walletFailure(c, e)
			return
		}
		if !fresh {
			if p.WalletCheckoutURL != "" && p.Status == "pending" && !p.WalletReview {
				c.JSON(200, models.PaymentInitiateResponse{PaymentID: p.ID, RedirectURL: p.WalletCheckoutURL})
				return
			}
			bad(c, 409, "An existing payment is being confirmed. Do not start a second charge.")
			return
		}
		target, e := h.initiateNodelocPayment(&p, &order)
		if e != nil {
			bad(c, 502, "Could not confirm the existing payment. Check its status before trying again.")
			return
		}
		c.JSON(200, models.PaymentInitiateResponse{PaymentID: p.ID, RedirectURL: target})
		return
	}
	if err := h.reserveNative(order.ID); err != nil {
		bad(c, 409, "Order already bound to another payment method or no longer pending")
		return
	}
	// 检查是否已有支付记录
	var existingPayment models.Payment
	if err := h.db.Where("order_id = ? AND status IN (?)", order.ID, []string{"pending", "processing", "completed"}).First(&existingPayment).Error; err == nil {
		// 如果已完成，返回错误
		if existingPayment.Status == "completed" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Order already paid"})
			return
		}
		// 如果是 pending 或 processing，重新发起支付
		redirectURL, err := h.initiateNodelocPayment(&existingPayment, &order)
		if err != nil {
			fmt.Printf("Failed to re-initiate NodeLoc payment: %v\n", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to initiate payment: %v", err)})
			return
		}
		c.JSON(http.StatusOK, models.PaymentInitiateResponse{
			PaymentID:   existingPayment.ID,
			RedirectURL: redirectURL,
		})
		return
	}

	// 创建支付记录
	payment := &models.Payment{
		OrderID:          order.ID,
		NodelocPaymentID: h.cfg.Payment.NodelocPaymentID,
		Amount:           order.FinalPrice,
		Currency:         "CNY",
		Status:           "pending",
	}

	if err := h.db.Create(payment).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create payment"})
		return
	}

	// 调用 NodeLoc API 发起支付
	redirectURL, err := h.initiateNodelocPayment(payment, &order)
	if err != nil {
		fmt.Printf("Failed to initiate NodeLoc payment: %v\n", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to initiate payment: %v", err)})
		return
	}

	c.JSON(http.StatusOK, models.PaymentInitiateResponse{
		PaymentID:   payment.ID,
		RedirectURL: redirectURL,
	})
}

// HandleReturn 处理用户从支付页面返回
func (h *PaymentHandler) HandleReturn(c *gin.Context) {
	orderNumber := c.Query("order_id")
	if orderNumber == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing order_id"})
		return
	}

	// 查找订单
	var order models.Order
	if err := h.db.Where("order_number = ?", orderNumber).First(&order).Error; err != nil {
		c.Redirect(http.StatusFound, fmt.Sprintf("%s/payment/failure?message=Order+not+found", h.cfg.FrontendURL))
		return
	}

	// 查找支付记录
	var payment models.Payment
	if err := h.db.Where("order_id = ?", order.ID).First(&payment).Error; err != nil {
		c.Redirect(http.StatusFound, fmt.Sprintf("%s/payment/failure?order_id=%d", h.cfg.FrontendURL, order.ID))
		return
	}

	// 根据支付状态重定向
	if payment.Status == "completed" {
		c.Redirect(http.StatusFound, fmt.Sprintf("%s/payment/success?order_id=%d", h.cfg.FrontendURL, order.ID))
	} else {
		// 支付可能还在处理中，让用户等待回调
		c.Redirect(http.StatusFound, fmt.Sprintf("%s/payment/processing?order_id=%d", h.cfg.FrontendURL, order.ID))
	}
}

// CompleteFreeOrder 完成免费订单（价格为0时使用）
func (h *PaymentHandler) CompleteFreeOrder(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	orderID := c.Param("orderId")

	// 查找订单
	var order models.Order
	if err := h.db.Preload("RootDomain").Where("id = ? AND user_id = ?", orderID, userID).First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	if order.DomainID == nil && !allowNewOrder(c, h.db, h.cfg, order.RootDomain) {
		return
	}
	if order.DomainID == nil && order.InitialNameservers != "" {
		if _, _, err := orderNS(&order, order.RootDomain); err != nil {
			c.JSON(409, gin.H{"error": errInitialNS.Error()})
			return
		}
	}

	// 部署前已创建的免费续费订单也不能再用新注册优惠码叠加
	if order.DomainID != nil {
		if err := couponCodeRenewalError(order.CouponCode); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	// 验证订单价格为0
	if order.FinalPrice != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "This order requires payment"})
		return
	}

	// 验证订单状态
	if order.Status == "paid" {
		c.JSON(200, gin.H{"order_id": order.ID, "already_completed": true})
		return
	}
	if order.Status != "pending" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Order already processed"})
		return
	}

	didFulfill := false
	e := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(rowLock).Where("id=? AND user_id=?", order.ID, userID).First(&order).Error; e != nil {
			return e
		}
		if order.Status == "paid" && order.FinalPrice == 0 {
			return nil
		}
		if order.FinalPrice != 0 || order.Status != "pending" || !order.ExpiresAt.After(timeutil.Now()) {
			return walletErr("Order already completed, expired or cancelled")
		}
		if e := h.createDomainFromOrder(tx, &order); e != nil {
			return e
		}
		didFulfill = true
		return settleWallet(tx, &order)
	})
	if e != nil {
		if errors.Is(e, errWallet) {
			walletFailure(c, e)
		} else {
			bad(c, 500, "Could not fulfill the order")
		}
		return
	}
	// 在 PowerDNS 中创建/更新 child zone 与父区委派
	if didFulfill && h.pdns != nil && order.DomainID != nil {
		var domain models.Domain
		if err := h.db.Preload("RootDomain").First(&domain, *order.DomainID).Error; err == nil {
			if domain.RootDomain != nil {
				var nameservers []string
				if err := json.Unmarshal([]byte(domain.Nameservers), &nameservers); err == nil {
					go h.updateDomainNSRecordsInPowerDNS(&domain, nameservers, domain.UseDefaultNameservers)
				}
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message":  "Free order completed successfully",
		"order_id": order.ID,
	})
}

// HandleCallback 处理支付回调
func (h *PaymentHandler) HandleCallback(c *gin.Context) {
	// 先获取原始查询参数用于签名验证
	rawParams := make(map[string]string)
	for key, values := range c.Request.URL.Query() {
		if len(values) > 0 && key != "signature" {
			rawParams[key] = values[0]
		}
	}
	signature := c.Query("signature")

	var req models.NodelocCallbackRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		fmt.Printf("Callback binding error: %v\n", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid callback data"})
		return
	}

	// 记录回调信息
	fmt.Printf("Received payment callback: transaction_id=%s, status=%s, amount=%.2f\n",
		req.TransactionID, req.Status, req.Amount)

	// 验证签名（使用原始参数）
	if !h.verifyCallbackSignature(rawParams, signature) {
		fmt.Printf("Invalid signature for transaction: %s\n", req.TransactionID)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid signature"})
		return
	}

	// 查找订单
	var order models.Order
	if err := h.db.Where("order_number = ?", req.ExternalReference).First(&order).Error; err != nil {
		fmt.Printf("Order not found: %s\n", req.ExternalReference)
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	var route adapterRoute
	if e := h.db.Where("order_id=?", order.ID).Take(&route).Error; (e != nil && !errors.Is(e, gorm.ErrRecordNotFound)) || (e == nil && route.Method != "nodeloc") {
		bad(c, 409, "Order uses another payment method")
		return
	}
	// 查找支付记录
	var payment models.Payment
	if err := h.db.Where("order_id = ?", order.ID).First(&payment).Error; err != nil {
		fmt.Printf("Payment record not found for order: %s\n", order.OrderNumber)
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	// 检查是否已处理（幂等性）
	if payment.TransactionID != nil && *payment.TransactionID == req.TransactionID {
		if payment.Status == "completed" {
			fmt.Printf("Payment already processed: %s\n", req.TransactionID)
			c.Redirect(http.StatusFound, h.getSuccessRedirectURL(&order))
			return
		}
	}

	// 验证金额
	if req.Amount != order.FinalPrice {
		fmt.Printf("Amount mismatch: expected %.2f, got %.2f\n", order.FinalPrice, req.Amount)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Amount mismatch"})
		return
	}

	if req.Status != "completed" && req.Status != "failed" && req.Status != "cancelled" {
		bad(c, 400, "Unsupported payment status")
		return
	}
	// 根据支付状态处理
	now := timeutil.Now()
	clientIP := c.ClientIP()

	if req.Status == "completed" {
		// 开始事务处理
		if err := h.processSuccessfulPayment(&payment, &order, &req, now, clientIP); err != nil {
			if errors.Is(err, errWallet) && order.WalletCheckout {
				note := "Confirmed payment for a terminal coupon order; manual reconciliation required"
				_ = h.db.Transaction(func(tx *gorm.DB) error {
					var o models.Order
					if e := tx.Clauses(rowLock).Take(&o, order.ID).Error; e != nil {
						return e
					}
					if o.Status == "paid" {
						return nil
					}
					if e := tx.Model(&o).Update("notes", note).Error; e != nil {
						return e
					}
					return tx.Model(&models.Payment{}).Where("id=?", payment.ID).Updates(map[string]any{"wallet_review": true, "wallet_checkout_url": "", "transaction_id": req.TransactionID, "callback_received_at": now, "status": "processing"}).Error
				})
			}
			// Noxc 上游待审核/已驳回：事务已回滚、订单仍 pending，
			// 落备注供人工跟进（pending 等审核后回调重试开通；
			// rejected 需人工退能量，NodeLoc 无自动退款接口）。
			if pending, rejected := plugins.ReviewStatus(err); pending || rejected {
				note := "noxc upstream pending review; will retry on callback"
				if rejected {
					note = "noxc upstream rejected; manual energy refund required"
				}
				h.db.Model(&models.Order{}).Where("id = ?", order.ID).Update("notes", note)
			}
			fmt.Printf("Failed to process payment: %v\n", err)
			errMsg := fmt.Sprintf("Failed to process payment: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": errMsg})
			return
		}

		// 在 PowerDNS 中创建/更新 child zone 与父区委派
		if h.pdns != nil && order.DomainID != nil {
			var domain models.Domain
			if err := h.db.Preload("RootDomain").First(&domain, *order.DomainID).Error; err == nil {
				if domain.RootDomain != nil {
					var nameservers []string
					if err := json.Unmarshal([]byte(domain.Nameservers), &nameservers); err == nil {
						go h.updateDomainNSRecordsInPowerDNS(&domain, nameservers, domain.UseDefaultNameservers)
					}
				}
			}
		}

		fmt.Printf("Payment processed successfully: %s\n", req.TransactionID)
		c.Redirect(http.StatusFound, h.getSuccessRedirectURL(&order))
	} else {
		// 支付失败或取消
		payment.TransactionID = &req.TransactionID
		payment.Status = "failed"
		payment.CallbackReceivedAt = &now
		payment.CallbackIP = &clientIP

		gatewayResponse := fmt.Sprintf("status=%s", req.Status)
		payment.GatewayResponse = &gatewayResponse
		payment.Signature = &req.Signature

		alreadyPaid := false
		e := h.db.Transaction(func(tx *gorm.DB) error {
			var locked models.Order
			if e := tx.Clauses(rowLock).First(&locked, order.ID).Error; e != nil {
				return e
			}
			if locked.Status == "paid" {
				alreadyPaid = true
				return nil
			}
			if locked.WalletCheckout {
				var latest models.Payment
				if e := tx.Take(&latest, payment.ID).Error; e != nil {
					return e
				}
				if latest.WalletReview {
					return nil
				}
				payment.WalletCheckoutURL = ""
			}
			if e := tx.Save(&payment).Error; e != nil {
				return e
			}
			if e := tx.Model(&locked).Update("status", "cancelled").Error; e != nil {
				return e
			}
			if locked.WalletCheckout {
				return tx.Model(&models.OrderCouponLine{}).Where("order_id=? AND state='reserved'", locked.ID).Update("state", "released").Error
			}
			return nil
		})
		if e != nil {
			bad(c, 500, "Could not confirm payment status")
			return
		}
		if alreadyPaid {
			c.Redirect(http.StatusFound, h.getSuccessRedirectURL(&order))
			return
		}
		fmt.Printf("Payment failed: %s, status=%s\n", req.TransactionID, req.Status)
		c.Redirect(http.StatusFound, h.getFailureRedirectURL(&order))
	}
}

// QueryPaymentStatus 查询支付状态
func (h *PaymentHandler) QueryPaymentStatus(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	orderID := c.Param("orderId")

	// 获取订单
	var order models.Order
	if err := h.db.Where("id = ? AND user_id = ?", orderID, userID).First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	// 获取支付记录
	var payment models.Payment
	if err := h.db.Where("order_id = ?", order.ID).First(&payment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"payment_id":           payment.ID,
		"order_id":             order.ID,
		"order_number":         order.OrderNumber,
		"amount":               payment.Amount,
		"currency":             payment.Currency,
		"status":               payment.Status,
		"transaction_id":       payment.TransactionID,
		"created_at":           payment.CreatedAt,
		"callback_received_at": payment.CallbackReceivedAt,
		"completed_at":         payment.CompletedAt,
	})
}

// processSuccessfulPayment 处理成功的支付（事务）
func (h *PaymentHandler) processSuccessfulPayment(
	payment *models.Payment,
	order *models.Order,
	req *models.NodelocCallbackRequest,
	now time.Time,
	clientIP string,
) error {
	return h.db.Transaction(func(tx *gorm.DB) error {
		// 锁定订单行
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", order.ID).First(order).Error; err != nil {
			return err
		}

		// 再次检查订单状态
		if order.Status == "paid" {
			return nil
		}
		if order.WalletCheckout && (order.Status != "pending" || !order.ExpiresAt.After(now)) {
			return walletErr("Coupon order is terminal or expired; payment requires reconciliation")
		}
		// 更新支付记录
		payment.TransactionID = &req.TransactionID
		payment.Status = "completed"
		payment.WalletCheckoutURL = ""
		payment.CallbackReceivedAt = &now
		payment.CompletedAt = &now
		payment.CallbackIP = &clientIP

		gatewayResponse := fmt.Sprintf("status=%s,amount=%.2f,paid_at=%s",
			req.Status, req.Amount, req.PaidAt)
		payment.GatewayResponse = &gatewayResponse
		payment.Signature = &req.Signature

		if err := tx.Save(payment).Error; err != nil {
			return err
		}

		// 检查是否为续费订单（如果 order.DomainID 已存在，表示续费）
		if order.DomainID != nil && *order.DomainID > 0 {
			// 续费：更新现有域名的过期时间
			var domain models.Domain
			if err := tx.Clauses(rowLock).Where("id=? AND user_id=?", *order.DomainID, order.UserID).Take(&domain).Error; err != nil {
				return fmt.Errorf("failed to find domain for renewal: %w", err)
			}

			// 计算新的过期时间（从当前过期时间延长）
			maxExpiry := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
			var newExpiresAt time.Time
			if order.IsLifetime {
				// 永久域名设置为100年后
				newExpiresAt = domain.ExpiresAt.AddDate(100, 0, 0)
			} else {
				newExpiresAt = domain.ExpiresAt.AddDate(order.Years, 0, 0)
			}
			if newExpiresAt.After(maxExpiry) {
				newExpiresAt = maxExpiry
			}

			// 更新域名过期时间
			if err := tx.Model(&domain).Update("expires_at", newExpiresAt).Error; err != nil {
				return fmt.Errorf("failed to update domain expiry: %w", err)
			}

			// 更新订单状态
			order.Status = "paid"
			order.PaidAt = &now

			if err := tx.Save(order).Error; err != nil {
				return err
			}

			// 记录优惠券使用（如果有）
			if order.CouponID != nil && !order.WalletCheckout {
				usage := &models.CouponUsage{
					CouponID: *order.CouponID,
					UserID:   order.UserID,
					DomainID: order.DomainID,
				}
				if err := tx.Create(usage).Error; err != nil {
					return err
				}

				// 更新优惠券使用次数
				if err := tx.Model(&models.Coupon{}).
					Where("id = ?", order.CouponID).
					UpdateColumn("used_count", gorm.Expr("used_count + ?", 1)).Error; err != nil {
					return err
				}
			}

			fmt.Printf("Domain %s renewed successfully, new expiry: %s\n", domain.FullDomain, newExpiresAt)
		} else {
			// 新注册：创建新域名
			var expiresAt time.Time
			if order.IsLifetime {
				// 永久域名设置为100年后
				expiresAt = now.AddDate(100, 0, 0)
			} else {
				expiresAt = now.AddDate(order.Years, 0, 0)
			}

			// 获取根域名的 NS 设置
			var rd models.RootDomain
			if err := tx.First(&rd, order.RootDomainID).Error; err != nil {
				return fmt.Errorf("root domain not found: %w", err)
			}

			if e := plugins.FreezeRegistrationDefaults(h.cfg, &rd, order.RegistrarSnapshot); e != nil {
				return e
			}
			nameserverJSON, useDefault, err := orderNS(order, &rd)
			if err != nil {
				return err
			}
			// 合作方后缀先在上游注册（幂等），失败回滚等回调重试
			if err := plugins.RegisterWithIntent(tx, h.cfg, &rd, order.UserID, order.Subdomain, false, order.RegistrarSnapshot, nil, order.OrderNumber); err != nil {
				return err
			}

			// 检查是否存在软删除记录（unique constraint 依然生效，需要恢复而非新建）
			var softDeleted models.Domain
			hasSoftDeleted := tx.Unscoped().Where("full_domain = ? AND deleted_at IS NOT NULL", order.FullDomain).First(&softDeleted).Error == nil

			var domain *models.Domain
			if hasSoftDeleted {
				// 恢复软删除记录并重新分配
				updates := map[string]interface{}{
					"user_id":                 order.UserID,
					"root_domain_id":          order.RootDomainID,
					"subdomain":               order.Subdomain,
					"status":                  "active",
					"registered_at":           now,
					"expires_at":              expiresAt,
					"auto_renew":              false,
					"nameservers":             nameserverJSON,
					"use_default_nameservers": useDefault,
					"dns_synced":              false,
					"dns_sync_error":          plugins.RegistrarPending(order.RegistrarSnapshot),
					"first_failed_at":         nil,
					"suspended_at":            nil,
					"suspend_reason":          nil,
					"deleted_at":              nil,
				}
				if err := tx.Unscoped().Model(&softDeleted).Updates(updates).Error; err != nil {
					return fmt.Errorf("failed to restore domain %s: %w", order.FullDomain, err)
				}
				domain = &softDeleted
			} else {
				// 创建新域名记录
				domain = &models.Domain{
					UserID:                order.UserID,
					RootDomainID:          order.RootDomainID,
					Subdomain:             order.Subdomain,
					FullDomain:            order.FullDomain,
					Status:                "active",
					RegisteredAt:          now,
					ExpiresAt:             expiresAt,
					AutoRenew:             false,
					Nameservers:           nameserverJSON,
					UseDefaultNameservers: useDefault,
					DNSSynced:             false,
					DNSSyncError:          plugins.RegistrarPending(order.RegistrarSnapshot),
				}
				if err := tx.Create(domain).Error; err != nil {
					return fmt.Errorf("failed to create domain %s: %w", order.FullDomain, err)
				}
				if !useDefault {
					if err := tx.Model(domain).UpdateColumn("use_default_nameservers", false).Error; err != nil {
						return err
					}
				}
			}

			// 更新订单
			order.Status = "paid"
			order.PaidAt = &now
			order.DomainID = &domain.ID

			if err := tx.Save(order).Error; err != nil {
				return err
			}

			// 记录优惠券使用（新注册）
			if order.CouponID != nil && !order.WalletCheckout {
				usage := &models.CouponUsage{
					CouponID: *order.CouponID,
					UserID:   order.UserID,
					DomainID: &domain.ID,
				}
				if err := tx.Create(usage).Error; err != nil {
					return err
				}

				// 更新优惠券使用次数
				if err := tx.Model(&models.Coupon{}).
					Where("id = ?", order.CouponID).
					UpdateColumn("used_count", gorm.Expr("used_count + ?", 1)).Error; err != nil {
					return err
				}
			}

			// 更新根域名注册数量（仅新注册）
			if err := tx.Model(&models.RootDomain{}).
				Where("id = ?", order.RootDomainID).
				UpdateColumn("registration_count", gorm.Expr("registration_count + ?", 1)).Error; err != nil {
				return err
			}

			fmt.Printf("Domain %s created successfully, expiry: %s\n", domain.FullDomain, expiresAt)
		}

		return settleWallet(tx, order)
	})
}

// initiateNodelocPayment 调用 NodeLoc API 发起支付
func (h *PaymentHandler) initiateNodelocPayment(payment *models.Payment, order *models.Order) (string, error) {
	// NodeLoc 使用积分系统，1 积分 = 1 元，所以直接使用金额作为整数
	amount := int(payment.Amount)

	// NodeLoc 支付参数（只有这些参数参与签名计算）
	params := map[string]string{
		"amount":      fmt.Sprintf("%d", amount),
		"description": fmt.Sprintf("Domain: %s", order.Subdomain),
		"order_id":    order.OrderNumber,
	}

	// 生成签名（使用原始未编码的值）
	signature := h.generateSignature(params)

	// 构建请求 URL
	apiURL := fmt.Sprintf("https://www.nodeloc.com/payment/pay/%s/process", h.cfg.Payment.NodelocPaymentID)
	if h.cfg.Payment.IsTestMode {
		apiURL = fmt.Sprintf("https://test.nodeloc.com/payment/pay/%s/process", h.cfg.Payment.NodelocPaymentID)
	}

	// 构建表单数据（与官方 SDK 一致）
	formData := make(map[string][]string)
	formData["amount"] = []string{params["amount"]}
	formData["description"] = []string{params["description"]}
	formData["order_id"] = []string{params["order_id"]}
	formData["signature"] = []string{signature}

	// 发起 POST 请求（使用表单编码）
	client := h.nativeClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.PostForm(apiURL, formData)
	if err != nil {
		return "", fmt.Errorf("failed to call NodeLoc API: %w", err)
	}
	defer resp.Body.Close()

	// 读取响应
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response: %w", err)
	}

	// 记录响应状态（不打印响应体，避免泄露敏感信息）
	fmt.Printf("[INFO] NodeLoc payment initiation for order %s returned HTTP %d\n", order.OrderNumber, resp.StatusCode)

	// 检查状态码
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("NodeLoc API returned status %d: %s", resp.StatusCode, string(body))
	}

	// 解析响应 - NodeLoc 直接返回支付信息，不是嵌套结构
	var result struct {
		PaymentURL    string  `json:"payment_url"`
		TransactionID string  `json:"transaction_id"`
		Status        string  `json:"status"`
		Amount        float64 `json:"amount"`
		Error         string  `json:"error,omitempty"` // 如果有错误
	}

	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("failed to parse response (body: %s): %w", string(body), err)
	}

	// 检查是否有错误
	if result.Error != "" {
		return "", fmt.Errorf("NodeLoc API error: %s", result.Error)
	}

	if result.PaymentURL == "" {
		return "", fmt.Errorf("no payment URL in response (full response: %s)", string(body))
	}

	// Never overwrite a concurrently completed payment with the stale pending struct.
	changes := map[string]any{"transaction_id": result.TransactionID}
	if order.WalletCheckout {
		u, e := url.Parse(result.PaymentURL)
		if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(result.PaymentURL) > 4096 {
			return "", fmt.Errorf("invalid gateway handoff")
		}
		changes["wallet_checkout_url"] = result.PaymentURL
	}
	r := h.db.Model(&models.Payment{}).Where("id=? AND status=? AND wallet_review=?", payment.ID, "pending", false).Updates(changes)
	if r.Error != nil || r.RowsAffected != 1 {
		return "", fmt.Errorf("payment already changed; check its status")
	}
	// The handoff URL may contain a short-lived payment token; do not log it.
	fmt.Printf("  Transaction ID: %s\n", result.TransactionID)
	return result.PaymentURL, nil
}

// generateSignature 生成签名
func (h *PaymentHandler) generateSignature(params map[string]string) string {
	// 1. 按字母顺序排序参数
	var keys []string
	for k := range params {
		if k != "signature" { // 排除签名字段本身
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	// 2. 构建签名字符串
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, params[k]))
	}
	message := strings.Join(parts, "&")

	// 修剪密钥以去除可能的空白字符
	secretKey := strings.TrimSpace(h.cfg.Payment.NodelocSecretKey)

	// 3. 计算 token_hash = SHA256(secret_key) 并转换为十六进制字符串
	tokenHash := sha256.Sum256([]byte(secretKey))
	tokenHashHex := hex.EncodeToString(tokenHash[:])

	// 4. 使用十六进制字符串作为 HMAC 密钥（这是关键！）
	mac := hmac.New(sha256.New, []byte(tokenHashHex))
	mac.Write([]byte(message))
	signature := hex.EncodeToString(mac.Sum(nil))

	return signature
}

// generateSignatureFromString 从字符串生成签名（用于已编码的参数字符串）
func (h *PaymentHandler) generateSignatureFromString(message string) string {
	// 修剪密钥以去除可能的空白字符
	secretKey := strings.TrimSpace(h.cfg.Payment.NodelocSecretKey)

	// 计算 token_hash = SHA256(secret_key) 并转换为十六进制字符串
	tokenHash := sha256.Sum256([]byte(secretKey))
	tokenHashHex := hex.EncodeToString(tokenHash[:])

	// 使用十六进制字符串作为 HMAC 密钥
	mac := hmac.New(sha256.New, []byte(tokenHashHex))
	mac.Write([]byte(message))
	signature := hex.EncodeToString(mac.Sum(nil))

	return signature
}

// verifyCallbackSignature 验证回调签名（使用原始参数值）
// 注意：回调验证直接使用 secret_key，不需要 SHA256 哈希
func (h *PaymentHandler) verifyCallbackSignature(rawParams map[string]string, signature string) bool {
	// 1. 按字母顺序排序参数
	var keys []string
	for k := range rawParams {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// 2. 构建签名字符串
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, rawParams[k]))
	}
	message := strings.Join(parts, "&")

	// 3. 使用和发起支付相同的算法：先对 secret_key 进行 SHA256 哈希，转成十六进制
	secretKey := strings.TrimSpace(h.cfg.Payment.NodelocSecretKey)

	// 计算 token_hash = SHA256(secret_key) 并转换为十六进制字符串
	tokenHash := sha256.Sum256([]byte(secretKey))
	tokenHashHex := hex.EncodeToString(tokenHash[:])

	// 使用十六进制字符串作为 HMAC 密钥
	mac := hmac.New(sha256.New, []byte(tokenHashHex))
	mac.Write([]byte(message))
	expectedSignature := hex.EncodeToString(mac.Sum(nil))

	// 使用恒定时间比较防止时序攻击（不打印签名/参数，避免日志泄露）
	return hmac.Equal([]byte(expectedSignature), []byte(signature))
}

// getSuccessRedirectURL 获取成功重定向URL
func (h *PaymentHandler) getSuccessRedirectURL(order *models.Order) string {
	return fmt.Sprintf("%s/payment/success?order_id=%d", h.cfg.FrontendURL, order.ID)
}

// getFailureRedirectURL 获取失败重定向URL
func (h *PaymentHandler) getFailureRedirectURL(order *models.Order) string {
	return fmt.Sprintf("%s/payment/failure?order_id=%d", h.cfg.FrontendURL, order.ID)
}

// createDomainFromOrder 从订单创建域名（用于免费订单和支付成功后）
func (h *PaymentHandler) createDomainFromOrder(tx *gorm.DB, order *models.Order) error {
	now := timeutil.Now()

	// 检查是否为续费订单（如果 order.DomainID 已存在，表示续费）
	if order.DomainID != nil && *order.DomainID > 0 {
		// 续费：更新现有域名的过期时间
		var domain models.Domain
		if err := tx.Clauses(rowLock).Where("id=? AND user_id=?", *order.DomainID, order.UserID).Take(&domain).Error; err != nil {
			return fmt.Errorf("failed to find domain for renewal: %w", err)
		}

		// 计算新的过期时间（从当前过期时间延长）
		maxExpiry := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
		var newExpiresAt time.Time
		if order.IsLifetime {
			// 永久域名设置为100年后
			newExpiresAt = domain.ExpiresAt.AddDate(100, 0, 0)
		} else {
			newExpiresAt = domain.ExpiresAt.AddDate(order.Years, 0, 0)
		}
		if newExpiresAt.After(maxExpiry) {
			newExpiresAt = maxExpiry
		}

		// 更新域名过期时间
		if err := tx.Model(&domain).Update("expires_at", newExpiresAt).Error; err != nil {
			return fmt.Errorf("failed to update domain expiry: %w", err)
		}

		// 更新订单状态
		order.Status = "paid"
		order.PaidAt = &now

		if err := tx.Save(order).Error; err != nil {
			return err
		}

		// 记录优惠券使用（如果有）
		if order.CouponID != nil && !order.WalletCheckout {
			usage := &models.CouponUsage{
				CouponID: *order.CouponID,
				UserID:   order.UserID,
				DomainID: order.DomainID,
			}
			if err := tx.Create(usage).Error; err != nil {
				return err
			}

			// 更新优惠券使用次数
			if err := tx.Model(&models.Coupon{}).
				Where("id = ?", order.CouponID).
				UpdateColumn("used_count", gorm.Expr("used_count + ?", 1)).Error; err != nil {
				return err
			}
		}

		fmt.Printf("Domain %s renewed successfully (free), new expiry: %s\n", domain.FullDomain, newExpiresAt)
		return nil
	}

	// 新注册：创建新域名
	var expiresAt time.Time
	if order.IsLifetime {
		// 永久域名设置为100年后
		expiresAt = now.AddDate(100, 0, 0)
	} else {
		expiresAt = now.AddDate(order.Years, 0, 0)
	}

	var rd models.RootDomain
	if err := tx.First(&rd, order.RootDomainID).Error; err != nil {
		return err
	}
	if e := plugins.FreezeRegistrationDefaults(h.cfg, &rd, order.RegistrarSnapshot); e != nil {
		return e
	}
	rootDomainNS, rootDomainUseDefault, err := orderNS(order, &rd)
	if err != nil {
		return err
	}

	// 创建域名
	domain := &models.Domain{
		UserID:                order.UserID,
		RootDomainID:          order.RootDomainID,
		Subdomain:             order.Subdomain,
		FullDomain:            order.FullDomain,
		Status:                "active",
		RegisteredAt:          now,
		ExpiresAt:             expiresAt,
		AutoRenew:             false,
		Nameservers:           rootDomainNS,
		UseDefaultNameservers: rootDomainUseDefault,
		DNSSynced:             false,
		DNSSyncError:          plugins.RegistrarPending(order.RegistrarSnapshot),
	}

	if err := plugins.RegisterWithIntent(tx, h.cfg, &rd, order.UserID, order.Subdomain, true, order.RegistrarSnapshot, nil, order.OrderNumber); err != nil {
		return err
	}

	// 先检查是否存在软删除记录，存在则直接恢复（partial index 已保证软删除记录不占唯一约束）
	var softDeleted models.Domain
	if dbErr := tx.Unscoped().Where("full_domain = ? AND deleted_at IS NOT NULL", domain.FullDomain).First(&softDeleted).Error; dbErr == nil {
		// 恢复软删除记录，同时清除历史挂起/失败状态，避免 scanner 误判
		if restoreErr := tx.Unscoped().Model(&softDeleted).Updates(map[string]interface{}{
			"deleted_at":              nil,
			"user_id":                 domain.UserID,
			"status":                  domain.Status,
			"expires_at":              domain.ExpiresAt,
			"registered_at":           domain.RegisteredAt,
			"auto_renew":              domain.AutoRenew,
			"nameservers":             domain.Nameservers,
			"use_default_nameservers": domain.UseDefaultNameservers,
			"dns_synced":              false,
			"dns_sync_error":          plugins.RegistrarPending(order.RegistrarSnapshot),
			// 清除历史挂起/失败记录，防止 scanner 按旧时间戳触发自动删除
			"first_failed_at": nil,
			"suspended_at":    nil,
			"suspend_reason":  nil,
		}).Error; restoreErr != nil {
			return fmt.Errorf("failed to restore domain %s: %w", domain.FullDomain, restoreErr)
		}
		domain.ID = softDeleted.ID
	} else {
		// 不存在软删除记录，正常创建
		if err := tx.Create(domain).Error; err != nil {
			return fmt.Errorf("failed to create domain %s: %w", domain.FullDomain, err)
		}
		if !rootDomainUseDefault {
			if err := tx.Model(domain).UpdateColumn("use_default_nameservers", false).Error; err != nil {
				return err
			}
		}
	}

	// 更新订单
	order.Status = "paid"
	order.PaidAt = &now
	order.DomainID = &domain.ID

	if err := tx.Save(order).Error; err != nil {
		return err
	}

	// 记录优惠券使用
	if order.CouponID != nil && !order.WalletCheckout {
		// 检查是否已存在使用记录（避免重复记录）
		var existingUsage models.CouponUsage
		err := tx.Where("coupon_id = ? AND user_id = ?", order.CouponID, order.UserID).First(&existingUsage).Error

		// 如果不存在，则创建新记录
		if err == gorm.ErrRecordNotFound {
			usage := &models.CouponUsage{
				CouponID: *order.CouponID,
				UserID:   order.UserID,
				DomainID: &domain.ID,
			}
			if err := tx.Create(usage).Error; err != nil {
				return err
			}

			// 更新优惠券使用次数
			if err := tx.Model(&models.Coupon{}).
				Where("id = ?", order.CouponID).
				UpdateColumn("used_count", gorm.Expr("used_count + ?", 1)).Error; err != nil {
				return err
			}
		} else if err != nil {
			// 其他错误
			return err
		}
		// 如果已存在记录，则跳过插入（表示用户之前已经使用过这张优惠券）
	}

	// 更新根域名注册数量
	if err := tx.Model(&models.RootDomain{}).
		Where("id = ?", order.RootDomainID).
		UpdateColumn("registration_count", gorm.Expr("registration_count + ?", 1)).Error; err != nil {
		return err
	}

	return nil
}

// updateDomainNSRecordsInPowerDNS 更新域名在 PowerDNS root zone 中的 NS 记录
// 默认和自定义 nameservers 都必须同步到 root domain 的 NS 委派。
func (h *PaymentHandler) updateDomainNSRecordsInPowerDNS(domain *models.Domain, nameservers []string, isDefault bool) {
	// Orders and free registrations must use exactly the same provider routing.
	dh := DomainHandler{db: h.db, cfg: h.cfg, pdns: h.pdns}
	dh.updateDomainNSRecordsInPowerDNS(domain, nameservers, isDefault)
}
