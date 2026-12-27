package plugins

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/powerdns"
)

// Exercise the real clients (including Tencent's SDK) without sending credentials
// or making public DNS requests.
type fakeProvider func(*http.Request) string

func (f fakeProvider) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Status: "200 OK", Request: r, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(f(r)))}, nil
}
func providerFixture(t *testing.T, f fakeProvider) (*gorm.DB, *config.Config) {
	t.Helper()
	old := publicTransport
	publicTransport = &http.Transport{}
	publicTransport.RegisterProtocol("https", f)
	t.Cleanup(func() { publicTransport = old })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sql.Close() })
	sql.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&Record{}, &UserConfig{}, &models.RootDomain{}, &models.User{}, &models.OAuthIdentity{}, &models.OAuthEmailChallenge{}); err != nil {
		t.Fatal(err)
	}
	for _, m := range Examples() {
		if err := Install(db, m); err != nil {
			t.Fatal(err)
		}
	}
	return db, &config.Config{PluginEncryptionKey: strings.Repeat("k", 40)}
}

func TestCloudflareProvider(t *testing.T) {
	const zid = "00000000000000000000000000000001"
	const rid = "00000000000000000000000000000002"
	mark := recordMark
	batchCount := 0
	db, cfg := providerFixture(t, func(r *http.Request) string {
		if r.URL.Host != "api.cloudflare.com" {
			t.Fatalf("host: %s", r.URL.Host)
		}
		name := r.URL.Query().Get("name")
		token := "Bearer site-key"
		if name == "demo.site.test" && r.URL.Path == "/client/v4/zones" {
			token = "Bearer user-key"
		}
		if r.Header.Get("Authorization") != token {
			t.Fatal("crossed credential scopes")
		}
		switch r.URL.Path {
		case "/client/v4/zones":
			return fmt.Sprintf(`{"success":true,"result":[{"id":%q,"name":%q,"name_servers":["a.cf.test","b.cf.test"]}]}`, zid, name)
		case "/client/v4/zones/" + zid + "/dns_records":
			if name != "demo.site.test" || r.URL.Query().Get("type") != "NS" {
				t.Fatal(r.URL)
			}
			return fmt.Sprintf(`{"success":true,"result":[{"id":%q,"name":%q,"content":"old.site.test.","type":"NS","comment":%q}]}`, rid, name, mark)
		case "/client/v4/zones/" + zid + "/dns_records/batch":
			var changes struct{ Posts, Deletes []map[string]string }
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&changes) != nil || len(changes.Posts) != 1 || len(changes.Deletes) != 1 || changes.Deletes[0]["id"] != rid || changes.Posts[0]["comment"] != recordMark || changes.Posts[0]["content"] != "new.site.test" || changes.Posts[0]["name"] != "demo.site.test" {
				t.Fatalf("bad batch: %+v", changes)
			}
			batchCount++
			return `{"success":true,"result":{}}`
		}
		t.Fatalf("unexpected request: %s", r.URL)
		return ""
	})
	if err := Configure(db, cfg, "cloudflare", Settings{APIKey: "site-key"}); err != nil {
		t.Fatal(err)
	}
	if err := AllowUsers(db, cfg, "cloudflare", true); err != nil {
		t.Fatal(err)
	}
	if err := SavePersonal(db, cfg, 7, "cloudflare", Settings{APIKey: "user-key"}); err != nil {
		t.Fatal(err)
	}
	d := &models.Domain{FullDomain: "demo.site.test", Subdomain: "demo", RootDomain: &models.RootDomain{Domain: "site.test", ParentPluginID: "cloudflare"}}
	if ns, err := PersonalNS(db, cfg, 7, "cloudflare", d.FullDomain); err != nil || !slices.Equal(ns, []string{"a.cf.test", "b.cf.test"}) {
		t.Fatal(ns, err)
	}
	if _, err := PersonalNS(db, cfg, 8, "cloudflare", d.FullDomain); err != ErrMissing {
		t.Fatal("used different user's key")
	}
	if err := SetCloudNS(db, cfg, d, []string{"old.site.test"}); err != nil || batchCount != 0 {
		t.Fatal("not idempotent", err)
	}
	if err := SetCloudNS(db, cfg, d, []string{"new.site.test"}); err != nil || batchCount != 1 {
		t.Fatal(err, batchCount)
	}
	mark = "manually created"
	if err := SetCloudNS(db, cfg, d, nil); err != ErrDNSUnavailable || batchCount != 1 {
		t.Fatal("modified someone else's NS", err)
	}
	d.FullDomain = "other.site.test"
	if err := SetCloudNS(db, cfg, d, nil); err != ErrDNSUnavailable {
		t.Fatal("domain mismatch accepted")
	}
}

func TestDNSPodProvider(t *testing.T) {
	var calls []string
	db, cfg := providerFixture(t, func(r *http.Request) string {
		var body map[string]any
		if r.URL.Host != "dnspod.tencentcloudapi.com" || !strings.Contains(r.Header.Get("Authorization"), "Credential=test-id/") || json.NewDecoder(r.Body).Decode(&body) != nil || body["Domain"] != "site.test" {
			t.Fatalf("unexpected DNSPod request: %s %+v", r.URL, body)
		}
		action := r.Header.Get("X-TC-Action")
		calls = append(calls, action)
		switch action {
		case "DescribeDomain":
			return `{"Response":{"DomainInfo":{"Domain":"site.test","DnspodNsList":["a.pod.test.","B.pod.test"]},"RequestId":"1"}}`
		case "DescribeRecordList":
			if body["SubDomain"] != "demo" || body["RecordType"] != "NS" || body["ErrorOnEmpty"] != "no" {
				t.Fatal(body)
			}
			return `{"Response":{"RecordList":[{"Name":"demo","Type":"NS","Value":"old.site.test.","RecordId":42,"Remark":"lezi-domains:delegation"}],"RequestId":"2"}}`
		case "CreateRecord":
			if body["Value"] != "new.site.test." || body["SubDomain"] != "demo" || body["RecordType"] != "NS" || body["Remark"] != recordMark {
				t.Fatal(body)
			}
			return `{"Response":{"RecordId":43,"RequestId":"3"}}`
		case "DeleteRecord":
			if body["RecordId"] != float64(42) {
				t.Fatal(body)
			}
			return `{"Response":{"RequestId":"4"}}`
		}
		t.Fatal(action)
		return ""
	})
	if err := Configure(db, cfg, "dnspod", Settings{APIKey: "site-key", Options: Options{SecretID: "test-id"}}); err != nil {
		t.Fatal(err)
	}
	p, err := Get(db, cfg, "dnspod")
	if err != nil {
		t.Fatal(err)
	}
	if ns, err := p.ZoneNS(t.Context(), "site.test"); err != nil || !slices.Equal(ns, []string{"a.pod.test", "b.pod.test"}) {
		t.Fatal(ns, err)
	}
	d := &models.Domain{FullDomain: "demo.site.test", Subdomain: "demo", RootDomain: &models.RootDomain{Domain: "site.test", ParentPluginID: "dnspod"}}
	if err := SetCloudNS(db, cfg, d, []string{"new.site.test"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"DescribeDomain", "DescribeRecordList", "CreateRecord", "DeleteRecord"}) {
		t.Fatal(calls)
	}
}

func TestPluginPowerDNSRouting(t *testing.T) {
	db, cfg := providerFixture(t, func(r *http.Request) string {
		if r.URL.String() != "https://dns.site.test/api/v1/servers/edge/zones/demo.site.test." || r.Header.Get("X-API-Key") != "separate-key" {
			t.Fatalf("wrong DNS server %s", r.URL)
		}
		return `{"name":"demo.site.test."}`
	})
	s := Settings{BaseURL: "https://dns.site.test", APIKey: "separate-key", Options: Options{ServerID: "edge", Nameservers: []string{"a.ns.test", "b.ns.test"}}}
	if err := Configure(db, cfg, "edge-dns", s); err != nil {
		t.Fatal(err)
	}
	local := powerdns.NewClient("https://local.site.test", "local-key")
	root := &models.RootDomain{Domain: "site.test", Nameservers: `["a.ns.test","b.ns.test"]`}
	if client, err := DNSForRoot(db, cfg, root, local); err != nil || client != local {
		t.Fatal("legacy root changed")
	}
	root.DNSPluginID = "edge-dns"
	if err := db.Create(root).Error; err != nil {
		t.Fatal(err)
	}
	client, err := DNSForRoot(db, cfg, root, local)
	if err != nil || client == local {
		t.Fatal("failed to route", err)
	}
	if z, err := client.GetZone("demo.site.test"); err != nil || z.Name != "demo.site.test." {
		t.Fatal(z, err)
	}
	s.ServerID = "other"
	if err := Configure(db, cfg, "edge-dns", s); err != ErrPinned {
		t.Fatal("binding changed", err)
	}
	if err := Uninstall(db, "edge-dns"); err != ErrPinned {
		t.Fatal("binding removed", err)
	}
	cfg.PluginEncryptionKey = strings.Repeat("y", 40)
	if c, err := DNSForRoot(db, cfg, root, local); err != ErrDNSUnavailable || c != nil {
		t.Fatal("wrong key fell back to local")
	}
}

func TestPluginUserInfo(t *testing.T) {
	verified := true
	userInfo := ""
	tokenBody := ""
	db, cfg := providerFixture(t, func(r *http.Request) string {
		if r.URL.Host != "id.site.test" {
			t.Fatal(r.URL)
		}
		switch r.URL.Path {
		case "/token":
			user, secret, ok := r.BasicAuth()
			if !ok || user != "team" || secret != "secret" || r.FormValue("code_verifier") != "test-verifier" || r.FormValue("code") != "code" {
				t.Fatal("bad token request")
			}
			if tokenBody != "" {
				return tokenBody
			}
			return `{"access_token":"test-token","token_type":"Bearer"}`
		case "/me":
			if r.Header.Get("Authorization") != "Bearer test-token" {
				t.Fatal("userinfo bearer missing")
			}
			if userInfo != "" {
				return userInfo
			}
			return fmt.Sprintf(`{"sub":"123","email":"a@site.test","email_verified":%t}`, verified)
		}
		t.Fatal(r.URL)
		return ""
	})
	s := Settings{ClientSecret: "secret", Options: Options{ClientID: "team", AuthorizeURL: "https://id.site.test/auth", TokenURL: "https://id.site.test/token", UserInfoURL: "https://id.site.test/me"}}
	if err := Configure(db, cfg, "team-login", s); err != nil {
		t.Fatal(err)
	}
	if err := SetEnabled(db, cfg, "team-login", true); err != nil {
		t.Fatal(err)
	}
	p, err := Get(db, cfg, "team-login")
	if err != nil {
		t.Fatal(err)
	}
	exchange := func() (Identity, error) {
		return p.Exchange(t.Context(), "https://site.test/callback", "code", "test-verifier")
	}
	if id, err := exchange(); err != nil || id.Subject != "123" || id.Username != "a" {
		t.Fatal(id, err)
	}
	verified = false
	if _, err := exchange(); err != ErrIdentity {
		t.Fatal("unverified login", err)
	}
	// Noxc-style deviations: envelope, numeric id, no email_verified flag.
	tokenBody = `{"success":true,"data":{"access_token":"test-token","token_type":"bearer"}}`
	userInfo = `{"success":true,"id":456,"username":"bob","email":"b@site.test"}`
	if id, err := exchange(); err != nil || id.Subject != "456" || id.Username != "bob" || !id.Verified {
		t.Fatal("noxc-style identity", id, err)
	}
	userInfo = `{"success":true,"data":{"user":{"user_id":"789","email":"c@site.test","email_verified":"true"}}}`
	if id, err := exchange(); err != nil || id.Subject != "789" || id.Username != "c" {
		t.Fatal("nested identity", id, err)
	}
	userInfo = `{"sub":"123","email":"a@site.test","email_verified":false}`
	if _, err := exchange(); err != ErrIdentity {
		t.Fatal("explicit unverified accepted", err)
	}
	if id, _, ok := parseIdentity([]byte(userInfo), true); !ok || id.Verified || !id.Unverified {
		t.Fatal("Noxc unverified identity not marked for email code", id, ok)
	}
	userInfo = `{"success":false,"message":"nope"}`
	if _, err := exchange(); err != ErrIdentity {
		t.Fatal("error envelope accepted", err)
	}
	for _, url := range []string{"http://id.test/token", "https://127.0.0.1/api", "https://id.test:1234/api", "https://a@id.test/auth", "https://id.test/auth?q=2"} {
		s.TokenURL = url
		if err := Configure(db, cfg, "team-login", s); err == nil {
			t.Fatalf("accepted unsafe URL %s", url)
		}
	}
}

func TestIdentityDiagOmitsValues(t *testing.T) {
	_, diag, ok := parseIdentity([]byte(`{"sub":"123","email":"secret@site.test","email_verified":false}`), false)
	if ok || diag == "" {
		t.Fatal("expected rejection with diag", diag)
	}
	for _, want := range []string{"email_verified_present=true", "email_verified=false", "email_verified_type=bool", "email_parse_ok=true", "subject_len=3"} {
		if !strings.Contains(diag, want) {
			t.Fatalf("diag %q missing %q", diag, want)
		}
	}
	if strings.Contains(diag, "secret@site.test") {
		t.Fatalf("diag leaks email: %q", diag)
	}
}
