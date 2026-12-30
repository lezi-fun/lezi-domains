package handler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	secretcrypto "opendomain/pkg/crypto"
	"opendomain/pkg/timeutil"
	"opendomain/plugins"
)

const activityZone = "Asia/Shanghai"
const activityCouponPrefix = "ACTIVITY-PRIVATE-"
const activitySecretContext = "feok/activity/turnstile/v1\n"

var activityLocation = func() *time.Location {
	l, err := time.LoadLocation(activityZone)
	if err != nil {
		panic(err)
	}
	return l
}()

type activityRule struct {
	Kind       string  `json:"kind"`
	Threshold  int     `json:"threshold"`
	Amount     float64 `json:"amount"`
	Uses       int     `json:"uses"`
	ExpiryDays int     `json:"expiry_days"`
	Stackable  bool    `json:"stackable"`
	Scene      string  `json:"scene"`
}

type activityConfig struct {
	ID              int `gorm:"primaryKey;autoIncrement:false"`
	Enabled         bool
	Sitekey         string
	EncryptedSecret string         `json:"-"`
	Rules           []activityRule `gorm:"serializer:json;type:text"`
	Revision        int64
}

func (activityConfig) TableName() string { return "activity_config" }

type activityCheckin struct {
	UserID    uint   `gorm:"primaryKey;autoIncrement:false"`
	Day       string `gorm:"primaryKey"`
	Streak    int
	Total     int
	CreatedAt time.Time
}

func (activityCheckin) TableName() string { return "activity_checkins" }

type activityChallenge struct {
	TokenHash string `gorm:"primaryKey"`
	UserID    uint
	CreatedAt time.Time
}

func (activityChallenge) TableName() string { return "activity_challenges" }

type activityReward struct {
	UserID    uint      `json:"-"`
	CouponID  uint      `gorm:"primaryKey;autoIncrement:false" json:"coupon_id"`
	Kind      string    `json:"kind"`
	Threshold int       `json:"threshold"`
	Day       string    `json:"day"`
	IssuedAt  time.Time `json:"issued_at"`
	Amount    float64   `json:"amount"`
	EventKey  string    `json:"-"`
}

func (activityReward) TableName() string { return "activity_rewards" }

type ActivityHandler struct {
	db     *gorm.DB
	cfg    *config.Config
	verify func(context.Context, string, string, string, time.Time) error
	now    func() time.Time
}

func NewActivityHandler(db *gorm.DB, cfg *config.Config) *ActivityHandler {
	return &ActivityHandler{db: db, cfg: cfg, verify: activityVerifyTurnstile, now: timeutil.Now}
}

func activityDay(now time.Time) string { return now.In(activityLocation).Format("2006-01-02") }
func activityPreviousDay(now time.Time) string {
	return activityDay(now.In(activityLocation).AddDate(0, 0, -1))
}
func activityHost(cfg *config.Config) string {
	u, err := url.Parse(cfg.FrontendURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Opaque != "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
func activityConfigSecret(cfg *config.Config, row activityConfig) (string, error) {
	if !plugins.CanEncrypt(cfg) || row.EncryptedSecret == "" || row.Sitekey == "" || activityHost(cfg) == "" {
		return "", errors.New("Activity verification is not configured")
	}
	v, err := secretcrypto.Decrypt(row.EncryptedSecret, cfg.PluginEncryptionKey)
	if err != nil || !strings.HasPrefix(v, activitySecretContext+row.Sitekey+"\n") {
		return "", errors.New("Activity verification is not configured")
	}
	return strings.TrimPrefix(v, activitySecretContext+row.Sitekey+"\n"), nil
}
func activityRuleCoupon(rule activityRule, now time.Time) (models.Coupon, error) {
	if rule.Uses < 1 || rule.Uses > 100 || rule.ExpiryDays < 1 || rule.ExpiryDays > 3650 {
		return models.Coupon{}, errors.New("Invalid reward uses or expiry")
	}
	v := rule.Amount
	until := now.AddDate(0, 0, rule.ExpiryDays)
	x := models.Coupon{DiscountType: "fixed", DiscountValue: &v, MaxUses: rule.Uses, ValidFrom: now, ValidUntil: &until, IsActive: true, IsReusable: rule.Uses > 1,
		Rules: &models.CouponRules{Stackable: rule.Stackable, PerUser: rule.Uses, MaxClaims: 1, Scene: rule.Scene}}
	return x, adminCouponRules(x)
}
func validateActivityRules(rules []activityRule) error {
	if len(rules) > 20 {
		return errors.New("Too many reward rules")
	}
	seen := map[string]bool{}
	for _, rule := range rules {
		if rule.Kind != "daily" && rule.Kind != "first" && rule.Kind != "streak" && rule.Kind != "total" {
			return errors.New("Invalid reward kind")
		}
		if rule.Threshold < 1 || rule.Threshold > 3650 || ((rule.Kind == "daily" || rule.Kind == "first") && rule.Threshold != 1) {
			return errors.New("Invalid reward threshold")
		}
		key := fmt.Sprintf("%s:%d", rule.Kind, rule.Threshold)
		if seen[key] {
			return errors.New("Duplicate reward milestone")
		}
		seen[key] = true
		if _, err := activityRuleCoupon(rule, timeutil.Now()); err != nil {
			return err
		}
	}
	return nil
}
func mintActivityCoupon(tx *gorm.DB, uid uint, description string, rule activityRule, now time.Time) (uint, error) {
	x, err := activityRuleCoupon(rule, now.UTC())
	if err != nil {
		return 0, err
	}
	var bytes [16]byte
	if _, err = rand.Read(bytes[:]); err != nil {
		return 0, err
	}
	x.Code = activityCouponPrefix + strings.ToUpper(hex.EncodeToString(bytes[:]))
	x.Description = description
	switch rule.Kind {
	case "daily", "first", "streak", "total", "github":
		x.ActivitySource = rule.Kind
	default:
		return 0, errors.New("Invalid activity reward source")
	}
	if err = tx.Create(&x).Error; err != nil {
		return 0, err
	}
	if err = tx.Create(&models.CouponClaim{UserID: uid, CouponID: x.ID, ClaimedAt: now.UTC()}).Error; err != nil {
		return 0, err
	}
	return x.ID, nil
}
func activityAuth(c *gin.Context, admin bool) (uint, bool) {
	uid, ok := middleware.GetUserID(c)
	if !ok || uid == 0 {
		bad(c, 401, "Unauthorized")
		return 0, false
	}
	if admin && c.GetBool("is_admin") == false {
		bad(c, 403, "Forbidden")
		return 0, false
	}
	c.Header("Cache-Control", "private, no-store")
	return uid, true
}
func loadActivityConfig(db *gorm.DB) (activityConfig, error) {
	var row activityConfig
	err := db.Where("id=1").Take(&row).Error
	if row.Rules == nil {
		row.Rules = []activityRule{}
	}
	return row, err
}
func activityAdminView(cfg *config.Config, row activityConfig) gin.H {
	_, err := activityConfigSecret(cfg, row)
	return gin.H{"enabled": row.Enabled, "timezone": activityZone, "sitekey": row.Sitekey, "secret_configured": err == nil, "rules": row.Rules, "revision": row.Revision}
}
func (h *ActivityHandler) AdminGet(c *gin.Context) {
	if _, ok := activityAuth(c, true); !ok {
		return
	}
	row, err := loadActivityConfig(h.db.WithContext(c.Request.Context()))
	if err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	c.JSON(200, activityAdminView(h.cfg, row))
}
func (h *ActivityHandler) AdminPut(c *gin.Context) {
	if _, ok := activityAuth(c, true); !ok {
		return
	}
	var req struct {
		Enabled  bool           `json:"enabled"`
		Sitekey  string         `json:"sitekey"`
		Secret   string         `json:"secret"`
		Rules    []activityRule `json:"rules"`
		Revision int64          `json:"revision"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
	if c.ShouldBindJSON(&req) != nil || req.Revision < 0 || len(req.Sitekey) > 256 || len(req.Secret) > 2048 || strings.TrimSpace(req.Sitekey) != req.Sitekey || strings.TrimSpace(req.Secret) != req.Secret || strings.ContainsAny(req.Sitekey, "\r\n\t ") || strings.ContainsAny(req.Secret, "\r\n\t ") || validateActivityRules(req.Rules) != nil {
		bad(c, 400, "Invalid activity configuration")
		return
	}
	if req.Rules == nil {
		req.Rules = []activityRule{}
	}
	var row activityConfig
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var err error
		if row, err = loadActivityConfig(tx.Clauses(rowLock)); err != nil {
			return err
		}
		// Missing revision decodes to zero, which is valid only for a pristine
		// configuration. An already-written program requires its current revision.
		if req.Revision != row.Revision {
			return errActivityChanged
		}
		if req.Secret != "" {
			if !plugins.CanEncrypt(h.cfg) || req.Sitekey == "" {
				return walletErr("Secret encryption or Turnstile sitekey is not configured")
			}
			row.EncryptedSecret, err = secretcrypto.Encrypt(activitySecretContext+req.Sitekey+"\n"+req.Secret, h.cfg.PluginEncryptionKey)
			if err != nil {
				return err
			}
		} else if req.Sitekey != row.Sitekey {
			// A changed sitekey must be explicitly paired with its corresponding secret.
			if req.Sitekey != "" {
				return walletErr("Supply a new Turnstile secret when changing the sitekey")
			}
			row.EncryptedSecret = ""
		}
		row.Enabled = req.Enabled
		row.Sitekey = req.Sitekey
		row.Rules = req.Rules
		row.Revision++
		if row.Enabled {
			if _, e := activityConfigSecret(h.cfg, row); e != nil {
				return walletErr(e.Error())
			}
		}
		return tx.Save(&row).Error
	})
	if errors.Is(err, errActivityChanged) {
		bad(c, 409, "Activity configuration changed; reload before saving")
		return
	}
	if err != nil {
		walletFailure(c, err)
		return
	}
	c.JSON(200, activityAdminView(h.cfg, row))
}
func (h *ActivityHandler) summary(c *gin.Context, uid uint, granted []activityReward) {
	db := h.db.WithContext(c.Request.Context())
	row, err := loadActivityConfig(db)
	if err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	now := h.now()
	today := activityDay(now)
	var history []activityCheckin
	if err = db.Where("user_id=?", uid).Order("day DESC").Limit(31).Find(&history).Error; err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	days := make([]string, 0, len(history))
	for _, d := range history {
		days = append(days, d.Day)
	}
	checked, streak, total := false, 0, 0
	if len(history) > 0 {
		latest := history[0]
		checked = latest.Day == today
		total = latest.Total
		if checked || latest.Day == activityPreviousDay(now) {
			streak = latest.Streak
		}
	}
	rewards := []activityReward{}
	if err = db.Where("user_id=?", uid).Order("issued_at DESC,coupon_id DESC").Limit(100).Find(&rewards).Error; err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	// Earned milestone keys are independent of the bounded recent reward history.
	var earned []string
	if err = db.Model(&activityReward{}).Where("user_id=? AND kind<>'daily'", uid).Order("event_key").Pluck("event_key", &earned).Error; err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	if earned == nil {
		earned = []string{}
	}
	if granted == nil {
		granted = []activityReward{}
	}
	_, e := activityConfigSecret(h.cfg, row)
	c.JSON(200, gin.H{"enabled": row.Enabled, "available": row.Enabled && e == nil, "sitekey": row.Sitekey, "timezone": activityZone, "today": today, "checked_in": checked, "streak": streak, "total": total, "days": days, "rules": row.Rules, "rewards": rewards, "earned_milestones": earned, "granted": granted})
}
func (h *ActivityHandler) Summary(c *gin.Context) {
	uid, ok := activityAuth(c, false)
	if !ok {
		return
	}
	h.summary(c, uid, nil)
}

var errActivityReplay = errors.New("challenge already used or rate limit exceeded")
var errActivityChanged = errors.New("activity configuration changed")

func lockActiveActivityUser(tx *gorm.DB, uid uint) error {
	var user models.User
	return tx.Clauses(rowLock).Select("id").Where("id=? AND status='active'", uid).Take(&user).Error
}
func reserveActivityChallenge(db *gorm.DB, uid uint, hash string, now time.Time) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockActiveActivityUser(tx, uid); err != nil {
			return err
		}
		// Expired hashes can be discarded; Siteverify never accepts challenges older than 5 minutes.
		// Bounded per-user verification quota limits charging the external service.
		var n int64
		if err := tx.Model(&activityChallenge{}).Where("user_id=? AND created_at>?", uid, now.Add(-10*time.Minute)).Count(&n).Error; err != nil {
			return err
		}
		if n >= 12 {
			return errActivityReplay
		}
		if err := tx.Where("created_at<?", now.Add(-15*time.Minute)).Delete(&activityChallenge{}).Error; err != nil {
			return err
		}
		q := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&activityChallenge{TokenHash: hash, UserID: uid, CreatedAt: now})
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return errActivityReplay
		}
		return nil
	})
}
func activityLatest(tx *gorm.DB, uid uint) (activityCheckin, error) {
	var last activityCheckin
	err := tx.Where("user_id=?", uid).Order("day DESC").Take(&last).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return last, err
}
func activityRuleEvent(rule activityRule, check activityCheckin) string {
	match := false
	switch rule.Kind {
	case "daily":
		return "daily:" + check.Day
	case "first":
		match = check.Total == 1
	case "streak":
		match = check.Streak >= rule.Threshold
	case "total":
		match = check.Total >= rule.Threshold
	}
	if match {
		return fmt.Sprintf("%s:%d", rule.Kind, rule.Threshold)
	}
	return ""
}
func recordActivityCheckin(db *gorm.DB, uid uint, configRevision int64, now time.Time) ([]activityReward, error) {
	granted := []activityReward{}
	err := db.Transaction(func(tx *gorm.DB) error {
		// Shared lock ensures a disable/reconfigure operation cannot race the final award.
		row, err := loadActivityConfig(tx.Clauses(clause.Locking{Strength: "SHARE"}))
		if err != nil {
			return err
		}
		if !row.Enabled || row.Revision != configRevision {
			return errActivityChanged
		}
		if err = validateActivityRules(row.Rules); err != nil {
			return err
		}
		if err = lockActiveActivityUser(tx, uid); err != nil {
			return err
		}
		last, err := activityLatest(tx, uid)
		if err != nil {
			return err
		}
		day := activityDay(now)
		// Future records (clock rollback) never permit a second award for prior days.
		if last.Day >= day {
			return nil
		}
		check := activityCheckin{UserID: uid, Day: day, Streak: 1, Total: last.Total + 1, CreatedAt: now.UTC()}
		if last.Day == activityPreviousDay(now) {
			check.Streak = last.Streak + 1
		}
		if err = tx.Create(&check).Error; err != nil {
			return err
		}
		sort.SliceStable(row.Rules, func(i, j int) bool {
			return row.Rules[i].Kind < row.Rules[j].Kind || (row.Rules[i].Kind == row.Rules[j].Kind && row.Rules[i].Threshold < row.Rules[j].Threshold)
		})
		for _, rule := range row.Rules {
			event := activityRuleEvent(rule, check)
			if event == "" {
				continue
			}
			var n int64
			if err = tx.Model(&activityReward{}).Where("user_id=? AND event_key=?", uid, event).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				continue
			}
			description := fmt.Sprintf("Activity reward · %s", rule.Kind)
			if rule.Kind == "streak" || rule.Kind == "total" {
				description += fmt.Sprintf(" · %d", rule.Threshold)
			}
			cid, e := mintActivityCoupon(tx, uid, description, rule, now)
			if e != nil {
				return e
			}
			reward := activityReward{UserID: uid, CouponID: cid, Kind: rule.Kind, Threshold: rule.Threshold, Day: day, IssuedAt: now.UTC(), Amount: rule.Amount, EventKey: event}
			if err = tx.Create(&reward).Error; err != nil {
				return err
			}
			granted = append(granted, reward)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return granted, nil
}
func (h *ActivityHandler) Checkin(c *gin.Context) {
	uid, ok := activityAuth(c, false)
	if !ok {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(&req) != nil || len(req.Token) < 1 || len(req.Token) > 2048 || strings.TrimSpace(req.Token) != req.Token {
		bad(c, 400, "Complete the Turnstile challenge")
		return
	}
	db := h.db.WithContext(c.Request.Context())
	now := h.now()
	row, err := loadActivityConfig(db)
	if err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	if !row.Enabled {
		bad(c, 503, "Check-in is disabled")
		return
	}
	latest, err := activityLatest(db, uid)
	if err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	if latest.Day >= activityDay(now) {
		h.summary(c, uid, nil)
		return
	}
	secret, err := activityConfigSecret(h.cfg, row)
	if err != nil {
		bad(c, 503, "Activity verification is unavailable")
		return
	}
	digest := sha256.Sum256([]byte(req.Token))
	if err = reserveActivityChallenge(db, uid, hex.EncodeToString(digest[:]), now); err != nil {
		if errors.Is(err, errActivityReplay) {
			bad(c, 429, "Challenge already used or too many attempts")
			return
		}
		bad(c, 500, "Activity service unavailable")
		return
	}
	if err = h.verify(c.Request.Context(), secret, req.Token, activityHost(h.cfg), now); err != nil {
		if errors.Is(err, errActivityChallengeUnavailable) {
			bad(c, 503, "Activity verification is unavailable")
			return
		}
		bad(c, 400, "Turnstile verification failed; refresh the challenge and retry")
		return
	}
	granted, err := recordActivityCheckin(db, uid, row.Revision, h.now())
	if errors.Is(err, errActivityChanged) {
		bad(c, 409, "Activity configuration changed; refresh and retry")
		return
	}
	if err != nil {
		bad(c, 500, "Activity service unavailable")
		return
	}
	h.summary(c, uid, granted)
}
