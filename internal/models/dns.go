package models

import (
	"time"

	"gorm.io/gorm"
)

// DNSRecord DNS 记录模型
type DNSRecord struct {
	ID              uint           `gorm:"primarykey" json:"id"`
	DomainID        uint           `gorm:"not null;index" json:"domain_id"`
	Name            string         `gorm:"size:255;not null" json:"name"`
	Type            string         `gorm:"size:20;not null" json:"type"` // A, AAAA, CNAME, ALIAS, MX, TXT, NS, SRV, CAA
	Content         string         `gorm:"type:text;not null" json:"content"`
	TTL             int            `gorm:"default:3600" json:"ttl"`
	Priority        *int           `json:"priority,omitempty"` // For MX and SRV records
	// ApexMode 只对根域 CNAME 有意义：flatten=后端定时解析写 A/AAAA（免 DNSSEC，推荐）；
	// lua=PowerDNS LUA 动态合成（需 DNSSEC）；空=历史记录，按 lua 处理。
	ApexMode string `gorm:"size:20;not null;default:''" json:"apex_mode,omitempty"`
	IsActive        bool           `gorm:"default:true" json:"is_active"`
	SyncedToPowerDNS bool          `gorm:"column:synced_to_powerdns;default:false" json:"synced_to_powerdns"`
	SyncError       *string        `gorm:"type:text" json:"sync_error,omitempty"`
	LastSyncedAt    *time.Time     `json:"last_synced_at,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`

	Domain *Domain `gorm:"foreignKey:DomainID" json:"domain,omitempty"`
}

// TableName 指定表名
func (DNSRecord) TableName() string {
	return "dns_records"
}

// DNSRecordCreateRequest 创建 DNS 记录请求
type DNSRecordCreateRequest struct {
	Name     string `json:"name" binding:"required"`
	Type     string `json:"type" binding:"required,oneof=A AAAA CNAME ALIAS MX TXT NS SRV CAA"`
	Content  string `json:"content" binding:"required"`
	TTL      int    `json:"ttl" binding:"min=60,max=86400"`
	Priority *int   `json:"priority,omitempty"`
	ApexMode string `json:"apex_mode,omitempty" binding:"omitempty,oneof=flatten lua"`
}

// DNSRecordUpdateRequest 更新 DNS 记录请求
type DNSRecordUpdateRequest struct {
	Name     *string `json:"name,omitempty"`
	Type     *string `json:"type,omitempty"`
	Content  *string `json:"content,omitempty"`
	TTL      *int    `json:"ttl,omitempty"`
	Priority *int    `json:"priority,omitempty"`
	IsActive *bool   `json:"is_active,omitempty"`
	ApexMode *string `json:"apex_mode,omitempty" binding:"omitempty,oneof=flatten lua"`
}

// DNSRecordResponse DNS 记录响应
type DNSRecordResponse struct {
	ID               uint       `json:"id"`
	DomainID         uint       `json:"domain_id"`
	Name             string     `json:"name"`
	Type             string     `json:"type"`
	Content          string     `json:"content"`
	TTL              int        `json:"ttl"`
	Priority         *int       `json:"priority,omitempty"`
	ApexMode         string     `json:"apex_mode,omitempty"`
	IsActive         bool       `json:"is_active"`
	SyncedToPowerDNS bool       `json:"synced_to_powerdns"`
	SyncError        *string    `json:"sync_error,omitempty"`
	LastSyncedAt     *time.Time `json:"last_synced_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// ToResponse 转换为响应格式
func (d *DNSRecord) ToResponse() *DNSRecordResponse {
	return &DNSRecordResponse{
		ID:               d.ID,
		DomainID:         d.DomainID,
		Name:             d.Name,
		Type:             d.Type,
		Content:          d.Content,
		TTL:              d.TTL,
		Priority:         d.Priority,
		ApexMode:         d.ApexMode,
		IsActive:         d.IsActive,
		SyncedToPowerDNS: d.SyncedToPowerDNS,
		SyncError:        d.SyncError,
		LastSyncedAt:     d.LastSyncedAt,
		CreatedAt:        d.CreatedAt,
		UpdatedAt:        d.UpdatedAt,
	}
}
