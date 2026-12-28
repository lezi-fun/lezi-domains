package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"opendomain/internal/middleware"
	"opendomain/internal/wasmstore"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

func TestBiggerAndRawPluginUpload(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostValue{}, &wasmstore.HostConsent{}, &wasmstore.PersonalRecord{}); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig()
	cfg.PluginEncryptionKey = strings.Repeat("fixturekey", 5)
	r := gin.New()
	RegisterAdminWasmRoutes(r.Group("/a", func(c *gin.Context) { c.Set("is_admin", c.GetHeader("Role") == "admin") }, middleware.AdminMiddleware()), db, cfg)
	type form struct {
		k, f string
		b    []byte
	}
	send := func(role string, want int, fs ...form) map[string]any {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		for _, v := range fs {
			part, e := m.CreateFormFile(v.k, v.f)
			if e != nil {
				t.Fatal(e)
			}
			_, _ = part.Write(v.b)
		}
		_ = m.Close()
		req := httptest.NewRequest("POST", "/a/wasm-plugins", &b)
		req.Header.Set("Role", role)
		req.Header.Set("Content-Type", m.FormDataContentType())
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("expected %d got %d: %s", want, w.Code, w.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	files, w := largeGuest(t)
	file := form{"file", "build.WASM", w}
	m := form{"manifest", "m.json", files["manifest.json"]}
	a := form{"admin_schema", "a.json", files["config.schema.json"]}
	u := form{"user_schema", "u.json", files["user-config.schema.json"]}
	send("user", 403, file)
	send("admin", 400, file)
	send("admin", 400, m, a, file)
	send("admin", 400, m, a, u, m, file)
	send("admin", 400, m, a, u, form{"extra", "etc", []byte("x")}, file)
	send("admin", 400, form{"file", "example.ldplugin", []byte("example")}, a)
	send("admin", 422, m, a, u, form{"file", "not-wasm.wasm", []byte("bad module")})
	send("admin", 413, m, a, u, form{"file", "big.wasm", make([]byte, wasmplugin.MaxWASMSize+1)})
	send("admin", 413, form{"manifest", "m.json", make([]byte, wasmplugin.MaxManifestSize+1)})
	send("admin", 413, form{"admin_schema", "a.json", make([]byte, wasmplugin.MaxConfigSize+1)})
	req := httptest.NewRequest("POST", "/a/wasm-plugins", nil)
	req.ContentLength = wasmplugin.MaxPackageSize + 65537
	req.Header.Set("Role", "admin")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatal(rec.Code)
	}
	var count int64
	db.Model(&wasmstore.PackageRecord{}).Count(&count)
	if count != 0 {
		t.Fatal("rejected upload persisted")
	}
	out := send("admin", 201, u, a, file, m)
	var row wasmstore.PackageRecord
	if e := db.First(&row, "id = ?", "zone-policy").Error; e != nil {
		t.Fatal(e)
	}
	canonical, _ := wasmplugin.PackRaw(w, m.b, a.b, u.b)
	if row.Enabled || row.UserEnabled || row.EncryptedConfig != "" || out["digest"] != row.Digest || !bytes.Equal(canonical, row.Bundle) {
		t.Fatal("installed package changed bytes, identity or privileges")
	}
	p, e := wasmplugin.ParsePackage(row.Bundle)
	if e != nil {
		t.Fatal(e)
	}
	if p.ResidentModuleBytes() > 1<<20 {
		t.Fatal("retained debug data in executable cache")
	}
	result, e := wasmplugin.InvokeScoped(context.Background(), p, "admin", "resolve_nameservers", []byte("{\"pool\":\"green\"}"), []byte("{\"domain\":\"example.net\"}"))
	if e != nil || !bytes.Contains(result, []byte("green1.example.net")) {
		t.Fatal(e, string(result))
	}
	send("admin", 409, u, a, file, m)
}

func TestPluginIconAuthorizationAndImmutability(t *testing.T) {
	r, db, cfg := pluginTest(t)
	installExamples(t, r)
	r.GET("/config", NewSettingHandler(db, cfg).GetPublicSiteConfig)
	s := plugins.Settings{ClientSecret: "synthetic-secret", Options: plugins.Options{ClientID: "fixture-client", AuthorizeURL: "https://id.example.org/start", TokenURL: "https://id.example.org/token", UserInfoURL: "https://id.example.org/profile"}}
	if e := plugins.Configure(db, cfg, "team-login", s); e != nil {
		t.Fatal(e)
	}
	if e := plugins.SetEnabled(db, cfg, "team-login", true); e != nil {
		t.Fatal(e)
	}
	var before, after plugins.Record
	if e := db.First(&before, "id = ?", "team-login").Error; e != nil {
		t.Fatal(e)
	}
	put := func(path, role, mime string, raw []byte, want int, hash string) map[string]any {
		t.Helper()
		req := httptest.NewRequest("PUT", path, bytes.NewReader(raw))
		req.Header.Set("Test-Role", role)
		req.Header.Set("Content-Type", mime)
		req.Header.Set("X-Plugin-Digest", hash)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: expected %d, got %d: %s", path, want, w.Code, w.Body.String())
		}
		var v map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return v
	}
	path := "/admin/plugins/team-login/icon"
	for _, bad := range []string{"{\"icon\":null}", "{}", "{\"icon\":\"https://example.net/x.png\"}", "{\"icon\":\"data:image/svg+xml;base64,QQ==\"}", "{\"icon\":\"key\",\"icon\":\"globe\"}", "{\"icon\":\"key\",\"enabled\":true}"} {
		put(path, "admin", "application/json", []byte(bad), 400, "")
	}
	put(path, "member", "application/json", []byte("{\"icon\":\"globe\"}"), 403, "")
	put(path, "admin", "image/svg+xml", []byte("<svg/>"), 415, "")
	put(path, "admin", "image/png", []byte("<svg/>"), 400, "")
	makePNG := func(w, h int) []byte {
		im := image.NewNRGBA(image.Rect(0, 0, w, h))
		im.Set(3, 3, color.NRGBA{R: 12, G: 10, B: 230, A: 150})
		var b bytes.Buffer
		_ = png.Encode(&b, im)
		return b.Bytes()
	}
	put(path, "admin", "image/png", makePNG(257, 1), 400, "")
	put(path, "admin", "image/png", make([]byte, 65537), 413, "")
	original := append(makePNG(200, 100), []byte("untrusted trailing metadata")...)
	v := put(path, "admin", "image/png", original, 200, "")
	uri, _ := v["icon_override"].(string)
	b, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/png;base64,"))
	if e != nil || bytes.Contains(b, []byte("untrusted")) {
		t.Fatal(e)
	}
	img, e := png.DecodeConfig(bytes.NewReader(b))
	if e != nil || img.Width != 64 || img.Height != 32 {
		t.Fatal(e, img)
	}
	code, view := doJSON(r, "GET", "/config", nil)
	payload, _ := json.Marshal(view)
	if code != 200 || !bytes.Contains(payload, []byte(uri)) {
		t.Fatal("missing configured OAuth icon")
	}
	if e = db.First(&after, "id = ?", "team-login").Error; e != nil || before.Manifest != after.Manifest || before.EncryptedKey != after.EncryptedKey || before.Options != after.Options || !before.UpdatedAt.Equal(after.UpdatedAt) || !after.Enabled {
		t.Fatal("icon modified native credentials, login revision or state", e)
	}
	p, e := plugins.Get(db, cfg, "team-login")
	if e != nil || !p.Configured || !p.Enabled {
		t.Fatal(e, p.Source)
	}
	put(path, "admin", "application/json", []byte("{\"icon\":\"\"}"), 200, "")
	_, view = doJSON(r, "GET", "/config", nil)
	payload, _ = json.Marshal(view)
	if !bytes.Contains(payload, []byte("\"icon\":\"fingerprint\"")) {
		t.Fatal("default not restored")
	}
	if e = db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}); e != nil {
		t.Fatal(e)
	}
	admin := r.Group("/wa", func(c *gin.Context) { c.Set("is_admin", c.GetHeader("Test-Role") == "admin") }, middleware.AdminMiddleware())
	RegisterAdminWasmRoutes(admin, db, cfg)
	raw, e := os.ReadFile("../../plugins/wasmplugin/testdata/host/qa-dns-read.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	id, hash, e := wasmstore.Install(db, raw, fmt.Sprintf("%x", sha256.Sum256(raw)))
	if e != nil {
		t.Fatal(e)
	}
	// Install alone does not grant. Set an explicit grant and verify an icon update neither revokes nor adds one.
	if e = wasmstore.SetHostGrant(db, id, hash, "admin", true); e != nil {
		t.Fatal(e)
	}
	wp := "/wa/wasm-plugins/" + id + "/icon"
	payload = []byte("{\"icon\":\"github\"}")
	put(wp, "member", "application/json", payload, http.StatusForbidden, hash)
	put(wp, "admin", "application/json", payload, 409, strings.Repeat("1", 64))
	put(wp, "admin", "application/json", payload, 200, hash)
	list, e := wasmstore.List(db, 0, true, true)
	if e != nil || len(list) != 1 {
		t.Fatal(e)
	}
	if list[0].Digest != hash || !list[0].HostAdminGranted || list[0].HostUserGranted || list[0].IconOverride != "github" || list[0].Enabled {
		t.Fatal("icon edit changed an authorization or the package identity")
	}
	var pkg wasmstore.PackageRecord
	if e = db.First(&pkg, "id = ?", id).Error; e != nil || !bytes.Equal(raw, pkg.Bundle) {
		t.Fatal("bundle changed", e)
	}
}
