package handler

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/dns/dnsmessage"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

// Optional regression through the real rendered member dashboard -> new-zone
// wizard -> actual Go handlers. All DNS, identity and authority are fixtures.
func TestExternalOnboardingBrowser(t *testing.T) {
	if os.Getenv("FEOK_EXTERNAL_BROWSER_E2E") != "1" {
		t.Skip("requires local Next build and Chromium")
	}
	origin, err := url.Parse(os.Getenv("FEOK_PREVIEW_ORIGIN"))
	if err != nil || origin.Scheme != "http" || origin.User != nil || !net.ParseIP(origin.Hostname()).IsLoopback() {
		t.Fatal("a loopback HTTP fixture is required")
	}
	db := newTestDB(t)
	if err := db.AutoMigrate(&models.RootDomain{}, &models.Domain{}, &models.ExternalDomain{}, &models.ExternalDomainClaim{}, &models.SystemSetting{}); err != nil {
		t.Fatal(err)
	}
	u := createTestUser(t, db, "dns-member@example.test", true)
	if err := db.Create(&models.SystemSetting{SettingKey: extSetting, SettingValue: "true"}).Error; err != nil {
		t.Fatal(err)
	}
	// This represents the existing failed import in the reported member UI:
	// old account marker persisted, no imported RRsets, no authority yet.
	if err := db.Create(&models.ExternalDomain{UserID: u.ID, Name: "lab3.member-fixture.net", Marker: "feok-ext-" + strings.Repeat("a", 48), State: "preparing", ImportPlan: "[]"}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.DNS.DefaultNS1 = "ns1.edge.net"
	cfg.DNS.DefaultNS2 = "ns2.edge.net"
	pd := &extFixturePDNS{zones: map[string]powerdns.Zone{}}
	ns := httptest.NewServer(pd)
	defer ns.Close()
	cfg.PowerDNS.APIURL = ns.URL
	cfg.PowerDNS.APIKey = "fixture"
	h := NewExternalDomainHandler(db, cfg)
	h.delegationAsk = func(context.Context, netip.Addr, string, dnsmessage.Type) (dnsmessage.Message, error) {
		return dnsmessage.Message{}, errors.New("offline browser fixture")
	}
	h.lookup = func(_ context.Context, n string, typ dnsmessage.Type) ([]dnsmessage.Resource, error) {
		if n, proof := strings.CutPrefix(n, "_lezi-verify."); proof && typ == dnsmessage.TypeTXT {
			var q models.ExternalDomainClaim
			if err := db.Where("user_id=? AND name=?", u.ID, n).First(&q).Error; err != nil {
				return nil, err
			}
			return []dnsmessage.Resource{extTestAnswer("_lezi-verify."+n, typ, &dnsmessage.TXTResource{TXT: []string{q.Token}})}, nil
		}
		if (n == "test.lezi.chat" || n == "lab2.member-fixture.net") && typ == dnsmessage.TypeA {
			return []dnsmessage.Resource{extTestAnswer(n, typ, &dnsmessage.AResource{A: [4]byte{192, 0, 2, 7}})}, nil
		}
		return nil, nil
	}
	r := gin.New()
	r.GET("/api/public/site-config", func(c *gin.Context) { c.JSON(200, gin.H{"site_name": "乐子Domain", "allow_external_domains": true}) })
	api := r.Group("/api", func(c *gin.Context) {
		if c.GetHeader("Authorization") != "Bearer synthetic" {
			c.AbortWithStatus(401)
			return
		}
		c.Set("user_id", u.ID)
	})
	api.GET("/user/profile", func(c *gin.Context) { c.JSON(200, gin.H{"id": u.ID, "username": "demo", "domain_quota": 10}) })
	api.GET("/domains", func(c *gin.Context) { c.JSON(200, gin.H{"domains": []any{}}) })
	h.Register(api)
	proxy := httputil.NewSingleHostReverseProxy(origin)
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		proxy.ServeHTTP(c.Writer, c.Request)
	})
	server := httptest.NewServer(r)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	script, err := filepath.Abs("../../web/scripts/smoke-external-onboarding-live.cjs")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "node", script, server.URL).CombinedOutput()
	if err != nil {
		t.Fatalf("local browser failed: %v\n%s", err, out)
	}
	t.Log(string(out))
	if pd.creates != 4 || pd.patches != 2 {
		t.Fatal("unexpected fixture writes:", pd.creates, pd.patches)
	}
}
