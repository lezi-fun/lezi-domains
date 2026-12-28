package handler

import (
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
	"opendomain/plugins"
)

// A JSON symbol/reset or actual PNG bytes, not arbitrary image URLs or SVG.
func readPluginIcon(c *gin.Context) (plugins.DisplayIcon, bool) {
	var empty plugins.DisplayIcon
	media, _, _ := mime.ParseMediaType(c.ContentType())
	var icon plugins.DisplayIcon
	var err error
	switch media {
	case "application/json":
		var s *string
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
		if !wasmBody(c, map[string]any{"icon": &s}) {
			return empty, false
		}
		if s == nil {
			err = plugins.ErrSettings
		} else {
			icon, err = plugins.SymbolIcon(*s)
		}
	case "image/png":
		r := http.MaxBytesReader(c.Writer, c.Request.Body, plugins.MaxIconInput)
		b, e := io.ReadAll(r)
		if e != nil {
			var limit *http.MaxBytesError
			if errors.As(e, &limit) {
				c.JSON(413, gin.H{"error": "PNG 图标不能超过 64 KiB"})
			} else {
				c.JSON(400, gin.H{"error": "无法读取 PNG 图标"})
			}
			return empty, false
		}
		icon, err = plugins.RasterIcon(b)
	default:
		c.JSON(415, gin.H{"error": "请选择内置图标或 PNG 图片"})
		return empty, false
	}
	if err != nil {
		c.JSON(400, gin.H{"error": "图标无效，请选择预设或不超过 256 × 256 像素的 PNG"})
		return empty, false
	}
	return icon, true
}
