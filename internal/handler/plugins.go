package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/plugins"
)

type PluginHandler struct {
	db  *gorm.DB
	cfg *config.Config
}

// DNS changes may read the assigned NS, update a remote parent and clean
// up a local child in one request. Keep the default 10s write timeout for
// unrelated routes, and allow a bounded window on provider calls only.
func providerDeadline(c *gin.Context) context.CancelFunc {
	deadline := time.Now().Add(50 * time.Second)
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(deadline.Add(5 * time.Second))
	ctx, cancel := context.WithDeadline(c.Request.Context(), deadline)
	c.Request = c.Request.WithContext(ctx)
	return cancel
}

// RegisterPluginRoutes must only be mounted on the authenticated admin group.
func RegisterPluginRoutes(admin *gin.RouterGroup, db *gorm.DB, cfg *config.Config) {
	h := PluginHandler{db, cfg}
	g := admin.Group("/plugins")
	g.Use(func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		limit := int64(plugins.MaxSettingsSize + 4096)
		if c.Request.Method == http.MethodPost && c.FullPath() == g.BasePath() {
			limit = plugins.MaxManifestSize + 4096
		} else if c.Request.Method == http.MethodPut && strings.HasSuffix(c.FullPath(), "/icon") {
			limit = plugins.MaxIconInput + 4096
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	})
	g.GET("", h.list)
	g.POST("", h.upload)
	g.PUT("/:id/icon", func(c *gin.Context) {
		icon, ok := readPluginIcon(c)
		if !ok {
			return
		}
		if err := plugins.SetIcon(h.db.WithContext(c.Request.Context()), c.Param("id"), icon); err != nil {
			pluginResult(c, err)
			return
		}
		c.JSON(200, gin.H{"id": c.Param("id"), "icon_override": icon.Value()})
	})
	g.PUT("/:id/config", h.configure)
	g.DELETE("/:id/config", h.restore)
	g.PUT("/:id/enabled", h.toggle)
	g.PUT("/:id/users", func(c *gin.Context) {
		var request struct {
			Enabled *bool `json:"enabled"`
		}
		if !pluginBody(c, &request) {
			return
		}
		if request.Enabled == nil {
			pluginResult(c, plugins.ErrSettings)
			return
		}
		pluginResult(c, plugins.AllowUsers(db.WithContext(c.Request.Context()), cfg, c.Param("id"), *request.Enabled))
	})
	g.DELETE("/:id", h.uninstall)
}

func pluginResult(c *gin.Context, err error) {
	switch err {
	case nil:
		c.Status(http.StatusNoContent)
	case plugins.ErrMissing:
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case plugins.ErrPinned, plugins.ErrInUse, plugins.ErrDuplicate, plugins.ErrBuiltin, plugins.ErrRestore:
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case plugins.ErrDNSUnavailable:
		c.JSON(http.StatusBadGateway, gin.H{"error": "无法连接 DNS 服务，请核对插件设置和区域权限"})
	case plugins.ErrDisabled:
		c.JSON(http.StatusBadRequest, gin.H{"error": "请先完成插件配置并检查密钥"})
	case plugins.ErrSettings, plugins.ErrNS, plugins.ErrEncryption, plugins.ErrKey, plugins.ErrEndpoint, plugins.ErrPartnerID, plugins.ErrSuffix:
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "插件操作失败，请检查数据库迁移和服务配置"})
	}
}

func (h PluginHandler) list(c *gin.Context) {
	db := h.db.WithContext(c.Request.Context())
	list, err := plugins.All(db, h.cfg)
	if err != nil {
		pluginResult(c, err)
		return
	}
	var roots []models.RootDomain
	if err := db.Select("provider", "dns_plugin_id", "parent_plugin_id", "domain").Where("provider <> ? OR dns_plugin_id <> ? OR parent_plugin_id <> ?", "local", "", "").Order("domain").Find(&roots).Error; err != nil {
		pluginResult(c, err)
		return
	}
	byID := map[string][]string{}
	for _, rd := range roots {
		if rd.ParentPluginID != "" {
			byID[rd.ParentPluginID] = append(byID[rd.ParentPluginID], rd.Domain)
		}
		if rd.DNSPluginID != "" {
			byID[rd.DNSPluginID] = append(byID[rd.DNSPluginID], rd.Domain)
		}
		byID[rd.Provider] = append(byID[rd.Provider], rd.Domain)
	}
	for i := range list {
		p := &list[i]
		// Never echo URL credentials or query parameters from legacy environment overrides.
		if u, err := url.Parse(p.BaseURL); err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			p.BaseURL = ""
		}
		p.Roots = append(p.Roots, byID[p.Manifest.ID]...)
	}
	c.JSON(http.StatusOK, gin.H{"plugins": list, "max_manifest_bytes": plugins.MaxManifestSize, "examples": plugins.Examples(), "callback_base": strings.TrimRight(h.cfg.FrontendURL, "/") + "/api/auth/plugins/", "can_encrypt": plugins.CanEncrypt(h.cfg)})
}

func (h PluginHandler) upload(c *gin.Context) {
	// Stream a single small JSON part. No archives, temp files or execution.
	reader, err := c.Request.MultipartReader()
	if err != nil {
		c.JSON(400, gin.H{"error": "请上传 JSON 插件文件"})
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || !strings.EqualFold(filepath.Ext(part.FileName()), ".json") {
		c.JSON(400, gin.H{"error": "请选择 .json 插件文件"})
		return
	}
	data, err := io.ReadAll(io.LimitReader(part, plugins.MaxManifestSize+1))
	if err != nil || len(data) > plugins.MaxManifestSize {
		c.JSON(413, gin.H{"error": "清单不能超过 64 KiB"})
		return
	}
	if _, err := reader.NextPart(); !errors.Is(err, io.EOF) {
		c.JSON(400, gin.H{"error": "请一次上传一个插件文件"})
		return
	}
	m, err := plugins.Parse(data)
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err := plugins.Install(h.db.WithContext(c.Request.Context()), m); err != nil {
		pluginResult(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": m.ID})
}

func (h PluginHandler) configure(c *gin.Context) {
	var s plugins.Settings
	if !pluginBody(c, &s) {
		return
	}
	pluginResult(c, plugins.Configure(h.db.WithContext(c.Request.Context()), h.cfg, c.Param("id"), s))
}
func (h PluginHandler) restore(c *gin.Context) {
	pluginResult(c, plugins.Restore(h.db.WithContext(c.Request.Context()), h.cfg, c.Param("id")))
}
func (h PluginHandler) toggle(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if c.ShouldBindJSON(&req) != nil || req.Enabled == nil {
		c.JSON(400, gin.H{"error": "请指定启停状态"})
		return
	}
	pluginResult(c, plugins.SetEnabled(h.db.WithContext(c.Request.Context()), h.cfg, c.Param("id"), *req.Enabled))
}
func (h PluginHandler) uninstall(c *gin.Context) {
	pluginResult(c, plugins.Uninstall(h.db.WithContext(c.Request.Context()), c.Param("id")))
}

func allowNewOrder(c *gin.Context, db *gorm.DB, cfg *config.Config, rd *models.RootDomain) bool {
	if rd == nil || !rd.IsActive {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Root domain is not active"})
		return false
	}
	if plugins.External(rd) {
		p, err := plugins.Get(db, cfg, rd.Provider)
		if err != nil || p.Kind != plugins.Registrar || !p.Enabled {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": plugins.ErrDisabled.Error()})
			return false
		}
	}
	return true
}

func precheckPlugin(c *gin.Context, db *gorm.DB, cfg *config.Config, rd *models.RootDomain, label string) bool {
	if !plugins.External(rd) {
		return true
	}
	_, err := plugins.Check(c.Request.Context(), db, cfg, rd, label, true)
	if err == nil {
		return true
	}
	status := http.StatusBadGateway
	switch err {
	case plugins.ErrTaken:
		status = http.StatusConflict
	case plugins.ErrDisabled:
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, gin.H{"error": err.Error()})
	return false
}
