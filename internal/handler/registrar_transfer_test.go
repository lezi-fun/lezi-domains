package handler

import (
	"crypto/sha256"
	"fmt"
	"github.com/gin-gonic/gin"
	"opendomain/internal/models"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
	"os"
	"testing"
)

func TestRegistrarAccountTransferRequiresUpstreamSupport(t *testing.T) {
	r, db, cfg := pluginTest(t)
	raw, e := os.ReadFile("../../plugins/wasmplugin/examples/backend-adapter/registrar.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	pkg, e := wasmplugin.ParsePackage(raw)
	if e != nil {
		t.Fatal(e)
	}
	if e = plugins.BindBackend(db, pkg.Manifest, fmt.Sprintf("%x", sha256.Sum256(raw))); e != nil {
		t.Fatal(e)
	}
	alice := createTestUser(t, db, "holder@unit.test", true)
	other := createTestUser(t, db, "recipient@unit.test", true)
	h := NewDomainHandler(db, cfg)
	r.POST("/move/:id", withUser(alice.ID), h.TransferDomain)
	r.GET("/owned", withUser(alice.ID), h.ListMyDomains)
	type sample struct {
		id   uint
		want int
	}
	cases := map[string]sample{}
	for _, p := range []string{"local", "noxc", pkg.Manifest.ID, "missing"} {
		root := models.RootDomain{Domain: p + ".example.test", Provider: p}
		if e = db.Create(&root).Error; e != nil {
			t.Fatal(e)
		}
		d := models.Domain{UserID: alice.ID, FullDomain: "alpha." + root.Domain, Subdomain: "alpha", RootDomainID: root.ID, Status: "active"}
		if e = db.Create(&d).Error; e != nil {
			t.Fatal(e)
		}
		want := 200
		if p == pkg.Manifest.ID || p == "missing" {
			want = 409
		}
		cases[d.FullDomain] = sample{d.ID, want}
	}
	code, result := doJSON(r, "GET", "/owned", nil)
	if code != 200 {
		t.Fatal(code, result)
	}
	for _, row := range result["domains"].([]any) {
		dom := row.(map[string]any)
		if dom["can_transfer"] != (cases[dom["full_domain"].(string)].want == 200) {
			t.Fatalf("wrong advertised transfer capability for %v: %v", dom["full_domain"], dom["can_transfer"])
		}
	}
	for name, c := range cases {
		code, body := doJSON(r, "POST", fmt.Sprintf("/move/%d", c.id), gin.H{"target": other.Email})
		if code != c.want {
			t.Fatalf("%s: got %d: %v", name, code, body)
		}
		var saved models.Domain
		if e = db.First(&saved, c.id).Error; e != nil {
			t.Fatal(e)
		}
		if (saved.UserID == other.ID) != (c.want == 200) {
			t.Fatalf("unexpected ownership after transfer: %s", name)
		}
	}
}
