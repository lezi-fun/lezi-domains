package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/pkg/timeutil"
)

type CouponHandler struct {
	db  *gorm.DB
	cfg *config.Config
}

func NewCouponHandler(db *gorm.DB, cfg *config.Config) *CouponHandler {
	return &CouponHandler{db: db, cfg: cfg}
}

// ListCoupons 获取优惠券列表 (管理员)
func (h *CouponHandler) ListCoupons(c *gin.Context) {
	var coupons []models.Coupon
	if err := h.db.Where("activity_source = ?", "").Order("created_at DESC").Find(&coupons).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch coupons"})
		return
	}

	responses := make([]*models.CouponResponse, len(coupons))
	for i, coupon := range coupons {
		responses[i] = coupon.ToResponse()
	}

	c.JSON(http.StatusOK, gin.H{"coupons": responses})
}

// GetCoupon 获取单个优惠券信息
func (h *CouponHandler) GetCoupon(c *gin.Context) {
	couponID := c.Param("id")

	var coupon models.Coupon
	if err := h.db.First(&coupon, couponID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Coupon not found"})
		return
	}

	c.JSON(http.StatusOK, coupon.ToResponse())
}

// CreateCoupon 创建优惠券 (管理员)
func (h *CouponHandler) CreateCoupon(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	var req models.CouponCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 验证优惠券代码唯一性
	var existingCoupon models.Coupon
	if err := h.db.Where("code = ?", strings.ToUpper(req.Code)).First(&existingCoupon).Error; err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Coupon code already exists"})
		return
	}

	// 设置默认值
	validFrom := timeutil.Now()
	if req.ValidFrom != nil {
		validFrom = req.ValidFrom.Time.UTC()
	}

	var validUntil *time.Time
	if req.ValidUntil != nil {
		t := req.ValidUntil.Time.UTC()
		validUntil = &t
	}

	coupon := &models.Coupon{
		Code: strings.ToUpper(strings.TrimSpace(req.Code)), Rules: req.Rules,
		Description:   req.Description,
		DiscountType:  req.DiscountType,
		DiscountValue: req.DiscountValue,
		QuotaIncrease: req.QuotaIncrease,
		MaxUses:       req.MaxUses,
		UsedCount:     0,
		ValidFrom:     validFrom,
		ValidUntil:    validUntil,
		IsActive:      true,
		IsReusable:    req.IsReusable,
		CreatedBy:     &userID,
	}

	if len(coupon.Code) < 3 {
		bad(c, 400, "Coupon code is too short")
		return
	}
	if e := adminCouponRules(*coupon); e != nil {
		walletFailure(c, e)
		return
	}
	if err := h.db.Create(coupon).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create coupon"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Coupon created successfully",
		"coupon":  coupon.ToResponse(),
	})
}

// UpdateCoupon 更新优惠券 (管理员)
func (h *CouponHandler) UpdateCoupon(c *gin.Context) {
	couponID := c.Param("id")

	var coupon models.Coupon
	if err := h.db.First(&coupon, couponID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Coupon not found"})
		return
	}

	var req models.CouponUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	e := h.db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(rowLock).First(&coupon, couponID).Error; e != nil {
			return e
		}
		if req.Rules != nil {
			coupon.Rules = req.Rules
		}
		// 更新字段
		if req.Description != nil {
			coupon.Description = *req.Description
		}
		if req.DiscountValue != nil {
			coupon.DiscountValue = req.DiscountValue
		}
		if req.QuotaIncrease != nil {
			coupon.QuotaIncrease = *req.QuotaIncrease
		}
		if req.MaxUses != nil {
			coupon.MaxUses = *req.MaxUses
		}
		if req.ValidFrom != nil {
			t := req.ValidFrom.Time.UTC()
			coupon.ValidFrom = t
		}
		if req.ValidUntil != nil {
			t := req.ValidUntil.Time.UTC()
			coupon.ValidUntil = &t
		}
		if req.IsActive != nil {
			coupon.IsActive = *req.IsActive
		}
		if req.IsReusable != nil {
			coupon.IsReusable = *req.IsReusable
		}

		if e := adminCouponRules(coupon); e != nil {
			return e
		}
		return tx.Save(&coupon).Error
	})
	if e != nil {
		walletFailure(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "Coupon updated successfully",
		"coupon":  coupon.ToResponse(),
	})
}

// DeleteCoupon 删除优惠券 (管理员)
func (h *CouponHandler) DeleteCoupon(c *gin.Context) {
	couponID := c.Param("id")

	e := h.db.Transaction(func(tx *gorm.DB) error {
		var x models.Coupon
		if e := tx.Clauses(rowLock).First(&x, couponID).Error; e != nil {
			return e
		}
		var n int64
		if e := tx.Model(&models.CouponClaim{}).Where("coupon_id=?", x.ID).Count(&n).Error; e != nil {
			return e
		}
		if n != 0 || x.UsedCount != 0 {
			return walletErr("This coupon has history. Deactivate it instead of deleting it.")
		}
		return tx.Delete(&x).Error
	})
	if errors.Is(e, gorm.ErrRecordNotFound) {
		bad(c, 404, "Coupon not found")
		return
	}
	if e != nil {
		walletFailure(c, e)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Coupon deleted successfully"})
}

// GetMyCouponUsage 获取我的优惠券使用记录
func (h *CouponHandler) GetMyCouponUsage(c *gin.Context) {
	userID, exists := middleware.GetUserID(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	var usages []models.CouponUsage
	if err := h.db.Preload("Coupon").Where("user_id = ?", userID).Order("used_at DESC").Find(&usages).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch usage history"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"usages": usages})
}
