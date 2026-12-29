package handler

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
)

// OAuthProviderHandler makes feok.uk an OAuth 2.0 provider for 乐子Mail
// ("通过乐子Domain登录"). One confidential client is registered via the
// server .env (OAUTH_PROVIDER_MAIL_*); codes and access tokens are opaque,
// short-lived, and stored only as SHA-256 hashes.
//
// Session state lives in the frontend's localStorage, so the authorize
// endpoint validates the request and hands off to the frontend consent page
// (/oauth/authorize), which sends unauthenticated visitors to /login?next=…
// and posts the decision back with the user's Bearer JWT.
type OAuthProviderHandler struct {
	db  *gorm.DB
	cfg *config.Config
}

func NewOAuthProviderHandler(db *gorm.DB, cfg *config.Config) *OAuthProviderHandler {
	return &OAuthProviderHandler{db: db, cfg: cfg}
}

const (
	oauthProviderCodeTTL  = 5 * time.Minute
	oauthProviderTokenTTL = time.Hour
)

var oauthProviderScopes = map[string]bool{"openid": true, "profile": true, "email": true}

type oauthProviderClient struct {
	id           string
	secret       string
	redirectURIs []string
}

func (h *OAuthProviderHandler) client() (oauthProviderClient, bool) {
	c := oauthProviderClient{
		id:     strings.TrimSpace(h.cfg.OAuthProvider.MailClientID),
		secret: h.cfg.OAuthProvider.MailClientSecret,
	}
	for _, uri := range strings.Split(h.cfg.OAuthProvider.MailRedirectURIs, ",") {
		if uri = strings.TrimSpace(uri); uri != "" {
			c.redirectURIs = append(c.redirectURIs, uri)
		}
	}
	if c.id == "" {
		c.id = "lezi-mail"
	}
	if len(c.redirectURIs) == 0 {
		c.redirectURIs = []string{"https://mail.lezi.chat/api/auth/feok/callback"}
	}
	// Without a real secret the provider stays disabled rather than
	// accepting a guessable one.
	return c, len(c.secret) >= 32
}

func oauthProviderError(c *gin.Context, status int, code, description string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"error": code, "error_description": description})
}

type oauthAuthorizeRequest struct {
	ResponseType        string `json:"response_type" form:"response_type"`
	ClientID            string `json:"client_id" form:"client_id"`
	RedirectURI         string `json:"redirect_uri" form:"redirect_uri"`
	Scope               string `json:"scope" form:"scope"`
	State               string `json:"state" form:"state"`
	CodeChallenge       string `json:"code_challenge" form:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method" form:"code_challenge_method"`
	Decision            string `json:"decision" form:"decision"`
}

// validate checks client, redirect allowlist, response type, scope and PKCE.
// It never redirects to an unvalidated URI.
func (h *OAuthProviderHandler) validate(req *oauthAuthorizeRequest) (oauthProviderClient, string, bool) {
	client, configured := h.client()
	if !configured {
		return client, "oauth_not_configured", false
	}
	if req.ResponseType != "code" {
		return client, "unsupported_response_type", false
	}
	if req.ClientID != client.id {
		return client, "invalid_client", false
	}
	allowed := false
	for _, uri := range client.redirectURIs {
		if req.RedirectURI == uri {
			allowed = true
			break
		}
	}
	if !allowed {
		return client, "invalid_redirect_uri", false
	}
	if req.Scope == "" {
		req.Scope = "openid profile email"
	}
	for _, scope := range strings.Fields(req.Scope) {
		if !oauthProviderScopes[scope] {
			return client, "invalid_scope", false
		}
	}
	if req.CodeChallenge != "" && req.CodeChallengeMethod != "S256" {
		return client, "invalid_code_challenge_method", false
	}
	return client, "", true
}

func authorizeRequestFromQuery(c *gin.Context) oauthAuthorizeRequest {
	return oauthAuthorizeRequest{
		ResponseType:        c.Query("response_type"),
		ClientID:            c.Query("client_id"),
		RedirectURI:         c.Query("redirect_uri"),
		Scope:               c.Query("scope"),
		State:               c.Query("state"),
		CodeChallenge:       c.Query("code_challenge"),
		CodeChallengeMethod: c.Query("code_challenge_method"),
	}
}

// Authorize handles GET /api/oauth/authorize: validate, then hand off to the
// frontend consent page (which routes unauthenticated users via /login).
func (h *OAuthProviderHandler) Authorize(c *gin.Context) {
	req := authorizeRequestFromQuery(c)
	if _, code, ok := h.validate(&req); !ok {
		status := http.StatusBadRequest
		if code == "oauth_not_configured" {
			status = http.StatusServiceUnavailable
		}
		oauthProviderError(c, status, code, "invalid authorization request")
		return
	}
	params := url.Values{
		"response_type": {req.ResponseType},
		"client_id":     {req.ClientID},
		"redirect_uri":  {req.RedirectURI},
		"scope":         {req.Scope},
	}
	if req.State != "" {
		params.Set("state", req.State)
	}
	if req.CodeChallenge != "" {
		params.Set("code_challenge", req.CodeChallenge)
		params.Set("code_challenge_method", req.CodeChallengeMethod)
	}
	base := strings.TrimRight(h.cfg.FrontendURL, "/")
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, base+"/oauth/authorize?"+params.Encode())
}

func oauthRedirect(redirectURI string, params url.Values) string {
	sep := "?"
	if strings.Contains(redirectURI, "?") {
		sep = "&"
	}
	return redirectURI + sep + params.Encode()
}

func randomOAuthSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashOAuthSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// AuthorizeApprove handles POST /api/oauth/authorize from the consent page,
// authenticated with the user's normal Bearer JWT.
func (h *OAuthProviderHandler) AuthorizeApprove(c *gin.Context) {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		oauthProviderError(c, http.StatusUnauthorized, "unauthorized", "sign-in required")
		return
	}
	var req oauthAuthorizeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		oauthProviderError(c, http.StatusBadRequest, "invalid_request", "invalid authorization request")
		return
	}
	client, code, valid := h.validate(&req)
	if !valid {
		status := http.StatusBadRequest
		if code == "oauth_not_configured" {
			status = http.StatusServiceUnavailable
		}
		oauthProviderError(c, status, code, "invalid authorization request")
		return
	}
	if req.Decision == "deny" {
		params := url.Values{"error": {"access_denied"}}
		if req.State != "" {
			params.Set("state", req.State)
		}
		c.JSON(http.StatusOK, gin.H{"redirect_to": oauthRedirect(req.RedirectURI, params)})
		return
	}
	if req.Decision != "" && req.Decision != "approve" {
		oauthProviderError(c, http.StatusBadRequest, "invalid_request", "unknown decision")
		return
	}
	raw, err := randomOAuthSecret()
	if err != nil {
		oauthProviderError(c, http.StatusInternalServerError, "server_error", "could not issue code")
		return
	}
	record := models.OAuthProviderCode{
		CodeHash:            hashOAuthSecret(raw),
		ClientID:            client.id,
		UserID:              userID,
		RedirectURI:         req.RedirectURI,
		Scope:               req.Scope,
		CodeChallenge:       req.CodeChallenge,
		CodeChallengeMethod: req.CodeChallengeMethod,
		ExpiresAt:           time.Now().UTC().Add(oauthProviderCodeTTL),
	}
	if err := h.db.Create(&record).Error; err != nil {
		oauthProviderError(c, http.StatusInternalServerError, "server_error", "could not issue code")
		return
	}
	params := url.Values{"code": {raw}}
	if req.State != "" {
		params.Set("state", req.State)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"redirect_to": oauthRedirect(req.RedirectURI, params)})
}

type oauthTokenRequest struct {
	GrantType    string `json:"grant_type" form:"grant_type"`
	Code         string `json:"code" form:"code"`
	RedirectURI  string `json:"redirect_uri" form:"redirect_uri"`
	ClientID     string `json:"client_id" form:"client_id"`
	ClientSecret string `json:"client_secret" form:"client_secret"`
	CodeVerifier string `json:"code_verifier" form:"code_verifier"`
}

func secretMatches(given, expected string) bool {
	g := sha256.Sum256([]byte(given))
	e := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(g[:], e[:]) == 1
}

// Token handles POST /api/oauth/token (authorization_code grant). Client
// credentials may arrive via HTTP Basic or the form/JSON body.
func (h *OAuthProviderHandler) Token(c *gin.Context) {
	var req oauthTokenRequest
	if strings.Contains(c.GetHeader("Content-Type"), "application/json") {
		_ = c.ShouldBindJSON(&req)
	} else {
		_ = c.ShouldBind(&req)
	}
	if id, secret, ok := c.Request.BasicAuth(); ok {
		req.ClientID, req.ClientSecret = id, secret
	}
	client, configured := h.client()
	if !configured {
		oauthProviderError(c, http.StatusServiceUnavailable, "oauth_not_configured", "provider not configured")
		return
	}
	if req.ClientID != client.id || !secretMatches(req.ClientSecret, client.secret) {
		c.Header("WWW-Authenticate", `Basic realm="feok-oauth"`)
		oauthProviderError(c, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}
	if req.GrantType != "authorization_code" {
		oauthProviderError(c, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
		return
	}
	if req.Code == "" {
		oauthProviderError(c, http.StatusBadRequest, "invalid_grant", "missing code")
		return
	}
	var record models.OAuthProviderCode
	if err := h.db.Where("code_hash = ?", hashOAuthSecret(req.Code)).First(&record).Error; err != nil {
		oauthProviderError(c, http.StatusBadRequest, "invalid_grant", "code is invalid or expired")
		return
	}
	now := time.Now().UTC()
	if record.ClientID != client.id || record.UsedAt != nil || !record.ExpiresAt.After(now) {
		oauthProviderError(c, http.StatusBadRequest, "invalid_grant", "code is invalid or expired")
		return
	}
	if req.RedirectURI != record.RedirectURI {
		oauthProviderError(c, http.StatusBadRequest, "invalid_grant", "redirect_uri does not match the authorization request")
		return
	}
	if record.CodeChallenge != "" {
		sum := sha256.Sum256([]byte(req.CodeVerifier))
		challenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if req.CodeVerifier == "" || subtle.ConstantTimeCompare([]byte(challenge), []byte(record.CodeChallenge)) != 1 {
			oauthProviderError(c, http.StatusBadRequest, "invalid_grant", "code_verifier does not match")
			return
		}
	}
	// Claim the code atomically so it can be redeemed exactly once.
	claim := h.db.Model(&models.OAuthProviderCode{}).
		Where("id = ? AND used_at IS NULL", record.ID).
		Update("used_at", now)
	if claim.Error != nil || claim.RowsAffected != 1 {
		oauthProviderError(c, http.StatusBadRequest, "invalid_grant", "code is invalid or expired")
		return
	}
	raw, err := randomOAuthSecret()
	if err != nil {
		oauthProviderError(c, http.StatusInternalServerError, "server_error", "could not issue token")
		return
	}
	token := models.OAuthProviderToken{
		TokenHash: hashOAuthSecret(raw),
		ClientID:  client.id,
		UserID:    record.UserID,
		Scope:     record.Scope,
		ExpiresAt: now.Add(oauthProviderTokenTTL),
	}
	if err := h.db.Create(&token).Error; err != nil {
		oauthProviderError(c, http.StatusInternalServerError, "server_error", "could not issue token")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"access_token": raw,
		"token_type":   "Bearer",
		"expires_in":   int(oauthProviderTokenTTL.Seconds()),
		"scope":        record.Scope,
	})
}

// userLevelToTrustLevel reverses TrustLevelToUserLevel for users whose feok
// level came from NodeLoc (normal/basic/member/regular/leader = TL0..TL4).
func userLevelToTrustLevel(level string) int {
	switch level {
	case "basic":
		return 1
	case "member":
		return 2
	case "regular":
		return 3
	case "leader":
		return 4
	default:
		return 0
	}
}

// Userinfo handles GET /api/oauth/userinfo with a provider access token.
// Beyond identity it exposes the feok level and domain quota so 乐子Mail can
// size the mailbox quota from the feok tier (base 5, higher tiers more),
// taking the higher of the NodeLoc and feok tiers and never shrinking.
func (h *OAuthProviderHandler) Userinfo(c *gin.Context) {
	header := c.GetHeader("Authorization")
	raw, found := strings.CutPrefix(header, "Bearer ")
	if !found || strings.TrimSpace(raw) == "" {
		c.Header("WWW-Authenticate", "Bearer")
		oauthProviderError(c, http.StatusUnauthorized, "invalid_token", "bearer token required")
		return
	}
	var token models.OAuthProviderToken
	if err := h.db.Where("token_hash = ?", hashOAuthSecret(strings.TrimSpace(raw))).First(&token).Error; err != nil ||
		token.RevokedAt != nil || !token.ExpiresAt.After(time.Now().UTC()) {
		c.Header("WWW-Authenticate", "Bearer")
		oauthProviderError(c, http.StatusUnauthorized, "invalid_token", "token is invalid or expired")
		return
	}
	var user models.User
	if err := h.db.First(&user, token.UserID).Error; err != nil || user.Status != "active" {
		oauthProviderError(c, http.StatusUnauthorized, "invalid_token", "account is not active")
		return
	}

	// NodeLoc subject, if this account is bound to one.
	nodelocID := ""
	var identity models.OAuthIdentity
	if err := h.db.Where("user_id = ? AND provider = ?", user.ID, "nodeloc").First(&identity).Error; err == nil {
		nodelocID = identity.Subject
	} else if user.Provider == "nodeloc" && user.OAuthID != nil {
		nodelocID = *user.OAuthID
	}

	levelQuota := GetQuotaForLevel(h.db, user.UserLevel)
	suggestedMailQuota := levelQuota
	if suggestedMailQuota < 5 {
		suggestedMailQuota = 5
	}
	out := gin.H{
		"id":                   user.ID,
		"sub":                  strconv.FormatUint(uint64(user.ID), 10),
		"username":             user.Username,
		"preferred_username":   user.Username,
		"tier":                 user.UserLevel,
		"user_level":           user.UserLevel,
		"domain_quota":         user.DomainQuota,
		"level_domain_quota":   levelQuota,
		"suggested_mail_quota": suggestedMailQuota,
	}
	if strings.Contains(token.Scope, "email") {
		out["email"] = user.Email
		out["email_verified"] = user.EmailVerified
	}
	if user.Avatar != nil && *user.Avatar != "" {
		out["avatar"] = *user.Avatar
		out["picture"] = *user.Avatar
	}
	if nodelocID != "" {
		out["nodeloc_id"] = nodelocID
		out["nodeloc_tier"] = userLevelToTrustLevel(user.UserLevel)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, out)
}
