package handler

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"opendomain/pkg/powerdns"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"opendomain/internal/middleware"
	"opendomain/internal/models"
)

// Exercise real JWT sign-in middleware, the bearer-only API and the existing DNS handler/PowerDNS client.
func TestPersonalDNSKeyHTTP(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&memberDNSKey{}, &models.Domain{}, &models.DNSRecord{}); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.JWT.Secret = "fixture-only"
	var patches atomic.Int64
	pdns := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PATCH" || !strings.HasSuffix(r.URL.Path, "/zones/home.site.test.") {
			t.Errorf("unexpected fixture method/path %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		patches.Add(1)
		w.WriteHeader(204)
	}))
	defer pdns.Close()
	cfg.PowerDNS.APIURL = pdns.URL
	one := createTestUser(t, db, "key-one@site.test", true)
	two := createTestUser(t, db, "key-two@site.test", true)
	root := models.RootDomain{Domain: "site.test", Nameservers: "[]"}
	if e := db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	zone := func(uid uint, n string) models.Domain {
		d := models.Domain{UserID: uid, Subdomain: n, RootDomainID: root.ID, FullDomain: n + ".site.test", Nameservers: "[]", ExpiresAt: time.Now().Add(24 * time.Hour), RegisteredAt: time.Now(), Status: "active", UseDefaultNameservers: true}
		if e := db.Create(&d).Error; e != nil {
			t.Fatal(e)
		}
		return d
	}
	d := zone(one.ID, "home")
	other := zone(two.ID, "other")
	r := gin.New()
	api := r.Group("/api")
	protected := api.Group("", middleware.AuthMiddleware(db, cfg))
	RegisterMemberDNSKeyRoutes(api, protected, db, NewDNSHandler(db, cfg), nil)
	jwtToken := func(u models.User) string {
		x := jwt.NewWithClaims(jwt.SigningMethodHS256, middleware.Claims{UserID: u.ID, RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}})
		v, e := x.SignedString([]byte(cfg.JWT.Secret))
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	login, otherLogin := jwtToken(*one), jwtToken(*two)
	call := func(method, path, auth string, payload interface{}, want int) map[string]any {
		t.Helper()
		bs, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, path, bytes.NewReader(bs))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s status %d, want %d; error=%s", method, strings.Split(path, "?")[0], w.Code, want, func() string {
				var b map[string]any
				_ = json.Unmarshal(w.Body.Bytes(), &b)
				return fmt.Sprint(b["error"])
			}())
		}
		if w.Code == 201 && !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("issuance cacheable")
		}
		var j map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &j)
		return j
	}
	const manage = "/api/user/dns-keys"
	p := fmt.Sprintf("/api/member/v1/domains/%d/records", d.ID)
	keyReq := func(zone uint, scopes ...string) gin.H {
		return gin.H{"name": "example", "zone_id": zone, "zone_kind": "registered", "expires_days": 30, "scopes": scopes}
	}
	call("POST", manage, "", keyReq(d.ID, "records:read"), 401)
	call("POST", manage, otherLogin, keyReq(d.ID, "records:read"), 404)
	call("POST", manage, login, keyReq(d.ID, "admin"), 400)
	call("POST", manage, login, keyReq(d.ID, "records:read", "records:read"), 400)
	issued := call("POST", manage, login, keyReq(d.ID, "records:read", "records:create", "records:update"), 201)
	token := issued["token"].(string)
	if !strings.HasPrefix(token, "ldns_") {
		t.Fatal("wrong token namespace")
	}
	summary := issued["key"].(map[string]any)
	kid := uint(summary["id"].(float64))
	var k memberDNSKey
	if e := db.First(&k, kid).Error; e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256([]byte(token))
	if !bytes.Equal(k.Verifier, digest[:]) || k.DisplayForTestContains(token) {
		t.Fatal("secret persisted")
	}
	b, _ := json.Marshal(call("GET", manage, login, nil, 200))
	if strings.Contains(string(b), token) || strings.Contains(string(b), "verifier") || strings.Contains(string(b), "key_hash") {
		t.Fatal("secret leaked")
	}
	if len(call("GET", manage, otherLogin, nil, 200)["keys"].([]any)) != 0 {
		t.Fatal("key list crossed owners")
	}
	call("GET", p, login, nil, 401)
	call("GET", manage, token, nil, 401)
	call("GET", p, "", nil, 401)
	changed := []byte(token)
	pos := len(changed) - 8
	if changed[pos] == 'A' {
		changed[pos] = 'B'
	} else {
		changed[pos] = 'A'
	}
	call("GET", p, string(changed), nil, 401)
	call("GET", p+"?api_key=wrong", "", nil, 400)
	call("GET", fmt.Sprintf("/api/member/v1/domains/%d/records", other.ID), token, nil, 403)
	call("POST", p, token, gin.H{"name": "www", "type": "A", "content": "bad"}, 422)
	call("POST", p, token, gin.H{"name": "www", "type": "A", "content": "192.0.2.10", "is_active": true}, 400)
	created := call("POST", p, token, gin.H{"name": "www", "type": "A", "content": "192.0.2.10"}, 200)
	recID := uint(created["record"].(map[string]any)["id"].(float64))
	rp := fmt.Sprintf("%s/%d", p, recID)
	waitSync := func() {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var rr models.DNSRecord
			if e := db.First(&rr, recID).Error; e == nil && rr.SyncedToPowerDNS {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("PowerDNS fixture sync did not complete")
	}
	waitSync()
	call("PUT", rp, token, gin.H{"name": "moved", "content": "192.0.2.11"}, 422)
	call("PUT", rp, token, gin.H{"is_active": false}, 400)
	call("PUT", rp, token, gin.H{"content": "192.0.2.11", "ttl": 300}, 200)
	waitSync()
	if v := call("GET", rp, token, nil, 200); v["content"] != "192.0.2.11" || v["synced_to_powerdns"] != true {
		t.Fatal("missing verified readback")
	}
	call("DELETE", rp, token, nil, 403)
	readToken := call("POST", manage, login, keyReq(d.ID, "records:read"), 201)["token"].(string)
	call("POST", p, readToken, gin.H{}, 403)
	call("PUT", rp, readToken, gin.H{}, 403)
	for _, mut := range []map[string]any{{"user_id": two.ID}, {"status": "suspended"}, {"use_default_nameservers": false}, {"expires_at": time.Now().Add(-time.Hour)}} {
		t.Logf("checking eligibility change %v", mut)
		if e := db.Model(&d).Updates(mut).Error; e != nil {
			t.Fatal(e)
		}
		call("GET", p, token, nil, 403)
		if e := db.Model(&d).Updates(map[string]any{"user_id": one.ID, "use_default_nameservers": true, "status": "active", "expires_at": time.Now().Add(24 * time.Hour)}).Error; e != nil {
			t.Fatal(e)
		}
	}
	db.Model(one).Update("status", "frozen")
	call("GET", p, token, nil, 403)
	db.Model(one).Update("status", "active")
	db.Model(&k).Updates(map[string]any{"rate_window": time.Now().Unix() / 60, "rate_count": memberKeyPerMinute})
	call("GET", p, token, nil, 429)
	db.Model(&k).Update("rate_count", 0)
	db.Model(&k).Update("expires_at", time.Now().Add(-time.Minute))
	call("GET", p, token, nil, 401)
	db.Model(&k).Update("expires_at", time.Now().Add(time.Hour))
	call("DELETE", manage+"/"+strconv.Itoa(int(kid)), otherLogin, nil, 404)
	call("DELETE", manage+"/"+strconv.Itoa(int(kid)), login, nil, 204)
	call("GET", p, token, nil, 401)
	del := call("POST", manage, login, keyReq(d.ID, "records:delete"), 201)["token"].(string)
	call("GET", rp, del, nil, 403)
	call("DELETE", rp, del, nil, 200)
	deadline := time.Now().Add(2 * time.Second)
	for patches.Load() != 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if patches.Load() != 3 {
		t.Fatalf("unexpected PowerDNS fixture writes %d", patches.Load())
	}
}
func (k memberDNSKey) DisplayForTestContains(token string) bool {
	return strings.Contains(k.Name+k.ZoneName+k.PublicID+k.LastFour+string(k.Verifier), token)
}

// Exercise the external-zone adapter through the same credentials and real external handler.
// A registered domain and an external domain deliberately have equal numeric IDs.
func TestPersonalDNSKeyExternalRRset(t *testing.T) {
	db := newTestDB(t)
	if e := db.AutoMigrate(&memberDNSKey{}, &models.Domain{}, &models.DNSRecord{}, &models.ExternalDomain{}); e != nil {
		t.Fatal(e)
	}
	cfg := testConfig()
	owner := createTestUser(t, db, "ext-key@site.test", true)
	other := createTestUser(t, db, "ext-other@site.test", true)
	z := models.ExternalDomain{UserID: owner.ID, Name: "example.test", State: "ready", Marker: "test-owned-zone"}
	if e := db.Create(&z).Error; e != nil {
		t.Fatal(e)
	}
	root := models.RootDomain{Domain: "site.test", Nameservers: "[]"}
	if e := db.Create(&root).Error; e != nil {
		t.Fatal(e)
	}
	d := models.Domain{ID: z.ID, UserID: owner.ID, RootDomainID: root.ID, FullDomain: "example.site.test", Subdomain: "example", Nameservers: "[]", ExpiresAt: time.Now().Add(time.Hour), Status: "active", UseDefaultNameservers: true}
	if e := db.Create(&d).Error; e != nil {
		t.Fatal(e)
	}
	state := struct {
		Name, Account string
		RRsets        []powerdns.RRset
	}{Name: "example.test.", Account: z.Marker}
	var mu sync.Mutex
	var writes int
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case "GET":
			_ = json.NewEncoder(w).Encode(gin.H{"name": state.Name, "account": state.Account, "rrsets": state.RRsets})
		case "PATCH":
			var p struct {
				RRsets []powerdns.RRset `json:"rrsets"`
			}
			if e := json.NewDecoder(r.Body).Decode(&p); e != nil || len(p.RRsets) != 1 {
				w.WriteHeader(400)
				return
			}
			set := p.RRsets[0]
			writes++
			if set.ChangeType == "DELETE" {
				state.RRsets = nil
			} else {
				state.RRsets = []powerdns.RRset{set}
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected provider method %s", r.Method)
			w.WriteHeader(405)
		}
	}))
	defer fake.Close()
	cfg.PowerDNS.APIURL = fake.URL
	r := gin.New()
	a := r.Group("/api")
	p := r.Group("/api", func(c *gin.Context) {
		switch c.GetHeader("Fixture-Session") {
		case "member":
			c.Set("user_id", owner.ID)
		case "other":
			c.Set("user_id", other.ID)
		}
	})
	ext := NewExternalDomainHandler(db, cfg)
	RegisterMemberDNSKeyRoutes(a, p, db, NewDNSHandler(db, cfg), &MemberDNSRecordRoutes{ext.ListRecords, ext.CreateRRset, ext.UpdateRRset, ext.DeleteRRset})
	call := func(method, path, who, token string, body interface{}, want int) map[string]any {
		t.Helper()
		bs, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(bs))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Fixture-Session", who)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != want {
			t.Fatalf("%s %s status %d want %d: %v", method, path, w.Code, want, out["error"])
		}
		return out
	}
	const m = "/api/user/dns-keys"
	request := gin.H{"name": "external", "zone_id": z.ID, "zone_kind": "external", "scopes": []string{"records:read", "records:create", "records:update"}, "expires_days": 7}
	call("POST", m, "other", "", request, 404)
	token := call("POST", m, "member", "", request, 201)["token"].(string)
	pth := fmt.Sprintf("/api/member/v1/external-domains/%d/records", z.ID)
	call("GET", fmt.Sprintf("/api/member/v1/domains/%d/records", z.ID), "", token, nil, 403)
	input := gin.H{"name": "www", "type": "A", "ttl": 300, "values": []string{"192.0.2.10"}}
	call("POST", pth, "", token, input, 204)
	call("POST", pth, "", token, input, 409)
	recs := call("GET", pth, "", token, nil, 200)["records"].([]any)
	revision := recs[0].(map[string]any)["revision"].(string)
	input["values"] = []string{"192.0.2.12"}
	call("PUT", pth, "", token, input, 409)
	input["revision"] = revision
	call("PUT", pth, "", token, input, 204)
	call("PUT", pth, "", token, input, 409)
	call("DELETE", pth, "", token, input, 403)
	mu.Lock()
	state.Account = "different-fixture-marker"
	mu.Unlock()
	call("GET", pth, "", token, nil, 409)
	mu.Lock()
	if writes != 2 {
		t.Fatal("unexpected external mutations", writes)
	}
	mu.Unlock()
	db.Model(&z).Update("state", "pending")
	call("GET", pth, "", token, nil, 403)
}
