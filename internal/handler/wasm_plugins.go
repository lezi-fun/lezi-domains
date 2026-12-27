// V2 uses separate endpoints and tables; a v1 JSON upload can never execute
// code. Guest host capabilities require exact scope grants; no raw credential,
// HTML, command or arbitrary provider action is accepted. Preview is not apply.
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

func wasmResult(c *gin.Context, err error) {
	switch {
	case err == nil:
		c.Status(http.StatusNoContent)
	case errors.Is(err, wasmstore.ErrMissing):
		c.JSON(404, gin.H{"error": wasmstore.ErrMissing.Error()})
	case errors.Is(err, wasmstore.ErrDenied):
		c.JSON(403, gin.H{"error": wasmstore.ErrDenied.Error()})
	case errors.Is(err, wasmstore.ErrConflict):
		c.JSON(409, gin.H{"error": wasmstore.ErrConflict.Error()})
	case errors.Is(err, wasmstore.ErrKey):
		c.JSON(400, gin.H{"error": wasmstore.ErrKey.Error()})
	case errors.Is(err, wasmstore.ErrTask):
		c.JSON(422, gin.H{"error": wasmstore.ErrTask.Error()})
	case errors.Is(err, wasmstore.ErrGuest):
		c.JSON(422, gin.H{"error": wasmstore.ErrGuest.Error()})
	case errors.Is(err, wasmstore.ErrInvalid):
		c.JSON(400, gin.H{"error": wasmstore.ErrInvalid.Error()})
	case errors.Is(err, wasmstore.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		c.Header("Retry-After", "2")
		c.JSON(503, gin.H{"error": "插件工作区正忙，请稍后重试"})
	default:
		c.JSON(500, gin.H{"error": "插件操作未完成，请检查服务或数据库迁移"})
	}
}
func wasmLimited(c *gin.Context, f func()) {
	release, err := wasmstore.Acquire()
	if err != nil {
		wasmResult(c, err)
		return
	}
	defer release()
	f()
}

type wasmEndpoints struct {
	db  *gorm.DB
	cfg *config.Config
}

func (h wasmEndpoints) tx(c *gin.Context, f func(*gorm.DB) error) error {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	return h.db.WithContext(ctx).Transaction(f)
}
func (h wasmEndpoints) list(c *gin.Context, uid uint, admin bool) {
	list, err := wasmstore.List(h.db.WithContext(c.Request.Context()), uid, admin, plugins.CanEncrypt(h.cfg))
	if err != nil {
		wasmResult(c, err)
		return
	}
	c.JSON(200, gin.H{"plugins": list, "can_encrypt": plugins.CanEncrypt(h.cfg)})
}

// Validate the outer request shape without accepting duplicate/unknown/case-
// folded fields. The runtime validates the complete inner config on every use.
func wasmBody(c *gin.Context, fields map[string]any) bool {
	t, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if t != "application/json" {
		c.JSON(415, gin.H{"error": "需要 JSON 请求"})
		return false
	}
	r := http.MaxBytesReader(c.Writer, c.Request.Body, wasmplugin.MaxConfigSize+1024)
	dec := json.NewDecoder(r)
	ok := func() bool {
		if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
			return false
		}
		for dec.More() {
			key, err := dec.Token()
			s, _ := key.(string)
			dst, known := fields[s]
			if err != nil || !known {
				return false
			}
			delete(fields, s)
			var raw json.RawMessage
			if dec.Decode(&raw) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, dst) != nil {
				return false
			}
		}
		tok, err := dec.Token()
		return err == nil && tok == json.Delim('}') && dec.Decode(new(any)) == io.EOF
	}()
	if !ok {
		wasmResult(c, wasmstore.ErrInvalid)
	}
	return ok
}
func (h wasmEndpoints) upload(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, wasmplugin.MaxPackageSize+(64<<10))
	rd, err := c.Request.MultipartReader()
	if err != nil {
		wasmResult(c, wasmstore.ErrInvalid)
		return
	}
	part, err := rd.NextPart()
	if err != nil || part.FormName() != "file" || !strings.EqualFold(filepath.Ext(part.FileName()), ".ldplugin") {
		wasmResult(c, wasmstore.ErrInvalid)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(part, wasmplugin.MaxPackageSize+1))
	if err != nil || len(raw) > wasmplugin.MaxPackageSize {
		c.JSON(413, gin.H{"error": "插件包不能超过 4 MiB"})
		return
	}
	if _, err := rd.NextPart(); err != io.EOF {
		wasmResult(c, wasmstore.ErrInvalid)
		return
	}
	id, digest, err := wasmstore.Install(h.db.WithContext(c.Request.Context()), raw)
	if err != nil {
		wasmResult(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id, "digest": digest})
}
func (h wasmEndpoints) save(c *gin.Context, scope string, uid uint) {
	var config json.RawMessage
	if !wasmBody(c, map[string]any{"config": &config}) {
		return
	}
	wasmResult(c, h.tx(c, func(tx *gorm.DB) error { return wasmstore.SaveConfig(tx, h.cfg, c.Param("id"), scope, uid, config) }))
}
func (h wasmEndpoints) adminResolve(c *gin.Context, test bool) {
	actor, ok := middleware.GetUserID(c)
	if !ok || actor == 0 {
		c.AbortWithStatus(401)
		return
	}
	var domain string
	if !wasmBody(c, map[string]any{"domain": &domain}) {
		return
	}
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	var ns []string
	err := h.tx(c, func(tx *gorm.DB) error {
		var err error
		ns, err = wasmstore.ResolveBound(tx.Statement.Context, tx, h.cfg, c.Param("id"), "admin", actor, domain, test, nil)
		return err
	})
	if err != nil {
		wasmResult(c, err)
		return
	}
	c.JSON(200, gin.H{"domain": domain, "nameservers": ns})
}
func (h wasmEndpoints) userResolve(c *gin.Context, uid uint) {
	if scope, ok := c.GetQuery("scope"); ok && scope != "user" {
		wasmResult(c, wasmstore.ErrInvalid)
		return
	}
	n, err := strconv.ParseUint(c.Param("domain"), 10, 64)
	if err != nil || n == 0 {
		wasmResult(c, wasmstore.ErrMissing)
		return
	}
	var d models.Domain
	var ns []string
	err = h.tx(c, func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id", "full_domain").Where("user_id = ? AND id = ? AND status = ?", uid, n, "active").Take(&d).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return wasmstore.ErrMissing
		}
		if err != nil {
			return err
		}
		ns, err = wasmstore.ResolveBound(tx.Statement.Context, tx, h.cfg, c.Param("id"), "user", uid, d.FullDomain, false, &wasmstore.ZoneContext{Domain: d.FullDomain, Kind: "registered", Status: "active"})
		return err
	})
	if err != nil {
		wasmResult(c, err)
		return
	}
	c.JSON(200, gin.H{"domain": d.FullDomain, "nameservers": ns})
}

func (h wasmEndpoints) grant(c *gin.Context) {
	var hash, scope string
	var approve *bool
	if !wasmBody(c, map[string]any{"digest": &hash, "scope": &scope, "approved": &approve}) {
		return
	}
	if approve == nil || len(hash) != 64 {
		wasmResult(c, wasmstore.ErrInvalid)
		return
	}
	wasmResult(c, h.tx(c, func(tx *gorm.DB) error {
		return wasmstore.SetHostGrant(tx, c.Param("id"), hash, scope, *approve)
	}))
}
func (h wasmEndpoints) consent(c *gin.Context, uid uint) {
	var hash string
	var consent *bool
	if !wasmBody(c, map[string]any{"digest": &hash, "consented": &consent}) {
		return
	}
	if len(hash) != 64 || consent == nil {
		wasmResult(c, wasmstore.ErrInvalid)
		return
	}
	wasmResult(c, h.tx(c, func(tx *gorm.DB) error {
		return wasmstore.SetHostConsent(tx, c.Param("id"), hash, uid, *consent)
	}))
}
func ownedWasmZone(tx *gorm.DB, uid uint, kind string, id uint) (*wasmstore.ZoneContext, error) {
	if kind == "" && id == 0 {
		return nil, nil
	}
	if id == 0 || uid == 0 {
		return nil, wasmstore.ErrInvalid
	}
	lock := clause.Locking{Strength: "SHARE"}
	var name string
	var err error
	switch kind {
	case "registered":
		var d models.Domain
		err = tx.Clauses(lock).Select("id", "full_domain").Where("id = ? AND user_id = ? AND status = ?", id, uid, "active").Take(&d).Error
		name = d.FullDomain
	case "external":
		var d models.ExternalDomain
		err = tx.Clauses(lock).Select("id", "name").Where("id = ? AND user_id = ? AND state = ?", id, uid, "ready").Take(&d).Error
		name = d.Name
	default:
		return nil, wasmstore.ErrInvalid
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, wasmstore.ErrMissing
	}
	if err != nil {
		return nil, err
	}
	// Only these three non-credential fields are passed; guests cannot select
	// a different row or retrieve records, tokens, provider URLs or the owner.
	return &wasmstore.ZoneContext{Domain: name, Kind: kind, Status: "active"}, nil
}
func (h wasmEndpoints) run(c *gin.Context, scope string, uid uint) {
	var hash, kind string
	var id *uint
	if !wasmBody(c, map[string]any{"digest": &hash, "domain_kind": &kind, "domain_id": &id}) {
		return
	}
	if len(hash) != 64 || (id == nil) != (kind == "") || (id != nil && *id == 0) {
		wasmResult(c, wasmstore.ErrInvalid)
		return
	}
	var n uint
	if id != nil {
		n = *id
	}
	var message string
	err := h.tx(c, func(tx *gorm.DB) error {
		zone, err := ownedWasmZone(tx, uid, kind, n)
		if err != nil {
			return err
		}
		message, err = wasmstore.Run(tx.Statement.Context, tx, h.cfg, c.Param("id"), hash, scope, uid, zone)
		return err
	})
	if err != nil {
		wasmResult(c, err)
		return
	}
	c.JSON(200, gin.H{"message": message})
}

func wasmNoStore(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() }

// These endpoints must be mounted below the same authenticated admin/user
// groups as native plugin settings. No executable is ever returned to a client.
func RegisterAdminWasmRoutes(admin *gin.RouterGroup, db *gorm.DB, cfg *config.Config) {
	h := wasmEndpoints{db, cfg}
	g := admin.Group("/wasm-plugins", wasmNoStore)
	g.GET("", func(c *gin.Context) { h.list(c, 0, true) })
	g.POST("", func(c *gin.Context) { wasmLimited(c, func() { h.upload(c) }) })
	g.PUT("/:id/config", func(c *gin.Context) { wasmLimited(c, func() { h.save(c, "admin", 0) }) })
	g.PUT("/:id/state", func(c *gin.Context) {
		wasmLimited(c, func() {
			var enabled, personal *bool
			if !wasmBody(c, map[string]any{"enabled": &enabled, "user_enabled": &personal}) {
				return
			}
			wasmResult(c, h.tx(c, func(tx *gorm.DB) error { return wasmstore.SetState(tx, cfg, c.Param("id"), enabled, personal) }))
		})
	})
	g.POST("/:id/test", func(c *gin.Context) { wasmLimited(c, func() { h.adminResolve(c, true) }) })
	g.POST("/:id/resolve", func(c *gin.Context) { wasmLimited(c, func() { h.adminResolve(c, false) }) })
	g.PUT("/:id/host-grants", func(c *gin.Context) { wasmLimited(c, func() { h.grant(c) }) })
	g.POST("/:id/run", func(c *gin.Context) {
		wasmLimited(c, func() {
			uid, ok := middleware.GetUserID(c)
			if !ok || uid == 0 {
				c.AbortWithStatus(401)
				return
			}
			h.run(c, "admin", uid)
		})
	})
	g.DELETE("/:id", func(c *gin.Context) {
		wasmResult(c, h.tx(c, func(tx *gorm.DB) error { return wasmstore.Uninstall(tx, c.Param("id")) }))
	})
}
func RegisterUserWasmRoutes(user *gin.RouterGroup, db *gorm.DB, cfg *config.Config) {
	h := wasmEndpoints{db, cfg}
	g := user.Group("/wasm-plugins", wasmNoStore)
	withUser := func(f func(*gin.Context, uint), limit bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			uid, ok := middleware.GetUserID(c)
			if !ok || uid == 0 {
				c.AbortWithStatus(401)
				return
			}
			if limit {
				wasmLimited(c, func() { f(c, uid) })
			} else {
				f(c, uid)
			}
		}
	}
	g.GET("", withUser(func(c *gin.Context, uid uint) { h.list(c, uid, false) }, false))
	g.PUT("/:id/config", withUser(func(c *gin.Context, uid uint) { h.save(c, "user", uid) }, true))
	g.DELETE("/:id/config", withUser(func(c *gin.Context, uid uint) {
		wasmResult(c, h.tx(c, func(tx *gorm.DB) error { return wasmstore.RemovePersonal(tx, c.Param("id"), uid) }))
	}, false))
	g.GET("/:id/domains/:domain/nameservers", withUser(h.userResolve, true))
	g.PUT("/:id/host-consent", withUser(h.consent, true))
	g.POST("/:id/run", withUser(func(c *gin.Context, uid uint) { h.run(c, "user", uid) }, true))
}
