package wasmstore

import (
	"errors"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"opendomain/internal/models"
	"opendomain/plugins"
	"os"
	"testing"
)

func TestBackendUploadCreatesOnlyApprovedPausedBinding(t *testing.T) {
	db, e := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	sql, _ := db.DB()
	defer sql.Close()
	sql.SetMaxOpenConns(1)
	if e = db.AutoMigrate(&PackageRecord{}, &PersonalRecord{}, &HostGrant{}, &HostConsent{}, &HostValue{}, &plugins.Record{}, &models.RootDomain{}); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile("../../plugins/wasmplugin/examples/backend-adapter/registrar.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	_, _, err := Install(db, raw)
	var review *ImportReview
	if !errors.As(err, &review) || review.Manifest.Backend == nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&plugins.Record{}).Count(&n)
	if n != 0 {
		t.Fatal("unreviewed native binding")
	}
	id, hash, e := Install(db, raw, review.Digest)
	if e != nil || hash != review.Digest || id != "demo-registrar" {
		t.Fatal(e)
	}
	var row plugins.Record
	if e = db.First(&row, "id = ?", id).Error; e != nil || row.Enabled || row.EncryptedKey != "" {
		t.Fatal("install not paused", e)
	}
	if e = db.Transaction(func(tx *gorm.DB) error { return Uninstall(tx, id) }); e != nil {
		t.Fatal(e)
	}
	db.Model(&plugins.Record{}).Count(&n)
	if n != 0 {
		t.Fatal("orphaned binding")
	}
}
