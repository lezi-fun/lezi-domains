package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"opendomain/internal/models"
)

type searchEntry struct {
	Kind      string    `json:"kind"`
	Key       string    `json:"key"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListSearchEntries is deliberately not a list of *domains*. Only editor-
// published CMS paths and dates go into public crawlers, never owner records,
// article bodies, WHOIS results, or runtime configuration. Bound each class.
func (h *PageHandler) ListSearchEntries(c *gin.Context) {
	type page struct {
		Slug      string
		UpdatedAt time.Time
	}
	type announcement struct {
		ID        uint
		UpdatedAt time.Time
	}
	var pages []page
	var announcements []announcement
	db := h.DB.WithContext(c.Request.Context())
	if db.Model(&models.Page{}).Select("slug, updated_at").Where("is_published = ?", true).
		Order("updated_at DESC, id DESC").Limit(5000).Find(&pages).Error != nil ||
		db.Model(&models.Announcement{}).Select("id, updated_at").Where("is_published = ?", true).
			Order("updated_at DESC, id DESC").Limit(5000).Find(&announcements).Error != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Public index unavailable"})
		return
	}
	entries := make([]searchEntry, 0, len(pages)+len(announcements))
	for _, p := range pages {
		entries = append(entries, searchEntry{"pages", p.Slug, p.UpdatedAt})
	}
	for _, a := range announcements {
		entries = append(entries, searchEntry{"announcements", strconv.FormatUint(uint64(a.ID), 10), a.UpdatedAt})
	}
	c.JSON(http.StatusOK, gin.H{"entries": entries})
}
