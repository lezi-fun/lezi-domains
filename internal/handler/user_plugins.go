package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"opendomain/internal/config"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
	"opendomain/plugins"
)

func pluginBody(c *gin.Context, v any) bool {
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		c.JSON(400, gin.H{"error": "请检查插件参数和配置格式"})
		return false
	}
	return true
}

func RegisterUserPluginRoutes(user *gin.RouterGroup, db *gorm.DB, cfg *config.Config) {
	group := user.Group("/plugins")
	route := func(action func(*gin.Context, *gorm.DB, uint)) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Header("Cache-Control", "no-store")
			uid, ok := middleware.GetUserID(c)
			if !ok || uid == 0 {
				c.AbortWithStatus(401)
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, plugins.MaxManifestSize)
			action(c, db.WithContext(c.Request.Context()), uid)
		}
	}
	group.GET("", route(func(c *gin.Context, tx *gorm.DB, user uint) {
		list, err := plugins.PersonalList(tx, cfg, user)
		if err != nil {
			pluginResult(c, err)
			return
		}
		c.JSON(200, gin.H{"plugins": list, "can_encrypt": plugins.CanEncrypt(cfg)})
	}))
	group.PUT("/:id/config", route(func(c *gin.Context, tx *gorm.DB, user uint) {
		var s plugins.Settings
		if pluginBody(c, &s) {
			pluginResult(c, plugins.SavePersonal(tx, cfg, user, c.Param("id"), s))
		}
	}))
	group.DELETE("/:id/config", route(func(c *gin.Context, tx *gorm.DB, user uint) {
		pluginResult(c, tx.Where("user_id = ? AND plugin_id = ?", user, c.Param("id")).Delete(&plugins.UserConfig{}).Error)
	}))
	group.GET("/:id/domains/:domain/nameservers", route(func(c *gin.Context, tx *gorm.DB, user uint) {
		var d models.Domain
		if tx.Where("user_id = ? AND id = ? AND status = ?", user, c.Param("domain"), "active").Take(&d).Error != nil {
			c.JSON(404, gin.H{"error": "未找到可用域名"})
			return
		}
		defer providerDeadline(c)()
		ns, err := plugins.PersonalNS(tx.WithContext(c.Request.Context()), cfg, user, c.Param("id"), d.FullDomain)
		if err != nil {
			pluginResult(c, err)
			return
		}
		c.JSON(200, gin.H{"domain": d.FullDomain, "nameservers": ns})
	}))
}
