package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"opendomain/internal/models"
)

func TestPublicSearchPublicationBoundary(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&models.Page{}, &models.Announcement{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []models.Page{{ID: 1, Slug: "docs", Title: "Public", Content: "private-body-not-in-index", Category: "docs", IsPublished: true}, {ID: 2, Slug: "draft-page", Title: "Draft", Content: "draft-body", Category: "docs"}} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&models.Page{}).Where("id = ?", 2).UpdateColumn("is_published", false).Error; err != nil {
		t.Fatal(err)
	}
	for _, a := range []models.Announcement{{ID: 1, Title: "public-news", Content: "article-body-not-in-index", IsPublished: true}, {ID: 2, Title: "draft-news", Content: "private-draft-body"}} {
		if err := db.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}
	p, a := NewPageHandler(db, testConfig()), NewAnnouncementHandler(db, testConfig())
	r := gin.New()
	r.GET("/index", p.ListSearchEntries)
	r.GET("/news/:id", a.GetPublicAnnouncement)
	r.GET("/editor/:id", a.GetAnnouncement)
	get := func(path string, code int) string {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != code {
			t.Fatalf("%s: status %d", path, w.Code)
		}
		return w.Body.String()
	}
	index := get("/index", 200)
	var entries struct {
		Entries []searchEntry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(index), &entries); err != nil || len(entries.Entries) != 2 {
		t.Fatalf("unexpected public index: %s", index)
	}
	for _, v := range []string{"draft", "body", "author", "token", "domain_id"} {
		if strings.Contains(index, v) {
			t.Fatalf("index includes field/content %q", v)
		}
	}
	for _, path := range []string{"/news/2", "/news/2?preview=1", "/news/bad"} {
		if strings.Contains(get(path, 404), "private-draft-body") {
			t.Fatal("draft disclosure")
		}
	}
	if !strings.Contains(get("/editor/2", 200), "private-draft-body") {
		t.Fatal("editor can no longer read draft")
	}
	get("/news/1?preview=1", 200)
	var article models.Announcement
	if err := db.First(&article, 1).Error; err != nil || article.Views != 0 {
		t.Fatalf("preview counted as a view: %v %d", err, article.Views)
	}
	get("/news/1", 200)
	if err := db.First(&article, 1).Error; err != nil || article.Views != 1 {
		t.Fatalf("real view was not counted: %v %d", err, article.Views)
	}
}
