package models

import "time"

// Deliberately NOT a Domain: external zones have no registrar, parent, price,
// expiration or automatic deletion lifecycle. Removal is explicit and owner-confirmed.
type ExternalDomain struct {
	ID                 uint       `gorm:"primaryKey" json:"id"`
	UserID             uint       `gorm:"not null;index" json:"-"`
	Name               string     `gorm:"size:253;not null;uniqueIndex" json:"name"`
	State              string     `gorm:"size:16;not null" json:"state"`
	Marker             string     `gorm:"size:80;not null" json:"-"`
	ApexFlatten        string     `gorm:"type:text;not null;default:''" json:"-"`
	ApexFlattenDue     *time.Time `gorm:"index" json:"-"`
	ImportPlan         string     `gorm:"type:text;not null" json:"-"`
	RemovalNameservers string     `gorm:"type:text;not null;default:''" json:"-"`
	RemovalRevision    string     `gorm:"size:64;not null;default:''" json:"-"`
	RemovalStartedAt   *time.Time `json:"-"`
	// Delegation health is probed at most once a month from the UI; the
	// last result is persisted so reopening the page does not re-probe.
	DelegationCheckedAt *time.Time `json:"-"`
	DelegationState     string     `gorm:"size:32;not null;default:''" json:"-"`
	DelegationReason    string     `gorm:"size:64;not null;default:''" json:"-"`
	DelegationExpected  string     `gorm:"type:text;not null;default:''" json:"-"`
	DelegationObserved  string     `gorm:"type:text;not null;default:''" json:"-"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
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

// An owner-scoped receipt makes a lost successful response idempotent.
type ExternalDomainRemoval struct {
	DomainID    uint      `gorm:"primaryKey;autoIncrement:false"`
	UserID      uint      `gorm:"not null"`
	Name        string    `gorm:"size:253;not null"`
	CompletedAt time.Time `gorm:"not null"`
}
