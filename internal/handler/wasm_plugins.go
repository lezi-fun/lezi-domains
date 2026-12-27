// V2 uses separate endpoints and tables; a v1 JSON upload can never execute
// code. These handlers do not render guest HTML, accept a command or a URL, or
// issue an external provider request. In particular preview is never apply.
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
	case errors.Is(err, wasmstore.ErrConflict):
		c.JSON(409, gin.H{"error": wasmstore.ErrConflict.Error()})
	case errors.Is(err, wasmstore.ErrKey):
		c.JSON(400, gin.H{"error": wasmstore.ErrKey.Error()})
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
	var domain string
	if !wasmBody(c, map[string]any{"domain": &domain}) {
		return
	}
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	var ns []string
	err := h.tx(c, func(tx *gorm.DB) error {
		var err error
		ns, err = wasmstore.Resolve(tx.Statement.Context, tx, h.cfg, c.Param("id"), "admin", 0, domain, test)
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
		err := tx.Select("id", "full_domain").Where("user_id = ? AND id = ? AND status = ?", uid, n, "active").Take(&d).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return wasmstore.ErrMissing
		}
		if err != nil {
			return err
		}
		ns, err = wasmstore.Resolve(tx.Statement.Context, tx, h.cfg, c.Param("id"), "user", uid, d.FullDomain, false)
		return err
	})
	if err != nil {
		wasmResult(c, err)
		return
	}
	c.JSON(200, gin.H{"domain": d.FullDomain, "nameservers": ns})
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
}
