package models

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// RootDomain 根域名模型
type RootDomain struct {
	ID                    uint            `gorm:"primarykey" json:"id"`
	Domain                string          `gorm:"size:100;not null;uniqueIndex" json:"domain"`
	Description           *string         `json:"description,omitempty"`
	Nameservers           string          `gorm:"type:text;not null" json:"nameservers"` // JSON array as text
	UseDefaultNameservers bool            `gorm:"default:true" json:"use_default_nameservers"`
	IsActive              bool            `gorm:"default:true" json:"is_active"`
	IsHot                 bool            `gorm:"default:false" json:"is_hot"`
	IsNew                 bool            `gorm:"default:false" json:"is_new"`
	Priority              int             `gorm:"default:0" json:"priority"`
	MinLength             int             `gorm:"default:3" json:"min_length"`
	MaxLength             int             `gorm:"default:63" json:"max_length"`
	RegistrationCount     int             `gorm:"default:0" json:"registration_count"`
	PricePerYear          *float64        `gorm:"type:decimal(10,2)" json:"price_per_year,omitempty"`
	LifetimePrice         *float64        `gorm:"type:decimal(10,2)" json:"lifetime_price,omitempty"`
	IsFree                bool            `gorm:"default:true" json:"is_free"`
	MinUserLevel          string          `gorm:"size:20;default:normal" json:"min_user_level"` // normal/basic/member/regular/leader
	Provider              string          `gorm:"size:20;default:local" json:"provider"`        // local 或插件 ID
	DNSPluginID           string          `gorm:"column:dns_plugin_id;size:20;not null;default:''" json:"dns_plugin_id,omitempty"`
	ParentPluginID        string          `gorm:"column:parent_plugin_id;size:20;not null;default:''" json:"parent_plugin_id,omitempty"`
	RegistrarProtocol     string          `gorm:"-" json:"registrar_protocol,omitempty"`
	RegistrarDigest       string          `gorm:"-" json:"registrar_digest,omitempty"`
	RegistrarSchema       json.RawMessage `gorm:"-" json:"registrar_schema,omitempty"`
	ProviderName          string          `gorm:"-" json:"provider_name,omitempty"`
	ProviderPaused        bool            `gorm:"-" json:"provider_paused,omitempty"`
	CreatedAt             time.Time       `json:"created_at"`
	UpdatedAt             time.Time       `json:"updated_at"`
}

// TableName 指定表名
func (RootDomain) TableName() string {
	return "root_domains"
}

// Reconciliation markers are safe to persist: never store an upstream error
// message (provider errors can contain credentials or private account data).
const (
	DNSCleanupUnconfirmed    = "domain_cleanup_unconfirmed"
	DNSDelegationUnconfirmed = "delegation_unconfirmed"
	DNSChildSyncPending      = "parent_acknowledged_child_sync_pending"
)

// Domain 域名模型
type Domain struct {
	ID                    uint           `gorm:"primarykey" json:"id"`
	UserID                uint           `gorm:"not null;index" json:"user_id"`
	RootDomainID          uint           `gorm:"not null;index" json:"root_domain_id"`
	Subdomain             string         `gorm:"size:63;not null" json:"subdomain"`
	FullDomain            string         `gorm:"size:255;not null;uniqueIndex" json:"full_domain"`
	Status                string         `gorm:"size:20;default:active" json:"status"` // active/expired/suspended/deleted
	RegisteredAt          time.Time      `gorm:"not null" json:"registered_at"`
	ExpiresAt             time.Time      `gorm:"not null" json:"expires_at"`
	AutoRenew             bool           `gorm:"default:false" json:"auto_renew"`
	Nameservers           string         `gorm:"type:text" json:"nameservers"`
	UseDefaultNameservers bool           `gorm:"default:true" json:"use_default_nameservers"`
	ReminderSent30d       bool           `gorm:"column:reminder_sent_30d;default:false" json:"-"`
	ReminderSent7d        bool           `gorm:"column:reminder_sent_7d;default:false" json:"-"`
	DNSSynced             bool           `gorm:"default:false" json:"dns_synced"`
	DNSSyncError          *string        `gorm:"type:text" json:"dns_sync_error,omitempty"`
	FirstFailedAt         *time.Time     `gorm:"index" json:"first_failed_at,omitempty"`     // Tracks when domain first failed health check
	FirstSSLFailedAt      *time.Time     `gorm:"index" json:"first_ssl_failed_at,omitempty"` // SSL 无效首次检出（30天suspend/90天删除，独立于宕机计时）
	SuspendedAt           *time.Time     `json:"suspended_at,omitempty"`                     // When domain was suspended
	SuspendReason         *string        `gorm:"type:text" json:"suspend_reason,omitempty"`  // Reason for suspension
	PartnerID             string         `gorm:"size:50;index" json:"partner_id,omitempty"`  // 经合作方 API 注册时的 partnerId（如 lezidomains），普通注册为空
	PartnerNote           string         `gorm:"type:text" json:"-"`                         // 合作方注册时附带的备注
	CreatedAt             time.Time      `json:"created_at"`
	UpdatedAt             time.Time      `json:"updated_at"`
	DeletedAt             gorm.DeletedAt `gorm:"index" json:"-"`

	User       *User       `gorm:"foreignKey:UserID" json:"user,omitempty"`
	RootDomain *RootDomain `gorm:"foreignKey:RootDomainID" json:"root_domain,omitempty"`
}

// TableName 指定表名
func (Domain) TableName() string {
	return "domains"
}

// DomainSearchRequest 域名搜索请求
type DomainSearchRequest struct {
	Subdomain    string `form:"subdomain" binding:"required,min=3,max=63"`
	RootDomainID uint   `form:"root_domain_id" binding:"required"`
}

// DomainRegisterRequest 域名注册请求
type RegistrarInput struct {
	Digest string          `json:"digest"`
	Fields json.RawMessage `json:"fields"`
}
type DomainRegisterRequest struct {
	Registrar    *RegistrarInput     `json:"registrar,omitempty"`
	Subdomain    string              `json:"subdomain" binding:"required,min=3,max=63"`
	RootDomainID uint                `json:"root_domain_id" binding:"required"`
	CouponCode   *string             `json:"coupon_code,omitempty"`
	InitialNS    *InitialNSSelection `json:"initial_ns,omitempty"`
}

// AdminCreateDomainRequest 管理员为指定用户创建域名请求
type AdminCreateDomainRequest struct {
	Registrar    *RegistrarInput `json:"registrar,omitempty"`
	UserID       uint            `json:"user_id" binding:"required"`
	Subdomain    string          `json:"subdomain" binding:"required,min=1,max=63"`
	RootDomainID uint            `json:"root_domain_id" binding:"required"`
	Years        int             `json:"years" binding:"omitempty,min=1,max=10"`
	IsLifetime   bool            `json:"is_lifetime"`
}

// DomainResponse 域名响应
type DomainResponse struct {
	ID                    uint          `json:"id"`
	UserID                uint          `json:"user_id"`
	RootDomainID          uint          `json:"root_domain_id"`
	Subdomain             string        `json:"subdomain"`
	FullDomain            string        `json:"full_domain"`
	Status                string        `json:"status"`
	RegisteredAt          time.Time     `json:"registered_at"`
	ExpiresAt             time.Time     `json:"expires_at"`
	IsLifetime            bool          `json:"is_lifetime"`
	AutoRenew             bool          `json:"auto_renew"`
	Nameservers           string        `json:"nameservers"`
	UseDefaultNameservers bool          `json:"use_default_nameservers"`
	DNSSynced             bool          `json:"dns_synced"`
	DNSReconciliation     string        `json:"dns_reconciliation,omitempty"`
	FirstFailedAt         *time.Time    `json:"first_failed_at,omitempty"`
	FirstSSLFailedAt      *time.Time    `json:"first_ssl_failed_at,omitempty"`
	SuspendedAt           *time.Time    `json:"suspended_at,omitempty"`
	SuspendReason         *string       `json:"suspend_reason,omitempty"`
	RootDomain            *RootDomain   `json:"root_domain,omitempty"`
	User                  *UserResponse `json:"user,omitempty"`
}

// LifetimeExpiry keeps the existing non-null timestamp contract. Midnight leaves
// room for timezone conversion without overflowing the four-digit JSON year.
func LifetimeExpiry() time.Time {
	return time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
}

func (d *Domain) IsLifetime() bool {
	return d.ExpiresAt.UTC().Year() >= 9999
}

var maxJSONTime = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)

// clampJSONTime keeps a time within the range encoding/json can marshal; a
// single out-of-range expiry would otherwise make the whole list response
// fail to encode and arrive empty.
func clampJSONTime(t time.Time) time.Time {
	if t.After(maxJSONTime) {
		return maxJSONTime
	}
	return t
}

// ToResponse 转换为响应格式
// ReconciliationCode exposes only stable states. Legacy sync errors may
// contain raw provider messages; those are never part of the public contract.
func (d *Domain) ReconciliationCode() string {
	if d.DNSSyncError != nil {
		switch *d.DNSSyncError {
		case DNSCleanupUnconfirmed, DNSDelegationUnconfirmed, DNSChildSyncPending:
			return *d.DNSSyncError
		}
	}
	return ""
}

func (d *Domain) ToResponse() *DomainResponse {
	resp := &DomainResponse{
		ID:                    d.ID,
		UserID:                d.UserID,
		RootDomainID:          d.RootDomainID,
		Subdomain:             d.Subdomain,
		FullDomain:            d.FullDomain,
		Status:                d.Status,
		RegisteredAt:          clampJSONTime(d.RegisteredAt),
		ExpiresAt:             clampJSONTime(d.ExpiresAt),
		IsLifetime:            d.IsLifetime(),
		AutoRenew:             d.AutoRenew,
		Nameservers:           d.Nameservers,
		UseDefaultNameservers: d.UseDefaultNameservers,
		DNSSynced:             d.DNSSynced,
		DNSReconciliation:     d.ReconciliationCode(),
		FirstFailedAt:         d.FirstFailedAt,
		FirstSSLFailedAt:      d.FirstSSLFailedAt,
		SuspendedAt:           d.SuspendedAt,
		SuspendReason:         d.SuspendReason,
		RootDomain:            d.RootDomain,
	}
	if d.User != nil {
		resp.User = d.User.ToResponse()
	}
	return resp
}
