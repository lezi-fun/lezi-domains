package models

import "time"

// Deliberately NOT a Domain: external zones have no registrar, parent, price,
// expiration or automatic deletion lifecycle.
type ExternalDomain struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	UserID     uint      `gorm:"not null;index" json:"-"`
	Name       string    `gorm:"size:253;not null;uniqueIndex" json:"name"`
	State      string    `gorm:"size:16;not null" json:"state"`
	Marker     string    `gorm:"size:80;not null" json:"-"`
	ImportPlan string    `gorm:"type:text;not null" json:"-"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}
type ExternalDomainClaim struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	UserID       uint      `gorm:"not null;uniqueIndex:ext_claim_by_owner" json:"-"`
	Name         string    `gorm:"size:253;not null;uniqueIndex:ext_claim_by_owner" json:"name"`
	Token        string    `gorm:"size:80;not null" json:"-"`
	ExpiresAt    time.Time `json:"expires_at"`
	NextCheck    time.Time `json:"-"`
	NextConfirm  time.Time `json:"-"`
	Preview      string    `gorm:"type:text;not null" json:"-"`
	PreviewUntil time.Time `json:"-"`
	CreatedAt    time.Time `json:"-"`
}
