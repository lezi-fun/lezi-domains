package handler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/config"
	"opendomain/internal/models"
	seal "opendomain/pkg/crypto"
	"opendomain/plugins"
)

const githubActivityReward = 50
const githubActivityCallback = "/activity/github/callback"
const githubActivityStateTTL = 10 * time.Minute

var (
	githubActivityName       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	githubActivityID         = regexp.MustCompile(`^[A-Za-z0-9]{1,100}$`)
	githubActivityOpaque     = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	errGithubActivityConfig  = errors.New("github activity configuration changed")
	errGithubActivityState   = errors.New("invalid or expired authorization")
	errGithubActivityBinding = errors.New("github account already linked or does not match")
	errGithubActivityRate    = errors.New("authorization rate limit")
	errGithubActivityAccount = errors.New("inactive or unverified account")
)

type activityGitHubSettings struct {
	ID                                  uint `gorm:"primaryKey;autoIncrement:false"`
	Enabled                             bool
	Owner, Repo, ClientID, SecretCipher string
	ExpiresDays                         int
	Revision                            int64
}

func (activityGitHubSettings) TableName() string { return "activity_github_settings" }

type activityGitHubState struct {
	StateHash            string `gorm:"primaryKey"`
	UserID               uint
	Purpose              string
	Revision             int64
	VerifierCipher       string
	CreatedAt, ExpiresAt time.Time
	UsedAt               *time.Time
}

func (activityGitHubState) TableName() string { return "activity_github_states" }

type activityGitHubBinding struct {
	UserID               uint  `gorm:"primaryKey;autoIncrement:false"`
	GithubID             int64 `gorm:"uniqueIndex"`
	Login                string
	CreatedAt, UpdatedAt time.Time
}

func (activityGitHubBinding) TableName() string { return "activity_github_bindings" }

type activityGitHubAward struct {
	UserID     uint  `gorm:"primaryKey;autoIncrement:false"`
	GithubID   int64 `gorm:"uniqueIndex"`
	CouponID   uint  `gorm:"uniqueIndex"`
	Repository string
	CreatedAt  time.Time
}

func (activityGitHubAward) TableName() string { return "activity_github_awards" }

type ActivityGitHubHandler struct {
	db     *gorm.DB
	cfg    *config.Config
	client *http.Client
	now    func() time.Time
}

func NewActivityGitHubHandler(db *gorm.DB, cfg *config.Config) *ActivityGitHubHandler {
	return &ActivityGitHubHandler{db: db, cfg: cfg, client: &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}, now: func() time.Time { return time.Now().UTC() }}
}

func (h *ActivityGitHubHandler) callbackURL() string {
	u, err := url.Parse(h.cfg.FrontendURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return ""
	}
	return "https://" + u.Host + githubActivityCallback
}

func (h *ActivityGitHubHandler) settings(db *gorm.DB, lock bool) (s activityGitHubSettings, err error) {
	if lock {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err = db.First(&s, 1).Error
	return
}

func (h *ActivityGitHubHandler) ready(s activityGitHubSettings) bool {
	if !s.Enabled || !githubActivityName.MatchString(s.Owner) || !githubActivityName.MatchString(s.Repo) || !githubActivityID.MatchString(s.ClientID) || s.SecretCipher == "" || !plugins.CanEncrypt(h.cfg) || h.callbackURL() == "" {
		return false
	}
	_, e := h.secret(s)
	return e == nil
}

func (h *ActivityGitHubHandler) secret(s activityGitHubSettings) (string, error) {
	plain, err := seal.Decrypt(s.SecretCipher, h.cfg.PluginEncryptionKey)
	prefix := "github-activity-client:" + s.ClientID + ":"
	if err != nil || !strings.HasPrefix(plain, prefix) || len(plain) == len(prefix) {
		return "", errGithubActivityConfig
	}
	return strings.TrimPrefix(plain, prefix), nil
}

func githubActivitySiteErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errGithubActivityConfig):
		bad(c, 409, "GitHub activity is unavailable or its configuration changed. Please retry later.")
	case errors.Is(err, errGithubActivityState):
		bad(c, 400, "GitHub authorization expired or was already used. Start again.")
	case errors.Is(err, errGithubActivityBinding):
		bad(c, 409, "The GitHub account does not match your binding or is already linked to another account.")
	case errors.Is(err, errGithubActivityRate):
		bad(c, 429, "Too many GitHub authorization attempts. Please wait before retrying.")
	case errors.Is(err, errGithubActivityAccount):
		bad(c, 403, "An active, verified FEOK account is required.")
	default:
		bad(c, 503, "GitHub activity unavailable. Please retry later.")
	}
}

func githubActivityRepo(s activityGitHubSettings) string {
	if !githubActivityName.MatchString(s.Owner) || !githubActivityName.MatchString(s.Repo) {
		return ""
	}
	return "https://github.com/" + s.Owner + "/" + s.Repo
}

func (h *ActivityGitHubHandler) adminResult(s activityGitHubSettings) gin.H {
	return gin.H{"enabled": s.Enabled, "owner": s.Owner, "repo": s.Repo, "client_id": s.ClientID,
		"has_secret": s.SecretCipher != "", "callback_url": h.callbackURL(), "reward_nl": githubActivityReward,
		"expires_days": s.ExpiresDays, "revision": s.Revision, "can_encrypt": plugins.CanEncrypt(h.cfg)}
}

func (h *ActivityGitHubHandler) AdminGet(c *gin.Context) {
	if _, ok := activityAuth(c, true); !ok {
		return
	}
	s, err := h.settings(h.db.WithContext(c.Request.Context()), false)
	if err != nil {
		githubActivitySiteErr(c, err)
		return
	}
	c.JSON(200, h.adminResult(s))
}

func (h *ActivityGitHubHandler) AdminPut(c *gin.Context) {
	if _, ok := activityAuth(c, true); !ok {
		return
	}
	var req struct {
		Enabled           bool   `json:"enabled"`
		Owner             string `json:"owner"`
		Repo              string `json:"repo"`
		ClientID          string `json:"client_id"`
		ClientSecret      string `json:"client_secret"`
		ExpiresDays       int    `json:"expires_days"`
		Revision          int64  `json:"revision"`
		AcknowledgePolicy bool   `json:"acknowledge_policy"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(&req) != nil {
		bad(c, 400, "Invalid request")
		return
	}
	req.Owner = strings.ToLower(strings.TrimSpace(req.Owner))
	req.Repo = strings.ToLower(strings.TrimSpace(req.Repo))
	req.ClientID = strings.TrimSpace(req.ClientID)
	if req.ExpiresDays == 0 {
		req.ExpiresDays = 30
	}
	if req.ExpiresDays < 1 || req.ExpiresDays > 365 ||
		req.Owner != "" && !githubActivityName.MatchString(req.Owner) ||
		req.Repo != "" && !githubActivityName.MatchString(req.Repo) ||
		req.ClientID != "" && !githubActivityID.MatchString(req.ClientID) ||
		len(req.ClientSecret) > 2048 || strings.ContainsAny(req.ClientSecret, "\r\n\t ") {
		bad(c, 400, "Invalid GitHub activity configuration")
		return
	}
	if req.Enabled && !req.AcknowledgePolicy {
		bad(c, 400, "GitHub's acceptance policy must be reviewed and acknowledged before enabling this activity.")
		return
	}
	var s activityGitHubSettings
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var e error
		s, e = h.settings(tx, true)
		if e != nil {
			return e
		}
		if s.Revision != req.Revision {
			return errGithubActivityConfig
		}
		if s.ClientID != req.ClientID {
			s.SecretCipher = ""
		}
		s.Owner, s.Repo, s.ClientID = req.Owner, req.Repo, req.ClientID
		s.ExpiresDays, s.Enabled = req.ExpiresDays, req.Enabled
		if req.ClientSecret != "" {
			if !plugins.CanEncrypt(h.cfg) || s.ClientID == "" {
				return errGithubActivityConfig
			}
			s.SecretCipher, e = seal.Encrypt("github-activity-client:"+s.ClientID+":"+req.ClientSecret, h.cfg.PluginEncryptionKey)
			if e != nil {
				return e
			}
		}
		if s.Enabled {
			if !h.ready(s) {
				return errGithubActivityConfig
			}
			if _, e = h.secret(s); e != nil {
				return e
			}
		}
		s.Revision++
		return tx.Save(&s).Error
	})
	if err != nil {
		githubActivitySiteErr(c, err)
		return
	}
	c.JSON(200, h.adminResult(s))
}

func githubActivityUser(db *gorm.DB, uid uint, lock bool) error {
	if lock {
		db = db.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var u models.User
	err := db.Select("id", "email_verified", "status").First(&u, uid).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (!u.EmailVerified || u.Status != "active") {
		return errGithubActivityAccount
	}
	return err
}

func (h *ActivityGitHubHandler) summary(db *gorm.DB, uid uint, s activityGitHubSettings) (gin.H, error) {
	var b activityGitHubBinding
	e := db.First(&b, "user_id=?", uid).Error
	if e != nil && !errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, e
	}
	var count int64
	if e = db.Model(&activityGitHubAward{}).Where("user_id=?", uid).Count(&count).Error; e != nil {
		return nil, e
	}
	return gin.H{"enabled": h.ready(s), "bound": b.UserID != 0, "login": b.Login, "claimed": count > 0,
		"reward_nl": githubActivityReward, "repository_url": githubActivityRepo(s)}, nil
}

func (h *ActivityGitHubHandler) Summary(c *gin.Context) {
	uid, ok := activityAuth(c, false)
	if !ok {
		return
	}
	db := h.db.WithContext(c.Request.Context())
	s, e := h.settings(db, false)
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	res, e := h.summary(db, uid, s)
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	c.JSON(200, res)
}

func githubActivityRandom() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func githubActivityHash(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

func (h *ActivityGitHubHandler) Start(c *gin.Context) {
	uid, ok := activityAuth(c, false)
	if !ok {
		return
	}
	var req struct {
		Purpose string `json:"purpose"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if c.ShouldBindJSON(&req) != nil || req.Purpose != "bind" && req.Purpose != "claim" {
		bad(c, 400, "Invalid authorization purpose")
		return
	}
	db := h.db.WithContext(c.Request.Context())
	state, e := githubActivityRandom()
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	verifier, e := githubActivityRandom()
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	now := h.now()
	var s activityGitHubSettings
	e = db.Transaction(func(tx *gorm.DB) error {
		if e := githubActivityUser(tx, uid, true); e != nil {
			return e
		}
		var e error
		s, e = h.settings(tx, false)
		if e != nil {
			return e
		}
		if !h.ready(s) {
			return errGithubActivityConfig
		}
		if _, e = h.secret(s); e != nil {
			return e
		}
		if req.Purpose == "claim" {
			var b activityGitHubBinding
			if e = tx.First(&b, "user_id=?", uid).Error; e != nil {
				if errors.Is(e, gorm.ErrRecordNotFound) {
					return errGithubActivityBinding
				}
				return e
			}
		}
		// Retain recent attempts even after consumption so rate limits cannot
		// be reset by using or replaying a state.
		var n int64
		if e = tx.Model(&activityGitHubState{}).Where("user_id=? AND created_at>?", uid, now.Add(-10*time.Minute)).Count(&n).Error; e != nil {
			return e
		}
		if n >= 5 {
			return errGithubActivityRate
		}
		hash := githubActivityHash(state)
		cipher, e := seal.Encrypt("github-activity-state:"+hash+":"+verifier, h.cfg.PluginEncryptionKey)
		if e != nil {
			return e
		}
		st := activityGitHubState{StateHash: hash, UserID: uid, Purpose: req.Purpose, Revision: s.Revision, VerifierCipher: cipher, CreatedAt: now, ExpiresAt: now.Add(githubActivityStateTTL)}
		return tx.Create(&st).Error
	})
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	// Clean up globally rather than waiting for abandoned users to return.
	// Run after the user-locked transaction, with a short independent budget:
	// a slow cleanup must not stop an otherwise valid authorization.
	cleanupCtx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
	_ = purgeGitHubActivityStates(h.db.WithContext(cleanupCtx), now)
	cancel()
	hash := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {s.ClientID}, "redirect_uri": {h.callbackURL()}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}, "code_challenge_method": {"S256"}}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"authorization_url": "https://github.com/login/oauth/authorize?" + q.Encode()})
}

// One bounded cleanup statement. PostgreSQL skips rows being used by other
// callbacks/cleaners; SQLite test databases serialize writes. Recent attempts
// remain for rate limiting even when their state has already been consumed.
func purgeGitHubActivityStates(db *gorm.DB, now time.Time) error {
	query := "DELETE FROM activity_github_states WHERE state_hash IN (SELECT state_hash FROM activity_github_states WHERE expires_at < ? ORDER BY expires_at, state_hash LIMIT 128"
	if db.Dialector.Name() == "postgres" {
		query += " FOR UPDATE SKIP LOCKED"
	}
	return db.Exec(query+")", now.Add(-time.Hour)).Error
}

type githubActivityIdentity struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

func (h *ActivityGitHubHandler) githubRequest(ctx context.Context, method, endpoint, token string, data url.Values, dst any) (int, error) {
	var body io.Reader
	if data != nil {
		body = strings.NewReader(data.Encode())
	}
	r, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return 0, e
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", "FEOK-activity/1.0")
	if data != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Accept", "application/vnd.github+json")
		r.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	}
	resp, e := h.client.Do(r)
	if e != nil {
		return 0, errors.New("github request failed")
	}
	defer resp.Body.Close()
	if dst != nil && resp.StatusCode == 200 {
		raw, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
		if e != nil || len(raw) > 65536 || json.Unmarshal(raw, dst) != nil {
			return 0, errors.New("invalid github response")
		}
	}
	return resp.StatusCode, nil
}

func (h *ActivityGitHubHandler) verifyGitHub(ctx context.Context, s activityGitHubSettings, verifier, code, purpose string) (githubActivityIdentity, bool, error) {
	var user githubActivityIdentity
	secret, e := h.secret(s)
	if e != nil {
		return user, false, e
	}
	var token struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	data := url.Values{"client_id": {s.ClientID}, "client_secret": {secret}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {h.callbackURL()}}
	status, e := h.githubRequest(ctx, "POST", "https://github.com/login/oauth/access_token", "", data, &token)
	if e != nil || status != 200 || !strings.HasPrefix(token.AccessToken, "ghu_") || len(token.AccessToken) < 20 || len(token.AccessToken) > 2048 || strings.ContainsAny(token.AccessToken, "\r\n\t ") || !strings.EqualFold(token.TokenType, "bearer") {
		return user, false, errors.New("GitHub App authorization unavailable")
	}
	status, e = h.githubRequest(ctx, "GET", "https://api.github.com/user", token.AccessToken, nil, &user)
	if e != nil || status != 200 || user.ID <= 0 || user.Type != "User" || !githubActivityName.MatchString(user.Login) {
		return user, false, errors.New("GitHub identity unavailable")
	}
	if purpose != "claim" {
		return user, false, nil
	}
	// Confirm public repository visibility first. The star endpoint's 404
	// could otherwise be caused by a missing/inaccessible repository.
	var repo struct {
		FullName   string `json:"full_name"`
		Private    *bool  `json:"private"`
		Visibility string `json:"visibility"`
	}
	path := s.Owner + "/" + s.Repo // validated path components, fixed HTTPS host
	status, e = h.githubRequest(ctx, "GET", "https://api.github.com/repos/"+path, token.AccessToken, nil, &repo)
	if e != nil || status != 200 || repo.Private == nil || *repo.Private || repo.Visibility != "public" || !strings.EqualFold(repo.FullName, path) {
		return user, false, errors.New("GitHub repository unavailable")
	}
	status, e = h.githubRequest(ctx, "GET", "https://api.github.com/user/starred/"+path, token.AccessToken, nil, nil)
	if e != nil {
		return user, false, e
	}
	switch status {
	case 204:
		return user, true, nil
	case 404:
		return user, false, nil
	default:
		return user, false, errors.New("GitHub star verification unavailable")
	}
}

// The binding is reward-specific, not an OAuth login or account merge. We also
// reject any conflicting already-linked login identity. No email is consulted.
func githubActivityCheckLoginBindings(tx *gorm.DB, uid uint, id int64) error {
	subject := strconv.FormatInt(id, 10)
	var count int64
	if e := tx.Model(&models.OAuthIdentity{}).Where("provider=? AND ((subject=? AND user_id<>?) OR (user_id=? AND subject<>?))", "github", subject, uid, uid, subject).Count(&count).Error; e != nil {
		return e
	}
	if count > 0 {
		return errGithubActivityBinding
	}
	if e := tx.Unscoped().Model(&models.User{}).Where("provider=? AND ((oauth_id=? AND id<>?) OR (id=? AND oauth_id<>?))", "github", subject, uid, uid, subject).Count(&count).Error; e != nil {
		return e
	}
	if count > 0 {
		return errGithubActivityBinding
	}
	return nil
}

func (h *ActivityGitHubHandler) consumeState(db *gorm.DB, uid uint, raw string) (st activityGitHubState, s activityGitHubSettings, verifier string, e error) {
	now := h.now()
	e = db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("state_hash=? AND user_id=?", githubActivityHash(raw), uid).First(&st).Error; e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				return errGithubActivityState
			}
			return e
		}
		if st.UsedAt != nil || !st.ExpiresAt.After(now) {
			return errGithubActivityState
		}
		s, e = h.settings(tx, false)
		if e != nil {
			return e
		}
		if !h.ready(s) || st.Revision != s.Revision {
			return errGithubActivityConfig
		}
		prefix := "github-activity-state:" + st.StateHash + ":"
		plain, e := seal.Decrypt(st.VerifierCipher, h.cfg.PluginEncryptionKey)
		if e != nil || !strings.HasPrefix(plain, prefix) {
			return errGithubActivityConfig
		}
		verifier = strings.TrimPrefix(plain, prefix)
		if !githubActivityOpaque.MatchString(verifier) {
			return errGithubActivityConfig
		}
		// One use even if network exchange times out: require a fresh
		// explicit authorization, not browser retry of a consumed code.
		ret := tx.Model(&activityGitHubState{}).Where("state_hash=? AND used_at IS NULL", st.StateHash).Updates(map[string]any{"used_at": now, "verifier_cipher": ""})
		if ret.Error != nil {
			return ret.Error
		}
		if ret.RowsAffected != 1 {
			return errGithubActivityState
		}
		return nil
	})
	return
}

func (h *ActivityGitHubHandler) Finish(c *gin.Context) {
	uid, ok := activityAuth(c, false)
	if !ok {
		return
	}
	var req struct {
		State string `json:"state"`
		Code  string `json:"code"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.ShouldBindJSON(&req) != nil || !githubActivityOpaque.MatchString(req.State) || len(req.Code) < 1 || len(req.Code) > 2048 || strings.ContainsAny(req.Code, "\r\n\t ") {
		bad(c, 400, "Invalid GitHub authorization")
		return
	}
	db := h.db.WithContext(c.Request.Context())
	if e := githubActivityUser(db, uid, false); e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	st, s, verifier, e := h.consumeState(db, uid, req.State)
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	user, starred, e := h.verifyGitHub(ctx, s, verifier, req.Code, st.Purpose)
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	var outcome string
	var res gin.H
	e = db.Transaction(func(tx *gorm.DB) error {
		// Serialize grants with user mutations and configuration changes; no
		// external calls are made while holding either database lock.
		if e := githubActivityUser(tx, uid, true); e != nil {
			return e
		}
		current, e := h.settings(tx, true)
		if e != nil {
			return e
		}
		if current.Revision != s.Revision || !h.ready(current) {
			return errGithubActivityConfig
		}
		if e = githubActivityCheckLoginBindings(tx, uid, user.ID); e != nil {
			return e
		}
		var b activityGitHubBinding
		e = tx.First(&b, "user_id=?", uid).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			if st.Purpose != "bind" {
				return errGithubActivityBinding
			}
			b = activityGitHubBinding{UserID: uid, GithubID: user.ID, Login: user.Login, CreatedAt: h.now(), UpdatedAt: h.now()}
			// Both identities must remain unique, including simultaneous
			// first bindings by different FEOK accounts.
			r := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&b)
			if r.Error != nil {
				return r.Error
			}
			if r.RowsAffected != 1 {
				return errGithubActivityBinding
			}
		} else if e != nil {
			return e
		} else if b.GithubID != user.ID {
			return errGithubActivityBinding
		}
		if b.Login != user.Login {
			if e = tx.Model(&b).Update("login", user.Login).Error; e != nil {
				return e
			}
		}
		outcome = "bound"
		if st.Purpose == "claim" {
			var award activityGitHubAward
			e = tx.Where("user_id=? OR github_id=?", uid, user.ID).First(&award).Error
			if e == nil {
				if award.UserID != uid || award.GithubID != user.ID {
					return errGithubActivityBinding
				}
				outcome = "already_claimed"
			} else if !errors.Is(e, gorm.ErrRecordNotFound) {
				return e
			} else if !starred {
				outcome = "not_starred"
			} else {
				now := h.now()
				coupon, e := mintActivityCoupon(tx, uid, "GitHub activity reward", activityRule{Kind: "github", Threshold: 1, Amount: githubActivityReward, Uses: 1, ExpiryDays: current.ExpiresDays, Stackable: true}, now)
				if e != nil {
					return e
				}
				award = activityGitHubAward{UserID: uid, GithubID: user.ID, CouponID: coupon, Repository: current.Owner + "/" + current.Repo, CreatedAt: now}
				if e = tx.Create(&award).Error; e != nil {
					return e
				}
				outcome = "claimed"
			}
		}
		res, e = h.summary(tx, uid, current)
		return e
	})
	if e != nil {
		githubActivitySiteErr(c, e)
		return
	}
	res["status"] = outcome
	c.Header("Cache-Control", "no-store")
	c.JSON(200, res)
}
