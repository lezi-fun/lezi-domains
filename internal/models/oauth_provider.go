package models

import "time"

// OAuthProviderCode is a short-lived, single-use authorization code issued by
// feok.uk acting as an OAuth provider (currently for 乐子Mail). Only the
// SHA-256 hash of the code is stored.
type OAuthProviderCode struct {
	ID                  uint       `gorm:"primaryKey" json:"id"`
	CodeHash            string     `gorm:"size:64;not null;uniqueIndex" json:"-"`
	ClientRevision      int64      `gorm:"not null;default:0" json:"-"`
	ClientID            string     `gorm:"size:100;not null;index" json:"client_id"`
	UserID              uint       `gorm:"not null;index" json:"user_id"`
	RedirectURI         string     `gorm:"size:500;not null" json:"redirect_uri"`
	Scope               string     `gorm:"size:200;not null" json:"scope"`
	CodeChallenge       string     `gorm:"size:200" json:"-"`
	CodeChallengeMethod string     `gorm:"size:20" json:"-"`
	ExpiresAt           time.Time  `gorm:"not null;index" json:"expires_at"`
	UsedAt              *time.Time `json:"-"`
	CreatedAt           time.Time  `json:"created_at"`
}

func (OAuthProviderCode) TableName() string { return "oauth_provider_codes" }

// OAuthProviderToken is an opaque access token issued by feok.uk acting as an
// OAuth provider. Only the SHA-256 hash of the token is stored.
type OAuthProviderToken struct {
	ID             uint       `gorm:"primaryKey" json:"id"`
	TokenHash      string     `gorm:"size:64;not null;uniqueIndex" json:"-"`
	ClientRevision int64      `gorm:"not null;default:0" json:"-"`
	ClientID       string     `gorm:"size:100;not null;index" json:"client_id"`
	UserID         uint       `gorm:"not null;index" json:"user_id"`
	Scope          string     `gorm:"size:200;not null" json:"scope"`
	ExpiresAt      time.Time  `gorm:"not null;index" json:"expires_at"`
	RevokedAt      *time.Time `json:"-"`
	CreatedAt      time.Time  `json:"created_at"`
}

func (OAuthProviderToken) TableName() string { return "oauth_provider_tokens" }

// OAuthProviderApplication is a registered confidential client. Credentials are
// generated at installation; the raw secret is never persisted or listed.
type OAuthProviderApplication struct {
	ClientID      string    `gorm:"size:100;primaryKey" json:"client_id"`
	Name          string    `gorm:"size:100;not null" json:"name"`
	Icon          string    `gorm:"size:20;not null" json:"icon"`
	RedirectURIs  string    `gorm:"type:text;not null" json:"-"`
	Scopes        string    `gorm:"size:200;not null" json:"-"`
	SecretHash    string    `gorm:"size:64;not null" json:"-"`
	Enabled       bool      `gorm:"not null" json:"enabled"`
	GrantRevision int64     `gorm:"not null;default:1" json:"-"`
	Revision      int64     `gorm:"not null" json:"revision"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (OAuthProviderApplication) TableName() string { return "oauth_provider_applications" }
