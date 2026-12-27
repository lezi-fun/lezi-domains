package handler

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"opendomain/internal/middleware"
	"opendomain/internal/models"
)

// Personal keys occupy a different credential namespace, middleware and router from JWTs and partner keys.
// No plaintext token (nor its verification digest) leaves this package except the single create response.
type memberDNSKey struct {
	ID                    uint `gorm:"primaryKey"`
	UserID                uint `gorm:"not null;index"`
	Name                  string
	ZoneKind              string
	ZoneID                uint
	ZoneName              string
	Scopes                int
	PublicID              string `gorm:"uniqueIndex"`
	Verifier              []byte `json:"-"`
	LastFour              string
	CreatedAt, ExpiresAt  time.Time
	RevokedAt, LastUsedAt *time.Time
	RateWindow            int64
	RateCount             int
}

func (memberDNSKey) TableName() string { return "member_dns_keys" }

type keyZone struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

var keyScopes = [...]string{"records:read", "records:create", "records:update", "records:delete"}

const (
	keyRead = 1 << iota
	keyCreate
	keyUpdate
	keyDelete
)
const memberKeyPerMinute = 60

var publicKeyIDRE = regexp.MustCompile(`^[a-z2-7]{16}$`)

func memberScopes(a []string) int {
	if len(a) == 0 || len(a) > len(keyScopes) {
		return 0
	}
	n := 0
	for _, s := range a {
		found := false
		for i, k := range keyScopes {
			if k == s && n&(1<<i) == 0 {
				n |= 1 << i
				found = true
				break
			}
		}
		if !found {
			return 0
		}
	}
	return n
}
func keySummary(k memberDNSKey) gin.H {
	scopes := []string{}
	for i, s := range keyScopes {
		if k.Scopes&(1<<i) != 0 {
			scopes = append(scopes, s)
		}
	}
	return gin.H{"id": k.ID, "name": k.Name, "zone": keyZone{ID: k.ZoneID, Name: k.ZoneName, Kind: k.ZoneKind}, "scopes": scopes, "display": "ldns_" + k.PublicID + "…" + k.LastFour, "created_at": k.CreatedAt, "expires_at": k.ExpiresAt, "last_used_at": k.LastUsedAt, "revoked_at": k.RevokedAt}
}

type MemberDNSRecordRoutes struct{ List, Create, Update, Delete gin.HandlerFunc }
type memberKeyBudget struct {
	window int64
	n      int
}
type memberDNSAPI struct {
	db       *gorm.DB
	external bool
	mu       sync.Mutex
	budgets  [1024]memberKeyBudget
}

func memberNoStore(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("Referrer-Policy", "no-referrer")
}
func keyErr(c *gin.Context, code int, s string) { c.AbortWithStatusJSON(code, gin.H{"error": s}) }
func idParam(s string) (uint, bool) {
	v, e := strconv.ParseUint(s, 10, 63)
	return uint(v), e == nil && v > 0 && strconv.FormatUint(v, 10) == s && uint64(uint(v)) == v
}
func readKeyBody(c *gin.Context, dst any, limit int64) bool {
	if c.ContentType() != "application/json" {
		keyErr(c, 415, "Expected application/json")
		return false
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		keyErr(c, 413, "Request too large")
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if e := dec.Decode(dst); e != nil || dec.Decode(&struct{}{}) != io.EOF {
		keyErr(c, 400, "Invalid JSON fields")
		return false
	}
	return true
}
func (h *memberDNSAPI) zones(tx *gorm.DB, uid uint, kind string, zoneID uint) ([]keyZone, error) {
	var zones []keyZone
	if kind == "registered" || kind == "" {
		q := tx.Model(&models.Domain{}).Select("id, full_domain, expires_at").Where("user_id=? AND status=? AND use_default_nameservers=?", uid, "active", true)
		if zoneID != 0 {
			q = q.Where("id=?", zoneID)
		}
		var rows []models.Domain
		if e := q.Order("id").Find(&rows).Error; e != nil {
			return nil, e
		}
		now := time.Now().UTC()
		for _, d := range rows {
			if now.Before(d.ExpiresAt) {
				zones = append(zones, keyZone{ID: d.ID, Name: d.FullDomain, Kind: "registered"})
			}
		}
	}
	if h.external && (kind == "external" || kind == "") {
		q := tx.Table("external_domains").Select("id, name").Where("user_id=? AND state=?", uid, "ready")
		if zoneID != 0 {
			q = q.Where("id=?", zoneID)
		}
		var rows []keyZone
		if e := q.Order("id").Scan(&rows).Error; e != nil {
			return nil, e
		}
		for _, z := range rows {
			z.Kind = "external"
			zones = append(zones, z)
		}
	}
	return zones, nil
}
func (h *memberDNSAPI) list(c *gin.Context) {
	memberNoStore(c)
	uid, ok := middleware.GetUserID(c)
	if !ok {
		keyErr(c, 401, "Sign in required")
		return
	}
	zones, e := h.zones(h.db, uid, "", 0)
	if e != nil {
		keyErr(c, 503, "Could not load available domains")
		return
	}
	var rows []memberDNSKey
	// Keep live keys visible even after many revocations; never select verifier.
	if e := h.db.Omit("verifier").Where("user_id=?", uid).Order("CASE WHEN revoked_at IS NULL AND expires_at > CURRENT_TIMESTAMP THEN 0 ELSE 1 END, id DESC").Limit(100).Find(&rows).Error; e != nil {
		keyErr(c, 503, "Could not load DNS keys")
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		out = append(out, keySummary(row))
	}
	if zones == nil {
		zones = []keyZone{}
	}
	c.JSON(200, gin.H{"keys": out, "zones": zones})
}

var errKeyLimit = errors.New("key limit")
var errKeyOwner = errors.New("domain unavailable")

func (h *memberDNSAPI) create(c *gin.Context) {
	memberNoStore(c)
	uid, ok := middleware.GetUserID(c)
	if !ok {
		keyErr(c, 401, "Sign in required")
		return
	}
	var req struct {
		Name        string   `json:"name"`
		ZoneKind    string   `json:"zone_kind"`
		ZoneID      uint     `json:"zone_id"`
		Scopes      []string `json:"scopes"`
		ExpiresDays int      `json:"expires_days"`
	}
	if !readKeyBody(c, &req, 4096) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	mask := memberScopes(req.Scopes)
	if req.Name == "" || utf8.RuneCountInString(req.Name) > 64 || strings.IndexFunc(req.Name, unicode.IsControl) >= 0 || req.ZoneID == 0 || (req.ZoneKind != "registered" && req.ZoneKind != "external") || mask == 0 || req.ExpiresDays < 1 || req.ExpiresDays > 365 {
		keyErr(c, 400, "Choose a domain, valid scopes and an expiry of 1–365 days")
		return
	}
	var pub [10]byte
	var secret [32]byte
	if _, e := rand.Read(pub[:]); e != nil {
		keyErr(c, 503, "Could not create key")
		return
	}
	if _, e := rand.Read(secret[:]); e != nil {
		keyErr(c, 503, "Could not create key")
		return
	}
	now := time.Now().UTC()
	id := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(pub[:]))
	token := "ldns_" + id + "." + base64.RawURLEncoding.EncodeToString(secret[:])
	digest := sha256.Sum256([]byte(token))
	k := memberDNSKey{UserID: uid, Name: req.Name, ZoneKind: req.ZoneKind, ZoneID: req.ZoneID, Scopes: mask, PublicID: id, Verifier: digest[:], LastFour: token[len(token)-4:], CreatedAt: now, ExpiresAt: now.Add(time.Duration(req.ExpiresDays) * 24 * time.Hour)}
	e := h.db.Transaction(func(tx *gorm.DB) error {
		var u models.User
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=? AND status=?", uid, "active").Take(&u).Error; e != nil {
			return e
		}
		zones, e := h.zones(tx, uid, req.ZoneKind, req.ZoneID)
		if e != nil {
			return e
		}
		if len(zones) != 1 {
			return errKeyOwner
		}
		k.ZoneName = zones[0].Name
		var n int64
		if e := tx.Model(&memberDNSKey{}).Where("user_id=? AND revoked_at IS NULL AND expires_at>?", uid, now).Count(&n).Error; e != nil {
			return e
		}
		if n >= 20 {
			return errKeyLimit
		}
		if e := tx.Model(&memberDNSKey{}).Where("user_id=? AND created_at>?", uid, now.Add(-24*time.Hour)).Count(&n).Error; e != nil {
			return e
		}
		if n >= 40 {
			return errKeyLimit
		}
		return tx.Create(&k).Error
	})
	switch {
	case errors.Is(e, errKeyLimit):
		keyErr(c, 429, "Key limit reached (20 active or 40 issued in 24 hours)")
	case errors.Is(e, errKeyOwner):
		keyErr(c, 404, "Eligible domain not found")
	case e != nil:
		keyErr(c, 503, "Could not create key")
	default:
		c.JSON(201, gin.H{"key": keySummary(k), "token": token})
	}
}
func (h *memberDNSAPI) revoke(c *gin.Context) {
	memberNoStore(c)
	uid, ok := middleware.GetUserID(c)
	if !ok {
		keyErr(c, 401, "Sign in required")
		return
	}
	id, ok := idParam(c.Param("keyId"))
	if !ok {
		keyErr(c, 404, "Key not found")
		return
	}
	r := h.db.Model(&memberDNSKey{}).Where("id=? AND user_id=? AND revoked_at IS NULL", id, uid).UpdateColumn("revoked_at", time.Now().UTC())
	if r.Error != nil {
		keyErr(c, 503, "Could not revoke key")
		return
	}
	if r.RowsAffected != 1 {
		keyErr(c, 404, "No active key with that ID")
		return
	}
	c.Status(204)
}

// Fixed-size budgets prevent an unbounded string-keyed limiter. Use the actual peer, not caller-provided forwarding headers.
func (h *memberDNSAPI) allowPeer(addr string, minute int64) bool {
	ip, _, e := net.SplitHostPort(addr)
	if e != nil {
		ip = addr
	}
	f := fnv.New32a()
	f.Write([]byte(ip))
	i := f.Sum32() % uint32(len(h.budgets))
	h.mu.Lock()
	defer h.mu.Unlock()
	b := &h.budgets[i]
	if b.window != minute {
		*b = memberKeyBudget{window: minute}
	}
	b.n++
	return b.n <= 900
}
func (h *memberDNSAPI) auth(kind string, scope int) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberNoStore(c)
		now := time.Now().UTC()
		minute := now.Unix() / 60
		if !h.allowPeer(c.Request.RemoteAddr, minute) {
			c.Header("Retry-After", "60")
			keyErr(c, 429, "Request limit reached")
			return
		}
		if c.Request.URL.RawQuery != "" {
			keyErr(c, 400, "Pass credentials in the Authorization header only; query parameters are not accepted")
			return
		}
		headers := c.Request.Header.Values("Authorization")
		if len(headers) != 1 || !strings.HasPrefix(headers[0], "Bearer ldns_") {
			keyErr(c, 401, "Invalid or expired personal DNS key")
			return
		}
		token := strings.TrimPrefix(headers[0], "Bearer ")
		id, sec, ok := strings.Cut(strings.TrimPrefix(token, "ldns_"), ".")
		if !ok || !publicKeyIDRE.MatchString(id) || len(sec) != 43 {
			keyErr(c, 401, "Invalid or expired personal DNS key")
			return
		}
		if raw, e := base64.RawURLEncoding.Strict().DecodeString(sec); e != nil || len(raw) != 32 {
			keyErr(c, 401, "Invalid or expired personal DNS key")
			return
		}
		var k memberDNSKey
		e := h.db.Where("public_id=?", id).Take(&k).Error
		digest := sha256.Sum256([]byte(token))
		if e != nil && !errors.Is(e, gorm.ErrRecordNotFound) {
			keyErr(c, 503, "Could not verify key")
			return
		}
		if subtle.ConstantTimeCompare(digest[:], k.Verifier) != 1 || k.RevokedAt != nil || !now.Before(k.ExpiresAt) {
			keyErr(c, 401, "Invalid or expired personal DNS key")
			return
		}
		did, idOK := idParam(c.Param("domainId"))
		if !idOK || did != k.ZoneID || kind != k.ZoneKind || k.Scopes&scope == 0 {
			keyErr(c, 403, "This key does not grant access to this zone or operation")
			return
		}
		if s := c.Param("recordId"); s != "" {
			if _, ok := idParam(s); !ok {
				keyErr(c, 400, "Invalid record ID")
				return
			}
		}
		var u models.User
		e = h.db.Select("id,status").Where("id=?", k.UserID).Take(&u).Error
		if errors.Is(e, gorm.ErrRecordNotFound) || e == nil && u.Status != "active" {
			keyErr(c, 403, "Account is not active")
			return
		}
		if e != nil {
			keyErr(c, 503, "Could not verify account")
			return
		}
		zones, e := h.zones(h.db, k.UserID, kind, did)
		if e != nil {
			keyErr(c, 503, "Could not verify zone")
			return
		}
		if len(zones) != 1 || zones[0].Name != k.ZoneName {
			keyErr(c, 403, "Domain is no longer available to this key")
			return
		}
		// The conditional database write shares the allowance across server instances, and rechecks revocation.
		r := h.db.Model(&memberDNSKey{}).Where("id=? AND revoked_at IS NULL AND expires_at>? AND (rate_window<>? OR rate_count<?)", k.ID, now, minute, memberKeyPerMinute).UpdateColumns(map[string]any{"rate_window": minute, "rate_count": gorm.Expr("CASE WHEN rate_window=? THEN rate_count+1 ELSE 1 END", minute), "last_used_at": now})
		if r.Error != nil {
			keyErr(c, 503, "Could not verify request budget")
			return
		}
		if r.RowsAffected != 1 {
			c.Header("Retry-After", "60")
			keyErr(c, 429, "Key no longer usable or minute limit reached")
			return
		}
		c.Set("user_id", k.UserID)
		c.Set("is_admin", false)
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
		c.Next()
	}
}

// Core zone behavior stays in DNSHandler or ExternalDomainHandler, including ownership and actual provider operations.
func RegisterMemberDNSKeyRoutes(api, protected *gin.RouterGroup, db *gorm.DB, dns *DNSHandler, ext *MemberDNSRecordRoutes) {
	h := &memberDNSAPI{db: db, external: ext != nil}
	protected.GET("/user/dns-keys", h.list)
	protected.POST("/user/dns-keys", h.create)
	protected.DELETE("/user/dns-keys/:keyId", h.revoke)
	g := api.Group("/member/v1/domains/:domainId/records")
	g.GET("", h.auth("registered", keyRead), dns.ListRecords)
	g.GET("/:recordId", h.auth("registered", keyRead), dns.GetRecord)
	g.POST("", h.auth("registered", keyCreate), h.nativeWrite(keyCreate), dns.CreateRecord)
	g.PUT("/:recordId", h.auth("registered", keyUpdate), h.nativeWrite(keyUpdate), dns.UpdateRecord)
	g.DELETE("/:recordId", h.auth("registered", keyDelete), h.nativeWrite(keyDelete), dns.DeleteRecord)
	if ext != nil {
		g = api.Group("/member/v1/external-domains/:domainId/records")
		g.GET("", h.auth("external", keyRead), ext.List)
		g.POST("", h.auth("external", keyCreate), ext.Create)
		g.PUT("", h.auth("external", keyUpdate), ext.Update)
		g.DELETE("", h.auth("external", keyDelete), ext.Delete)
	}
}

func safeRegisteredType(t string) bool {
	switch t {
	case "A", "AAAA", "CNAME", "MX", "TXT":
		return true
	}
	return false
}
func keyRecordName(name, zone string) bool {
	if name == "@" {
		return true
	}
	if name == "" || len(name)+1+len(zone) > 253 {
		return false
	}
	for i, part := range strings.Split(name, ".") {
		if part == "*" && i == 0 {
			continue
		}
		if len(part) < 1 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, b := range part {
			if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_') {
				return false
			}
		}
	}
	return true
}

// Supported member records have a bounded, relative owner name; updates change a value, not the RRset identity.
// No way to turn an update grant into a deletion by toggling is_active or moving the RRset.
func (h *memberDNSAPI) nativeWrite(scope int) gin.HandlerFunc {
	return func(c *gin.Context) {
		did, _ := idParam(c.Param("domainId"))
		var d models.Domain
		uid, _ := middleware.GetUserID(c)
		if e := h.db.Select("id,full_domain").Where("id=? AND user_id=? AND status=? AND use_default_nameservers=? AND expires_at>?", did, uid, "active", true, time.Now().UTC()).Take(&d).Error; e != nil {
			keyErr(c, 404, "Managed zone not found")
			return
		}
		var rec models.DNSRecord
		if scope != keyCreate {
			rid, _ := idParam(c.Param("recordId"))
			if e := h.db.Where("domain_id=? AND id=?", did, rid).Take(&rec).Error; e != nil {
				keyErr(c, 404, "Record not found")
				return
			}
			if !safeRegisteredType(rec.Type) || !keyRecordName(rec.Name, d.FullDomain) {
				keyErr(c, 422, "This record must be managed in the dashboard")
				return
			}
		}
		if scope == keyDelete {
			c.Next()
			return
		}
		var incoming struct {
			Name     *string `json:"name,omitempty"`
			Type     *string `json:"type,omitempty"`
			Content  *string `json:"content,omitempty"`
			TTL      *int    `json:"ttl,omitempty"`
			Priority *int    `json:"priority,omitempty"`
		}
		if !readKeyBody(c, &incoming, 8192) {
			return
		}
		if scope == keyCreate {
			if incoming.Name == nil || incoming.Type == nil || incoming.Content == nil || !keyRecordName(*incoming.Name, d.FullDomain) || !safeRegisteredType(*incoming.Type) {
				keyErr(c, 422, "Expected a relative owner, content and an A, AAAA, CNAME, MX or TXT record")
				return
			}
			rec.Type = *incoming.Type
			if incoming.TTL == nil {
				ttl := 3600
				incoming.TTL = &ttl
			}
		} else if incoming.Name != nil || incoming.Type != nil || (incoming.Content == nil && incoming.Priority == nil && incoming.TTL == nil) {
			keyErr(c, 422, "Update content, TTL or MX priority; record name/type cannot be changed")
			return
		}
		if incoming.TTL != nil && (*incoming.TTL < 60 || *incoming.TTL > 86400) || incoming.Priority != nil && (rec.Type != "MX" || *incoming.Priority < 0 || *incoming.Priority > 65535) {
			keyErr(c, 422, "Invalid TTL or MX priority")
			return
		}
		if incoming.Content != nil {
			v := *incoming.Content
			if v == "" || len(v) > 2048 || strings.IndexFunc(v, unicode.IsControl) >= 0 || validateDNSRecord(rec.Type, v) != nil {
				keyErr(c, 422, "Invalid record value")
				return
			}
		}
		b, _ := json.Marshal(incoming)
		c.Request.Body = io.NopCloser(bytes.NewReader(b))
		c.Request.ContentLength = int64(len(b))
		c.Next()
	}
}
