package plugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"opendomain/internal/config"
	"opendomain/internal/handler"
	"opendomain/internal/models"
	"opendomain/internal/wasmstore"
	"opendomain/plugins"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPGRegistrarBrowserCheckout(t *testing.T) {
	if os.Getenv("FEOK_REGISTRAR_BROWSER_PG") != "1" {
		t.Skip("run scripts/check-domain-platform-migrations.sh with FEOK_REGISTRAR_BROWSER=1 and a loopback production Next")
	}
	if os.Getenv("PGHOST") != "127.0.0.1" || os.Getenv("PGUSER") != "fixture" || os.Getenv("PGDATABASE") != "fixture_browser" {
		t.Fatal("isolated migration fixture required")
	}
	next, e := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
	if e != nil || next.Scheme != "http" || next.User != nil || !net.ParseIP(next.Hostname()).IsLoopback() {
		t.Fatal("loopback Next required")
	}
	db, e := gorm.Open(postgres.Open("sslmode=disable"), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	pool, _ := db.DB()
	defer pool.Close()
	var marker string
	if e = db.Raw("select order_number from orders where order_number='fixture-before-49'").Scan(&marker).Error; e != nil || marker != "fixture-before-49" {
		t.Fatal("fixture marker missing")
	}
	u := models.User{Username: "registrar-browser", Email: "browser@example.test", InviteCode: "registrar-browser", EmailVerified: true}
	if e = db.Create(&u).Error; e != nil {
		t.Fatal(e)
	}
	cfg := &config.Config{PluginEncryptionKey: strings.Repeat("fixture!", 5), DNS: config.DNSConfig{DefaultNS1: "ns1.fixture.test", DefaultNS2: "ns2.fixture.test", DefaultNS3: "ns3.fixture.test", DefaultNS4: "ns4.fixture.test"}}
	pdns := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "No authoritative DNS in fixture", 503) }))
	defer pdns.Close()
	cfg.PowerDNS.APIURL = pdns.URL
	raw, e := os.ReadFile("wasmplugin/examples/backend-adapter/registrar.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	_, _, e = wasmstore.Install(db, raw)
	var review *wasmstore.ImportReview
	if !errors.As(e, &review) {
		t.Fatal("expected review", e)
	}
	id, hash, e := wasmstore.Install(db, raw, review.Digest)
	if e != nil {
		t.Fatal(e)
	}
	if e = plugins.Configure(db, cfg, id, plugins.Settings{APIKey: "fixture-registrar"}); e != nil {
		t.Fatal(e)
	}
	if e = plugins.SetEnabled(db, cfg, id, true); e != nil {
		t.Fatal(e)
	}
	ns, _ := json.Marshal(cfg.DNS.DefaultNameservers())
	price := 1.25
	rd := models.RootDomain{Domain: "example.net", Provider: id, Nameservers: string(ns), PricePerYear: &price}
	if e = db.Create(&rd).Error; e != nil {
		t.Fatal(e)
	}
	var mu sync.Mutex
	writes := 0
	active := map[string]any{}
	old := *plugins.FixtureUpstream
	defer func() { *plugins.FixtureUpstream = old }()
	*plugins.FixtureUpstream = func(ctx context.Context, endpoint, verb, auth, typ string, q url.Values, body []byte) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		if auth != "Bearer fixture-registrar" || typ != "application/json" {
			return nil, errors.New("wrong scoped credential")
		}
		response := func(v any) (json.RawMessage, error) { return json.Marshal(map[string]any{"status": 200, "body": v}) }
		if verb == "GET" && endpoint == "https://api.example.net/v1/state" {
			dom := q.Get("domain")
			if active["domain"] == dom {
				return response(active)
			}
			return response(map[string]string{"domain": dom, "revision": "r0", "state": "absent"})
		}
		if verb != "POST" || endpoint != "https://api.example.net/v1/create" {
			return nil, errors.New("unexpected endpoint")
		}
		var req struct {
			Domain      string
			Owner       string `json:"owner_ref"`
			Creation    string `json:"creation_intent"`
			Nameservers []string
			Parameters  map[string]string
		}
		if json.Unmarshal(body, &req) != nil || req.Domain != "freebuyer.example.net" || req.Owner != fmt.Sprintf("%s:%d", id, u.ID) || req.Parameters["region"] != "ap" || len(req.Creation) != 64 || !slices.Equal(req.Nameservers, cfg.DNS.DefaultNameservers()) {
			return nil, errors.New("invalid create")
		}
		writes++
		active = map[string]any{"domain": req.Domain, "state": "active", "revision": "r1", "owner_ref": req.Owner, "creation_intent": req.Creation, "nameservers": req.Nameservers}
		return response(map[string]bool{"acknowledged": true})
	}
	router := gin.New()
	domains := handler.NewDomainHandler(db, cfg)
	orders := handler.NewOrderHandler(db, cfg)
	router.GET("/api/public/root-domains", domains.ListRootDomains)
	router.GET("/api/public/site-config", func(c *gin.Context) { c.JSON(200, gin.H{"site_name": "Fixture", "payment_configured": true}) })
	api := router.Group("/api", func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer synthetic-checkout" {
			c.AbortWithStatus(401)
			return
		}
		c.Set("user_id", u.ID)
	})
	api.GET("/user/profile", func(c *gin.Context) { c.JSON(200, gin.H{"id": u.ID, "email_verified": true, "username": u.Username}) })
	api.POST("/orders/calculate", orders.CalculatePrice)
	api.POST("/orders", orders.CreateOrder)
	api.POST("/domains", domains.RegisterDomain)
	// Configure only a synthetic availability flag: viewing the host selector is
	// read-only. There is intentionally no payment-initiation handler here.
	cfg.Payment.NodelocPaymentID = "fixture-native"
	cfg.Payment.NodelocSecretKey = "fixture-never-transmitted"
	api.GET("/payments/:orderId/methods", handler.NewPaymentHandler(db, cfg).AdapterMethods)
	proxy := httputil.NewSingleHostReverseProxy(next)
	router.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(404, gin.H{})
			return
		}
		proxy.ServeHTTP(c.Writer, c.Request)
	})
	httpServer := httptest.NewServer(router)
	defer httpServer.Close()
	for _, mode := range []string{"free", "paid"} {
		if e = db.Model(&rd).UpdateColumn("is_free", mode == "free").Error; e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		out, e := exec.CommandContext(ctx, "node", "../web/scripts/smoke-backend-registrar-checkout.cjs", httpServer.URL, fmt.Sprint(rd.ID), hash, mode).CombinedOutput()
		cancel()
		if e != nil {
			t.Fatalf("%s: %v\n%s", mode, e, out)
		}
		t.Log(string(out))
	}
	var saved models.Order
	if e = db.Where("subdomain='paidbuyer'").Take(&saved).Error; e != nil || saved.InitialNameservers != "" || saved.RegistrarSnapshot == "" || strings.Contains(saved.RegistrarSnapshot, "region") || saved.UserID != u.ID || saved.Status != "pending" {
		t.Fatal("paid snapshot", e)
	}
	var claimed models.Domain
	if e = db.Where("full_domain='freebuyer.example.net'").Take(&claimed).Error; e != nil || claimed.UserID != u.ID || !claimed.UseDefaultNameservers || claimed.Nameservers != string(ns) {
		t.Fatal("default delegation", e)
	}
	mu.Lock()
	defer mu.Unlock()
	if writes != 1 {
		t.Fatal("expected only free registration write, got", writes)
	}
}
