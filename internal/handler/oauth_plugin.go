package handler

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/services"
	"opendomain/pkg/logger"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

// A distinct callback and PKCE verifier per service prevent confusing two
// simultaneous logins. Rotating credentials invalidates outstanding attempts.
func pluginState(p plugins.Plugin, verifier string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s", p.Manifest.ID, p.Revision, verifier))))
}

func (h *OAuthHandler) pluginFlow(c *gin.Context) (plugins.Plugin, string, *http.Cookie, bool) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	p, err := plugins.Get(h.db.WithContext(c.Request.Context()), h.cfg, c.Param("id"))
	if err != nil || !p.Enabled || p.Kind != plugins.Login {
		c.Redirect(http.StatusFound, h.getBackendURL()+"/login?error=provider_unavailable")
		return plugins.Plugin{}, "", nil, false
	}
	callback := h.getBackendURL() + "/api/auth/plugins/" + p.Manifest.ID + "/callback"
	cookie := &http.Cookie{Name: "oauth_plugin_" + p.Manifest.ID, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(callback, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 600}
	if cookie.Secure {
		cookie.Name = "__Host-" + cookie.Name
	}
	return p, callback, cookie, true
}

func (h *OAuthHandler) PluginLogin(c *gin.Context) {
	p, callback, cookie, ok := h.pluginFlow(c)
	if !ok {
		return
	}
	cfg, err := p.OAuthConfig(callback)
	if err != nil {
		c.Redirect(302, h.getBackendURL()+"/login?error=provider_unavailable")
		return
	}
	cookie.Value = oauth2.GenerateVerifier()
	http.SetCookie(c.Writer, cookie)
	c.Redirect(http.StatusFound, cfg.AuthCodeURL(pluginState(p, cookie.Value), oauth2.S256ChallengeOption(cookie.Value)))
}

func (h *OAuthHandler) PluginCallback(c *gin.Context) {
	p, callback, cookie, ok := h.pluginFlow(c)
	if !ok {
		return
	}
	base := h.getBackendURL()
	verifier, _ := c.Cookie(cookie.Name)
	cookie.MaxAge = -1
	http.SetCookie(c.Writer, cookie)
	if verifier == "" || subtle.ConstantTimeCompare([]byte(c.Query("state")), []byte(pluginState(p, verifier))) != 1 {
		c.Redirect(302, base+"/login?error=invalid_state")
		return
	}
	if c.Query("code") == "" || c.Query("error") != "" {
		c.Redirect(302, base+"/login?error=no_code")
		return
	}
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(25 * time.Second))
	redirect := beginProviderProgress(c, base, p.Manifest.Name)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	identity, err := p.Exchange(ctx, callback, c.Query("code"), verifier)
	if err != nil {
		redirect(base + "/login?error=unverified_identity")
		return
	}
	user, challenge, err := h.pluginAccountOrChallenge(ctx, p, identity, c.ClientIP(), middleware.GetLocale(c))
	if err != nil {
		switch {
		case errors.Is(err, errExistingEmail):
			redirect(base + "/login?error=email_in_use")
		case errors.Is(err, errEmailCodeRateLimited):
			redirect(base + "/login?error=email_code_rate_limited")
		default:
			redirect(base + "/login?error=account_unavailable")
		}
		return
	}
	if challenge != "" {
		// First login with a provider-unverified email (Noxc): a 6-digit
		// code was mailed to that address. The challenge token travels in
		// the fragment only, so it never reaches server logs.
		redirect(base + "/login#oauth_email_challenge=" + url.QueryEscape(challenge) +
			"&provider=" + url.QueryEscape(p.Manifest.ID))
		return
	}
	token, err := generateToken(user, h.cfg)
	if err != nil {
		redirect(base + "/login?error=token_failed")
		return
	}
	redirect(base + "/auth/callback#token=" + url.QueryEscape(token))
}

var (
	errExistingEmail         = errors.New("email belongs to an existing account")
	errEmailCodeRequired     = errors.New("email verification code required")
	errEmailCodeRateLimited  = errors.New("email verification code rate limited")
	errInvalidEmailCode      = errors.New("invalid email verification code")
	errEmailCodeExpired      = errors.New("email verification code expired")
	errEmailCodeTooManyTries = errors.New("too many email verification attempts")
)

const (
	oauthEmailCodeTTL          = 10 * time.Minute
	oauthEmailCodeMaxAttempts  = 5
	oauthEmailCodeResendWait   = 60 * time.Second
	oauthEmailCodeMaxResends   = 5
	oauthEmailCodeHourlyLimit  = 5
	oauthEmailCodeHourlyWindow = time.Hour
)

func (h *OAuthHandler) pluginAccount(ctx context.Context, p plugins.Plugin, identity plugins.Identity, ip string) (*models.User, error) {
	user, challenge, err := h.pluginAccountOrChallenge(ctx, p, identity, ip, services.LocaleZhCN)
	if err == nil && challenge != "" {
		return nil, errEmailCodeRequired
	}
	return user, err
}

// pluginAccountOrChallenge resolves a plugin identity to a local account.
// An already-bound identity signs straight in. A new identity whose email
// the provider verified binds to the same-email account (one account may
// hold several OAuth identities) or creates one. A new Noxc identity with
// email_verified=false instead gets an emailed 6-digit code; the returned
// challenge token must be redeemed via PluginEmailCode before any binding.
func (h *OAuthHandler) pluginAccountOrChallenge(ctx context.Context, p plugins.Plugin, identity plugins.Identity, ip, locale string) (*models.User, string, error) {
	if identity.Subject == "" || (!identity.Verified && !identity.Unverified) ||
		strings.EqualFold(identity.Email, partnerServiceEmail) ||
		strings.EqualFold(identity.Username, partnerServiceUsername) {
		return nil, "", plugins.ErrIdentity
	}
	email := normalizeEmail(identity.Email)
	var user *models.User
	var challengeToken, code string
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Network calls are complete. Check configuration again under the same
		// lock used by pause, reconfiguration and uninstall before issuing a session.
		id := p.Manifest.ID
		active, err := plugins.Get(tx.Clauses(clause.Locking{Strength: "UPDATE"}), h.cfg, id)
		if err != nil || !active.Enabled || active.Kind != plugins.Login || active.Revision != p.Revision {
			return plugins.ErrDisabled
		}
		bound, err := h.boundPluginUser(tx, id, identity.Subject, email)
		if err != nil {
			return err
		}
		if bound != nil {
			if bound.Status != "active" {
				return plugins.ErrIdentity
			}
			user = bound
			return tx.Model(user).Updates(map[string]any{"last_login_at": timeutil.Now(), "last_login_ip": ip}).Error
		}
		if identity.Unverified {
			challengeToken, code, err = h.createEmailChallenge(tx, p, identity, email)
			return err
		}
		user, err = h.bindOrCreatePluginUser(tx, p, identity, email, ip)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	if challengeToken != "" {
		h.sendOAuthEmailCode(locale, p, email, identity.Username, code)
		return nil, challengeToken, nil
	}
	return user, "", nil
}

// boundPluginUser returns the account already bound to provider+subject,
// checking oauth_identities first and the legacy users columns second
// (backfilling the identity row for legacy accounts).
func (h *OAuthHandler) boundPluginUser(tx *gorm.DB, provider, subject, email string) (*models.User, error) {
	var binding models.OAuthIdentity
	err := tx.Where("provider = ? AND subject = ?", provider, subject).Take(&binding).Error
	if err == nil {
		var user models.User
		if err := tx.First(&user, binding.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, plugins.ErrIdentity
			}
			return nil, err
		}
		return &user, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var legacy models.User
	err = tx.Where("provider = ? AND oauth_id = ?", provider, subject).Take(&legacy).Error
	if err == nil {
		if err := tx.Create(&models.OAuthIdentity{
			UserID: legacy.ID, Provider: provider, Subject: subject, Email: email,
		}).Error; err != nil {
			return nil, err
		}
		return &legacy, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	return nil, nil
}

// bindOrCreatePluginUser binds a verified identity to the same-email
// account when one exists, otherwise creates a new account. Callers must
// have established email ownership first (provider-verified or email code),
// so this can never take over someone else's account.
func (h *OAuthHandler) bindOrCreatePluginUser(tx *gorm.DB, p plugins.Plugin, identity plugins.Identity, email, ip string) (*models.User, error) {
	id := p.Manifest.ID
	var existing models.User
	err := tx.Where("LOWER(email) = ?", email).Take(&existing).Error
	if err == nil {
		if existing.Status != "active" {
			return nil, plugins.ErrIdentity
		}
		if err := tx.Create(&models.OAuthIdentity{
			UserID: existing.ID, Provider: id, Subject: identity.Subject, Email: email,
		}).Error; err != nil {
			return nil, err
		}
		updates := map[string]any{
			"email_verified": true,
			"last_login_at":  timeutil.Now(),
			"last_login_ip":  ip,
		}
		if existing.Provider == "" || existing.Provider == "local" {
			updates["provider"] = id
			updates["oauth_id"] = identity.Subject
		}
		if err := tx.Model(&existing).Updates(updates).Error; err != nil {
			return nil, err
		}
		existing.EmailVerified = true
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var deleted int64
	if err := tx.Unscoped().Model(&models.User{}).Where("LOWER(email) = ?", email).Count(&deleted).Error; err != nil {
		return nil, err
	}
	if deleted != 0 {
		return nil, errExistingEmail
	}
	user, err := NewOAuthHandler(tx, h.cfg).createOAuthUser(id, identity.Subject, email, identity.Username, "", ip, "normal", GetQuotaForLevel(tx, "normal"))
	if err != nil {
		return nil, err
	}
	if err := tx.Create(&models.OAuthIdentity{
		UserID: user.ID, Provider: id, Subject: identity.Subject, Email: email,
	}).Error; err != nil {
		return nil, err
	}
	return user, nil
}

func oauthEmailCodeHash(challengeToken, code string) string {
	mac := hmac.New(sha256.New, []byte(challengeToken))
	mac.Write([]byte(code))
	return fmt.Sprintf("%x", mac.Sum(nil))
}

func generateOAuthEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func (h *OAuthHandler) createEmailChallenge(tx *gorm.DB, p plugins.Plugin, identity plugins.Identity, email string) (string, string, error) {
	now := timeutil.Now()
	var recent []models.OAuthEmailChallenge
	if err := tx.Where("provider = ? AND subject = ? AND created_at > ?",
		p.Manifest.ID, identity.Subject, now.Add(-oauthEmailCodeHourlyWindow)).
		Order("created_at DESC").Find(&recent).Error; err != nil {
		return "", "", err
	}
	if len(recent) >= oauthEmailCodeHourlyLimit ||
		(len(recent) > 0 && recent[0].CreatedAt.Add(oauthEmailCodeResendWait).After(now)) {
		return "", "", errEmailCodeRateLimited
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	code, err := generateOAuthEmailCode()
	if err != nil {
		return "", "", err
	}
	// Only the newest challenge for this identity stays redeemable.
	if err := tx.Model(&models.OAuthEmailChallenge{}).
		Where("provider = ? AND subject = ? AND used_at IS NULL", p.Manifest.ID, identity.Subject).
		Update("used_at", now).Error; err != nil {
		return "", "", err
	}
	err = tx.Create(&models.OAuthEmailChallenge{
		Provider:   p.Manifest.ID,
		Subject:    identity.Subject,
		Email:      email,
		Username:   identity.Username,
		Revision:   p.Revision,
		TokenHash:  hashEmailToken(token),
		CodeHash:   oauthEmailCodeHash(token, code),
		LastSentAt: now,
		ExpiresAt:  now.Add(oauthEmailCodeTTL),
		CreatedAt:  now,
		UpdatedAt:  now,
	}).Error
	if err != nil {
		return "", "", err
	}
	return token, code, nil
}

func (h *OAuthHandler) sendOAuthEmailCode(locale string, p plugins.Plugin, email, username, code string) {
	m, err := services.OAuthEmailCodeMail(locale, h.cfg.SiteName, email, username, p.Manifest.Name, code)
	if err != nil {
		logger.Errorf("oauth plugin %s: build email code mail failed: %v", p.Manifest.ID, err)
		return
	}
	h.mailer.SendAsync(m)
}

type oauthEmailCodeRequest struct {
	Challenge string `json:"challenge"`
	Code      string `json:"code"`
}

func (h *OAuthHandler) emailCodeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errInvalidEmailCode):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": tr(c, "auth.invalid_email_code", "That verification code is incorrect. Please check and try again."),
			"code":  "invalid_code",
		})
	case errors.Is(err, errEmailCodeExpired):
		c.JSON(http.StatusBadRequest, gin.H{
			"error": tr(c, "auth.email_code_expired", "This verification code has expired. Sign in again to get a new one."),
			"code":  "challenge_expired",
		})
	case errors.Is(err, errEmailCodeTooManyTries):
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": tr(c, "auth.email_code_too_many_attempts", "Too many incorrect codes. Sign in again to get a new one."),
			"code":  "too_many_attempts",
		})
	case errors.Is(err, errEmailCodeRateLimited):
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":       tr(c, "auth.email_code_rate_limited", "Please wait a minute before requesting another code."),
			"code":        "rate_limited",
			"retry_after": int(oauthEmailCodeResendWait.Seconds()),
		})
	default:
		logger.Errorf("oauth email code: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": tr(c, "error.internal_server", "Internal server error")})
	}
}

// PluginEmailCode redeems a first-login email code: on success the identity
// binds to the same-email account (or a new one) and a session is issued.
func (h *OAuthHandler) PluginEmailCode(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var req oauthEmailCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Challenge) == "" {
		h.emailCodeError(c, errInvalidEmailCode)
		return
	}
	code := strings.TrimSpace(req.Code)
	if len(code) != 6 {
		h.emailCodeError(c, errInvalidEmailCode)
		return
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			h.emailCodeError(c, errInvalidEmailCode)
			return
		}
	}
	provider := c.Param("id")
	var user *models.User
	var outcome error
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		now := timeutil.Now()
		var challenge models.OAuthEmailChallenge
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token_hash = ? AND provider = ?", hashEmailToken(req.Challenge), provider).
			Take(&challenge).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			outcome = errEmailCodeExpired
			return nil
		}
		if err != nil {
			return err
		}
		if challenge.UsedAt != nil || !challenge.ExpiresAt.After(now) {
			outcome = errEmailCodeExpired
			return nil
		}
		if challenge.Attempts >= oauthEmailCodeMaxAttempts {
			outcome = errEmailCodeTooManyTries
			return nil
		}
		want := oauthEmailCodeHash(req.Challenge, code)
		if subtle.ConstantTimeCompare([]byte(want), []byte(challenge.CodeHash)) != 1 {
			if err := tx.Model(&challenge).Update("attempts", challenge.Attempts+1).Error; err != nil {
				return err
			}
			if challenge.Attempts+1 >= oauthEmailCodeMaxAttempts {
				outcome = errEmailCodeTooManyTries
			} else {
				outcome = errInvalidEmailCode
			}
			return nil
		}
		p, err := plugins.Get(tx.Clauses(clause.Locking{Strength: "UPDATE"}), h.cfg, provider)
		if err != nil || !p.Enabled || p.Kind != plugins.Login || p.Revision != challenge.Revision {
			outcome = errEmailCodeExpired
			return nil
		}
		if err := tx.Model(&challenge).Update("used_at", now).Error; err != nil {
			return err
		}
		identity := plugins.Identity{
			Subject: challenge.Subject, Email: challenge.Email,
			Username: challenge.Username, Verified: true,
		}
		bound, err := h.boundPluginUser(tx, provider, challenge.Subject, challenge.Email)
		if err != nil {
			return err
		}
		if bound != nil {
			if bound.Status != "active" {
				outcome = errEmailCodeExpired
				return nil
			}
			user = bound
			return tx.Model(user).Updates(map[string]any{"last_login_at": now, "last_login_ip": c.ClientIP()}).Error
		}
		user, err = h.bindOrCreatePluginUser(tx, p, identity, challenge.Email, c.ClientIP())
		if errors.Is(err, errExistingEmail) {
			outcome = errEmailCodeExpired
			return nil
		}
		return err
	})
	if err != nil {
		h.emailCodeError(c, err)
		return
	}
	if outcome != nil {
		h.emailCodeError(c, outcome)
		return
	}
	token, err := generateToken(user, h.cfg)
	if err != nil {
		h.emailCodeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "user": user.ToResponse()})
}

// PluginEmailCodeResend mails a fresh code for a pending challenge.
func (h *OAuthHandler) PluginEmailCodeResend(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var req oauthEmailCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Challenge) == "" {
		h.emailCodeError(c, errEmailCodeExpired)
		return
	}
	provider := c.Param("id")
	var outcome error
	var email, username, code, providerName string
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		now := timeutil.Now()
		var challenge models.OAuthEmailChallenge
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token_hash = ? AND provider = ?", hashEmailToken(req.Challenge), provider).
			Take(&challenge).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			outcome = errEmailCodeExpired
			return nil
		}
		if err != nil {
			return err
		}
		if challenge.UsedAt != nil || !challenge.ExpiresAt.After(now) {
			outcome = errEmailCodeExpired
			return nil
		}
		if challenge.ResendCount >= oauthEmailCodeMaxResends ||
			challenge.LastSentAt.Add(oauthEmailCodeResendWait).After(now) {
			outcome = errEmailCodeRateLimited
			return nil
		}
		p, err := plugins.Get(tx, h.cfg, provider)
		if err != nil || !p.Enabled || p.Kind != plugins.Login || p.Revision != challenge.Revision {
			outcome = errEmailCodeExpired
			return nil
		}
		code, err = generateOAuthEmailCode()
		if err != nil {
			return err
		}
		if err := tx.Model(&challenge).Updates(map[string]any{
			"code_hash":    oauthEmailCodeHash(req.Challenge, code),
			"attempts":     0,
			"resend_count": challenge.ResendCount + 1,
			"last_sent_at": now,
			"expires_at":   now.Add(oauthEmailCodeTTL),
		}).Error; err != nil {
			return err
		}
		email, username, providerName = challenge.Email, challenge.Username, p.Manifest.Name
		return nil
	})
	if err != nil {
		h.emailCodeError(c, err)
		return
	}
	if outcome != nil {
		h.emailCodeError(c, outcome)
		return
	}
	m, err := services.OAuthEmailCodeMail(middleware.GetLocale(c), h.cfg.SiteName, email, username, providerName, code)
	if err != nil {
		h.emailCodeError(c, err)
		return
	}
	h.mailer.SendAsync(m)
	c.JSON(http.StatusOK, gin.H{"message": tr(c, "auth.verification_sent", "We sent a new verification code to your email.")})
}
