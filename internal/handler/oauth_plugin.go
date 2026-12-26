package handler

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/models"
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
	user, err := h.pluginAccount(ctx, p, identity, c.ClientIP())
	if err != nil {
		if errors.Is(err, errExistingEmail) {
			redirect(base + "/login?error=email_in_use")
			return
		}
		redirect(base + "/login?error=account_unavailable")
		return
	}
	token, err := generateToken(user, h.cfg)
	if err != nil {
		redirect(base + "/login?error=token_failed")
		return
	}
	redirect(base + "/auth/callback#token=" + url.QueryEscape(token))
}

var errExistingEmail = errors.New("email belongs to an existing account")

func (h *OAuthHandler) pluginAccount(ctx context.Context, p plugins.Plugin, identity plugins.Identity, ip string) (*models.User, error) {
	if !identity.Verified || identity.Subject == "" || strings.EqualFold(identity.Email, partnerServiceEmail) ||
		strings.EqualFold(identity.Username, partnerServiceUsername) {
		return nil, plugins.ErrIdentity
	}
	var user *models.User
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Network calls are complete. Check configuration again under the same
		// lock used by pause, reconfiguration and uninstall before issuing a session.
		id := p.Manifest.ID
		active, err := plugins.Get(tx.Clauses(clause.Locking{Strength: "UPDATE"}), h.cfg, id)
		if err != nil || !active.Enabled || active.Kind != plugins.Login || active.Revision != p.Revision {
			return plugins.ErrDisabled
		}
		var known models.User
		err = tx.Where("provider = ? AND oauth_id = ?", id, identity.Subject).Take(&known).Error
		if err == nil {
			if known.Status != "active" {
				return plugins.ErrIdentity
			}
			user = &known
			return tx.Model(user).Updates(map[string]any{"last_login_at": timeutil.Now(), "last_login_ip": ip}).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// Only the same plugin and subject may return to an account. An
		// uploaded provider cannot assert someone else's local/admin email.
		email := normalizeEmail(identity.Email)
		var n int64
		if err := tx.Unscoped().Model(&models.User{}).Where("LOWER(email) = ?", email).Count(&n).Error; err != nil {
			return err
		}
		if n != 0 {
			return errExistingEmail
		}
		user, err = NewOAuthHandler(tx, h.cfg).createOAuthUser(id, identity.Subject, email, identity.Username, "", ip, "normal", GetQuotaForLevel(tx, "normal"))
		return err
	})
	return user, err
}
