package handler

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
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

// An actual TinyGo guest with a 2.2 demonstration manifest. Its code exercises
// the existing isolated workspace marker; it never contacts the sample endpoint.
func importFixture(t *testing.T, id string) ([]byte, map[string][]byte) {
	t.Helper()
	z, e := zip.OpenReader("../../plugins/wasmplugin/examples/workspace-check/dist/workspace-check.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	defer z.Close()
	fs := map[string][]byte{}
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		fs[f.Name] = b
	}
	var m map[string]any
	if e = json.Unmarshal(fs["manifest.json"], &m); e != nil {
		t.Fatal(e)
	}
	m["id"] = id
	m["name"] = "Notify review"
	m["host_api"] = "2.2.0"
	m["permissions"] = map[string]any{"http_write": []any{map[string]any{"url": "https://notify.example.net/v1/check", "methods": []string{"POST", "PATCH"}}, map[string]any{"url": "https://notify.example.net/v1/entry", "methods": []string{"DELETE"}}}, "storage": true, "domain_read": true}
	fs["manifest.json"], _ = json.Marshal(m)
	fs["config.schema.json"] = []byte(`{"type":"object","properties":{"label":{"type":"string","title":"Public label"}},"additionalProperties":false}`)
	raw, e := wasmplugin.PackRaw(fs["plugin.wasm"], fs["manifest.json"], fs["config.schema.json"], fs["user-config.schema.json"])
	if e != nil {
		t.Fatal(e)
	}
	return raw, fs
}
func TestPluginImportReviewByteBinding(t *testing.T) {
	db := newTestDB(t)
	cfg := testConfig()
	if e := db.AutoMigrate(&wasmstore.PackageRecord{}, &wasmstore.HostGrant{}, &wasmstore.HostConsent{}, &wasmstore.HostValue{}); e != nil {
		t.Fatal(e)
	}
	r := gin.New()
	RegisterAdminWasmRoutes(r.Group("/a", func(c *gin.Context) { c.Set("is_admin", c.GetHeader("Role") == "admin") }, middleware.AdminMiddleware()), db, cfg)
	raw, fs := importFixture(t, "notify-review")
	changed, _ := importFixture(t, "other-review")
	send := func(admin bool, binary []byte, fields map[string]string, want int) map[string]any {
		t.Helper()
		var buf bytes.Buffer
		f := multipart.NewWriter(&buf)
		if binary != nil {
			p, e := f.CreateFormFile("file", "notify.ldplugin")
			if e != nil {
				t.Fatal(e)
			}
			p.Write(binary)
		} else {
			for _, i := range []struct{ k, name string }{{"file", "plugin.wasm"}, {"manifest", "manifest.json"}, {"admin_schema", "config.schema.json"}, {"user_schema", "user-config.schema.json"}} {
				p, e := f.CreateFormFile(i.k, i.name)
				if e != nil {
					t.Fatal(e)
				}
				p.Write(fs[i.name])
			}
		}
		for k, v := range fields {
			if e := f.WriteField(k, v); e != nil {
				t.Fatal(e)
			}
		}
		f.Close()
		req := httptest.NewRequest("POST", "/a/wasm-plugins", &buf)
		req.Header.Set("Content-Type", f.FormDataContentType())
		if admin {
			req.Header.Set("Role", "admin")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("wanted %d got %d: %s", want, w.Code, w.Body.String())
		}
		var data map[string]any
		json.Unmarshal(w.Body.Bytes(), &data)
		return data
	}
	count := func(model any, want int64) {
		t.Helper()
		var n int64
		if e := db.Model(model).Count(&n).Error; e != nil || n != want {
			t.Fatal(model, n, want, e)
		}
	}
	send(false, raw, nil, 403)
	get := func(b []byte) map[string]any {
		response := send(true, b, map[string]string{"import_action": "check-or-install"}, 428)
		if response["code"] != "plugin_import_review" {
			t.Fatal(response)
		}
		return response["review"].(map[string]any)
	}
	review := get(raw)
	h := fmt.Sprintf("%x", sha256.Sum256(raw))
	if review["digest"] != h || review["personal"] != true || review["admin_fields"].([]any)[0] != "label" || get(nil)["digest"] != h {
		t.Fatal(review)
	}
	manifest := review["manifest"].(map[string]any)
	if len(manifest["permissions"].(map[string]any)["http_write"].([]any)) != 2 {
		t.Fatal(review)
	}
	// Even a pre-review client cannot silently install a privileged package. A
	// different file cannot reuse the approval. A raw module uses canonical bytes.
	send(true, raw, nil, 428)
	send(true, raw, map[string]string{"review_digest": h}, 400)
	send(true, raw, map[string]string{"import_action": "confirm-review"}, 400)
	confirm := map[string]string{"import_action": "confirm-review", "review_digest": h}
	send(true, changed, confirm, 409)
	count(&wasmstore.PackageRecord{}, 0)
	send(true, nil, confirm, 201)
	count(&wasmstore.PackageRecord{}, 1)
	count(&wasmstore.HostGrant{}, 0)
	count(&wasmstore.HostConsent{}, 0)
	count(&wasmstore.HostValue{}, 0)
	var row wasmstore.PackageRecord
	if e := db.First(&row).Error; e != nil || row.Enabled || row.UserEnabled || row.Digest != h {
		t.Fatal(e)
	}
	send(true, raw, confirm, 409)
}

func TestFreeDNSRegistrarImportReceipt(t *testing.T) {
	db := newTestDB(t)
	cfg := testConfig()
	if err := db.AutoMigrate(&wasmstore.PackageRecord{}, &plugins.Record{}); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	RegisterAdminWasmRoutes(r.Group("/admin", func(c *gin.Context) { c.Set("is_admin", true) }, middleware.AdminMiddleware()), db, cfg)
	raw, err := os.ReadFile("../../plugins/wasmplugin/examples/backend-adapter/freedns.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	post := func(data []byte, ack string, status int) map[string]any {
		t.Helper()
		var buf bytes.Buffer
		f := multipart.NewWriter(&buf)
		p, err := f.CreateFormFile("file", "freedns-registrar-1.0.0.ldplugin")
		if err != nil {
			t.Fatal(err)
		}
		p.Write(data)
		if ack != "" {
			f.WriteField("import_action", "confirm-review")
			f.WriteField("review_digest", ack)
		} else {
			f.WriteField("import_action", "check-or-install")
		}
		f.Close()
		req := httptest.NewRequest("POST", "/admin/wasm-plugins", &buf)
		req.Header.Set("Content-Type", f.FormDataContentType())
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	count := func(m any, want int64) {
		t.Helper()
		var n int64
		if e := db.Model(m).Count(&n).Error; e != nil || n != want {
			t.Fatalf("count %d want %d: %v", n, want, e)
		}
	}
	checkCode := func(got map[string]any, want string) {
		t.Helper()
		if got["code"] != want {
			t.Fatal("unexpected response", got, want)
		}
	}
	x := post(raw, "", 428)
	checkCode(x, "plugin_import_review")
	review := x["review"].(map[string]any)
	if review["digest"] != digest || review["personal"] != false {
		t.Fatal(review)
	}
	spec := review["manifest"].(map[string]any)["backend"].(map[string]any)
	if spec["protocol"] != "freedns-v1" || spec["endpoints"].(map[string]any)["api"] != "https://dash.freedns.my/api.php" {
		t.Fatal(spec)
	}
	count(&wasmstore.PackageRecord{}, 0)
	count(&plugins.Record{}, 0)
	checkCode(post(raw, strings.Repeat("0", 64), 409), "plugin_review_changed")
	checkCode(post([]byte("broken archive"), "", 400), "plugin_package_invalid")
	id := review["manifest"].(map[string]any)["id"].(string)
	// A conflicting native registry entry must roll back WASM installation.
	if e := db.Create(&plugins.Record{ID: id, Manifest: "{}"}).Error; e != nil {
		t.Fatal(e)
	}
	checkCode(post(raw, digest, 409), "plugin_id_taken")
	count(&wasmstore.PackageRecord{}, 0)
	db.Delete(&plugins.Record{}, "id=?", id)
	got := post(raw, digest, 201)
	if got["id"] != id || got["digest"] != digest {
		t.Fatal(got)
	}
	checkCode(post(raw, digest, 409), "plugin_id_taken")
	count(&wasmstore.PackageRecord{}, 1)
	count(&plugins.Record{}, 1)
	var p wasmstore.PackageRecord
	if err := db.First(&p).Error; err != nil || p.Digest != digest || p.Enabled || p.UserEnabled {
		t.Fatal("installation not confirmed paused", err)
	}
}
