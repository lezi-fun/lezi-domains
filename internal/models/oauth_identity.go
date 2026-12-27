package models

import "time"

// OAuthIdentity binds one external OAuth subject to a local account. A local
// account may hold several identities (NodeLoc, GitHub, Noxc, ...); the
// legacy users.provider/oauth_id columns only remember the first provider.
type OAuthIdentity struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	UserID    uint      `gorm:"not null;index:idx_oauth_identities_user" json:"user_id"`
	Provider  string    `gorm:"size:50;not null;uniqueIndex:idx_oauth_identities_provider_subject" json:"provider"`
	Subject   string    `gorm:"size:255;not null;uniqueIndex:idx_oauth_identities_provider_subject" json:"-"`
	Email     string    `gorm:"size:100;not null" json:"email"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (OAuthIdentity) TableName() string {
	return "oauth_identities"
}

// OAuthEmailChallenge is a pending first-login email verification for an
// OAuth identity whose provider did not verify the email (Noxc). Only hashes
// of the challenge token and the 6-digit code are stored.
type OAuthEmailChallenge struct {
	ID          uint       `gorm:"primaryKey" json:"id"`
	Provider    string     `gorm:"size:50;not null;index:idx_oauth_email_challenges_subject" json:"provider"`
	Subject     string     `gorm:"size:255;not null;index:idx_oauth_email_challenges_subject" json:"-"`
	Email       string     `gorm:"size:100;not null" json:"email"`
	Username    string     `gorm:"size:50;not null" json:"username"`
	Revision    int64      `gorm:"not null" json:"-"`
	TokenHash   string     `gorm:"size:64;not null;uniqueIndex" json:"-"`
	CodeHash    string     `gorm:"size:64;not null" json:"-"`
	Attempts    int        `gorm:"not null;default:0" json:"-"`
	ResendCount int        `gorm:"not null;default:0" json:"-"`
	LastSentAt  time.Time  `gorm:"not null" json:"-"`
	ExpiresAt   time.Time  `gorm:"not null" json:"expires_at"`
	UsedAt      *time.Time `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (OAuthEmailChallenge) TableName() string {
	return "oauth_email_challenges"
}
