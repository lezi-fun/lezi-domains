package handler

import (
	"context"
	"github.com/gin-gonic/gin"
	"net"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"opendomain/internal/models"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckoutNameserversBrowser(t *testing.T) {
	if os.Getenv("FEOK_CHECKOUT_BROWSER_E2E") != "1" {
		t.Skip("local production Next and Chromium required")
	}
	next, err := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
	if err != nil || next.Scheme != "http" || !net.ParseIP(next.Hostname()).IsLoopback() {
		t.Fatal("loopback required")
	}
	db, cfg, u, rd, _ := checkoutTestSetup(t)
	router := gin.New()
	router.GET("/api/public/site-config", func(c *gin.Context) { c.JSON(200, gin.H{"site_name": "LeziDomain", "payment_configured": true}) })
	router.GET("/api/public/root-domains", func(c *gin.Context) { c.JSON(200, gin.H{"root_domains": []any{rd}}) })
	api := router.Group("/api", func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer synthetic-checkout" {
			c.AbortWithStatus(401)
			return
		}
		c.Set("user_id", u.ID)
	})
	api.GET("/user/profile", func(c *gin.Context) {
		c.JSON(200, gin.H{"id": u.ID, "username": "buyer", "email_verified": true, "domain_quota": 2, "status": "active", "user_level": "normal"})
	})
	RegisterUserWasmRoutes(api.Group("/user"), db, cfg)
	orders := NewOrderHandler(db, cfg)
	api.POST("/orders/calculate", orders.CalculatePrice)
	api.POST("/orders/nameserver-preview", orders.PreviewNameservers)
	api.POST("/orders", orders.CreateOrder)
	// The paid order is real SQLite state, but no actual financial initiation.
	api.POST("/payments/:id/initiate", func(c *gin.Context) { c.JSON(200, gin.H{"redirect_url": "/fixture-paid"}) })
	router.GET("/fixture-paid", func(c *gin.Context) { c.String(200, "Fixture order only; no payment") })
	var proxy = httputil.NewSingleHostReverseProxy(next)
	router.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(404, gin.H{})
			return
		}
		proxy.ServeHTTP(c.Writer, c.Request)
	})
	server := httptest.NewServer(router)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	script, _ := filepath.Abs("../../web/scripts/smoke-checkout-nameservers-live.cjs")
	if data, err := exec.CommandContext(ctx, "node", script, server.URL).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, data)
	} else {
		t.Log(string(data))
	}
	var found []models.Order
	if err := db.Find(&found).Error; err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("expected 2 real orders, got %d", len(found))
	}
	for _, o := range found {
		if o.InitialNameservers != `["green1.example.net","green2.example.net"]` || o.Status != "pending" || o.UserID != u.ID {
			t.Fatal("wrong immutable snapshot")
		}
	}
	var n int64
	if err := db.Model(&models.Domain{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("preview and pending orders must not create domain")
	}
}
