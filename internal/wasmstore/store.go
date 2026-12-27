// Package wasmstore keeps executable packages apart from native driver records.
// Config is write-only, scoped to the immutable bytes, actor and install scope.
// A package is never installed as a native provider or given its credentials.
package wasmstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/config"
	"opendomain/pkg/crypto"
	"opendomain/plugins"
	"opendomain/plugins/wasmplugin"
)

var (
	ErrMissing  = errors.New("该插件或配置不可用")
	ErrInvalid  = errors.New("插件包或配置不符合此版本的规范")
	ErrConflict = errors.New("该操作与当前插件状态冲突")
	ErrKey      = errors.New("插件加密配置不可用，请联系管理员")
	ErrBusy     = errors.New("插件工作区正忙，请稍后重试")
	ErrGuest    = errors.New("插件未返回有效的域名服务器")
)

func IsPluginError(err error) bool {
	return errors.Is(err, ErrMissing) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || errors.Is(err, ErrKey) || errors.Is(err, ErrBusy) || errors.Is(err, ErrGuest)
}

// Neither record type may be passed to an HTTP renderer.
type PackageRecord struct {
	ID              string    `gorm:"primaryKey;size:64" json:"-"`
	Digest          string    `json:"-"`
	Bundle          []byte    `json:"-"`
	Manifest        string    `json:"-"`
	AdminSchema     string    `json:"-"`
	UserSchema      string    `json:"-"`
	EncryptedConfig string    `json:"-"`
	Enabled         bool      `json:"-"`
	UserEnabled     bool      `json:"-"`
	CreatedAt       time.Time `json:"-"`
	UpdatedAt       time.Time `json:"-"`
}

func (PackageRecord) TableName() string { return "wasm_plugin_packages" }

type PersonalRecord struct {
	UserID          uint      `gorm:"primaryKey;autoIncrement:false" json:"-"`
	PluginID        string    `gorm:"primaryKey;size:64" json:"-"`
	EncryptedConfig string    `json:"-"`
	UpdatedAt       time.Time `json:"-"`
}

func (PersonalRecord) TableName() string { return "wasm_plugin_personal_configs" }

// List metadata is captured from the checked package at install. Lists never
// select the bundle or ciphertext. Empty lists encode as [], not null.
type View struct {
	Manifest    json.RawMessage `json:"manifest"`
	Digest      string          `json:"digest"`
	AdminSchema json.RawMessage `json:"admin_schema,omitempty"`
	UserSchema  json.RawMessage `json:"user_schema"`
	Enabled     bool            `json:"enabled"`
	UserEnabled bool            `json:"user_enabled"`
	Configured  bool            `json:"configured"`
}

const maxInstalled = 128

var (
	pluginID  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// Include package loading, validation and execution in the admission
	// budget; a slow guest cannot queue unlimited builds or allocate a copy of
	// a four-MiB archive for every waiting request.
	slots = make(chan struct{}, 4)
)

func Acquire() (func(), error) {
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	default:
		return nil, ErrBusy
	}
}
func hasSchema(s string) bool { return s != "" && s != "null" }
func digest(b []byte) string  { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func validID(id string) bool  { return pluginID.MatchString(id) && id != "local" }

func List(db *gorm.DB, user uint, administrative, canEncrypt bool) ([]View, error) {
	type summary struct {
		Manifest, Digest, AdminSchema, UserSchema string
		Enabled, UserEnabled, Configured          bool
	}
	q := db.Table("wasm_plugin_packages AS p")
	if administrative {
		q = q.Select("p.manifest, p.digest, p.admin_schema, p.user_schema, p.enabled, p.user_enabled, (p.encrypted_config <> '') AS configured")
	} else {
		if user == 0 {
			return nil, ErrMissing
		}
		q = q.Joins("LEFT JOIN wasm_plugin_personal_configs AS c ON c.plugin_id = p.id AND c.user_id = ?", user).
			Select("p.manifest, p.digest, p.user_schema, p.user_enabled, (c.plugin_id IS NOT NULL) AS configured").
			Where("p.user_enabled OR c.plugin_id IS NOT NULL")
	}
	var rows []summary
	if err := q.Order("p.id").Limit(maxInstalled + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) > maxInstalled {
		return nil, ErrConflict
	}
	out := make([]View, 0, len(rows))
	for _, r := range rows {
		if !json.Valid([]byte(r.Manifest)) || (hasSchema(r.UserSchema) && !json.Valid([]byte(r.UserSchema))) || (administrative && !json.Valid([]byte(r.AdminSchema))) {
			return nil, ErrInvalid
		}
		v := View{Manifest: json.RawMessage(r.Manifest), Digest: r.Digest, Enabled: r.Enabled, UserEnabled: r.UserEnabled, Configured: r.Configured}
		if hasSchema(r.UserSchema) {
			v.UserSchema = json.RawMessage(r.UserSchema)
		}
		if administrative {
			v.AdminSchema = json.RawMessage(r.AdminSchema)
		} else {
			v.Enabled = v.UserEnabled && v.Configured && canEncrypt
		}
		out = append(out, v)
	}
	return out, nil
}

// Install must be called behind Acquire; it never executes guest instructions.
func Install(db *gorm.DB, data []byte) (string, string, error) {
	if len(data) == 0 || len(data) > wasmplugin.MaxPackageSize {
		return "", "", ErrInvalid
	}
	p, err := wasmplugin.ParsePackage(data)
	if errors.Is(err, wasmplugin.ErrBusy) {
		return "", "", ErrBusy
	}
	if err != nil || !validID(p.Manifest.ID) {
		return "", "", ErrInvalid
	}
	manifest, err := json.Marshal(p.Manifest)
	if err != nil {
		return "", "", ErrInvalid
	}
	r := PackageRecord{ID: p.Manifest.ID, Digest: digest(data), Bundle: data, Manifest: string(manifest), AdminSchema: string(p.AdminSchema), UserSchema: string(p.UserSchema)}
	err = db.Transaction(func(tx *gorm.DB) error {
		// Serialize the registry size check across replicas; never overwrite an
		// artifact, its operator grants, or a personal configuration.
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("LOCK TABLE wasm_plugin_packages IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
		}
		var n int64
		if err := tx.Model(&PackageRecord{}).Count(&n).Error; err != nil {
			return err
		}
		if n >= maxInstalled {
			return ErrConflict
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&r)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrConflict
		}
		return nil
	})
	return r.ID, r.Digest, err
}

// Use UPDATE for changes and SHARE through the complete confirmed delegation so
// an admin disable, config edit or uninstall cannot race the final recheck.
func locked(tx *gorm.DB, id, strength string) (*PackageRecord, error) {
	if !validID(id) {
		return nil, ErrMissing
	}
	var r PackageRecord
	err := tx.Clauses(clause.Locking{Strength: strength}).Where("id = ?", id).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrMissing
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Keep only a small number of checked immutable modules. Each InvokeScoped
// still gets its own WASM instance; no linear memory/config/output is cached.
// A package with corrupted stored bytes must not hit its older cached module.
var checked struct {
	sync.Mutex
	items map[string]*wasmplugin.Package
	fifo  []string
}

func verified(r *PackageRecord) (*wasmplugin.Package, error) {
	if len(r.Bundle) > wasmplugin.MaxPackageSize || r.Digest != digest(r.Bundle) {
		return nil, ErrInvalid
	}
	checked.Lock()
	p := checked.items[r.Digest]
	checked.Unlock()
	if p != nil {
		if p.Manifest.ID != r.ID {
			return nil, ErrInvalid
		}
		return p, nil
	}
	p, err := wasmplugin.ParsePackage(r.Bundle)
	if errors.Is(err, wasmplugin.ErrBusy) {
		return nil, ErrBusy
	}
	if err != nil || p.Manifest.ID != r.ID {
		return nil, ErrInvalid
	}
	checked.Lock()
	defer checked.Unlock()
	if checked.items == nil {
		checked.items = make(map[string]*wasmplugin.Package)
	}
	if old := checked.items[r.Digest]; old != nil {
		return old, nil
	}
	if len(checked.fifo) >= 4 {
		delete(checked.items, checked.fifo[0])
		checked.fifo = checked.fifo[1:]
	}
	checked.items[r.Digest] = p
	checked.fifo = append(checked.fifo, r.Digest)
	return p, nil
}

func binding(id, hash, scope string, user uint) string {
	return fmt.Sprintf("lezi-wasm-v2\n%s\n%s\n%s\n%d\n", id, hash, scope, user)
}
func open(cfg *config.Config, r *PackageRecord, scope string, user uint, ct string) (json.RawMessage, error) {
	if cfg == nil || !plugins.CanEncrypt(cfg) {
		return nil, ErrKey
	}
	if ct == "" {
		return nil, ErrMissing
	}
	plain, err := crypto.Decrypt(ct, cfg.PluginEncryptionKey)
	prefix := binding(r.ID, r.Digest, scope, user)
	if err != nil || !strings.HasPrefix(plain, prefix) {
		return nil, ErrKey
	}
	value := json.RawMessage(plain[len(prefix):])
	if len(value) > wasmplugin.MaxConfigSize || !json.Valid(value) {
		return nil, ErrInvalid
	}
	return value, nil
}
func SaveConfig(tx *gorm.DB, cfg *config.Config, id, scope string, user uint, raw json.RawMessage) error {
	if cfg == nil || !plugins.CanEncrypt(cfg) {
		return ErrKey
	}
	if len(raw) == 0 || len(raw) > wasmplugin.MaxConfigSize {
		return ErrInvalid
	}
	if (scope != "user" || user == 0) && (scope != "admin" || user != 0) {
		return ErrInvalid
	}
	r, err := locked(tx, id, "UPDATE")
	if err != nil {
		return err
	}
	if scope == "user" && (!r.UserEnabled || !hasSchema(r.UserSchema)) {
		return ErrMissing
	}
	p, err := verified(r)
	if err != nil {
		return err
	}
	if p.ValidateConfig(scope, raw) != nil {
		return ErrInvalid
	}
	cipher, err := crypto.Encrypt(binding(id, r.Digest, scope, user)+string(raw), cfg.PluginEncryptionKey)
	if err != nil {
		return ErrKey
	}
	if scope == "admin" {
		return tx.Model(r).Update("encrypted_config", cipher).Error
	}
	row := PersonalRecord{PluginID: id, UserID: user, EncryptedConfig: cipher}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}, {Name: "plugin_id"}}, DoUpdates: clause.AssignmentColumns([]string{"encrypted_config", "updated_at"})}).Create(&row).Error
}
func SetState(tx *gorm.DB, cfg *config.Config, id string, enabled, personal *bool) error {
	if enabled == nil && personal == nil {
		return ErrInvalid
	}
	r, err := locked(tx, id, "UPDATE")
	if err != nil {
		return err
	}
	change := map[string]any{}
	if enabled != nil {
		if *enabled {
			v, err := open(cfg, r, "admin", 0, r.EncryptedConfig)
			if err != nil {
				return err
			}
			p, err := verified(r)
			if err != nil {
				return err
			}
			if p.ValidateConfig("admin", v) != nil {
				return ErrInvalid
			}
		}
		change["enabled"] = *enabled
	}
	if personal != nil {
		if *personal {
			if !hasSchema(r.UserSchema) {
				return ErrInvalid
			}
			if cfg == nil || !plugins.CanEncrypt(cfg) {
				return ErrKey
			}
		}
		change["user_enabled"] = *personal
	}
	return tx.Model(r).Updates(change).Error
}
func RemovePersonal(tx *gorm.DB, id string, user uint) error {
	if user == 0 {
		return ErrMissing
	}
	if _, err := locked(tx.Select("id"), id, "UPDATE"); err != nil {
		return err
	}
	return tx.Where("user_id = ? AND plugin_id = ?", user, id).Delete(&PersonalRecord{}).Error
}
func Uninstall(tx *gorm.DB, id string) error {
	r, err := locked(tx.Select("id", "enabled", "user_enabled"), id, "UPDATE")
	if err != nil {
		return err
	}
	if r.Enabled || r.UserEnabled {
		return ErrConflict
	}
	var n int64
	if err := tx.Model(&PersonalRecord{}).Where("plugin_id = ?", id).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return ErrConflict
	}
	return tx.Delete(r).Error
}

// ValidHost is deliberately stricter than the legacy manually entered NS
// field. It accepts DNS names only (never URLs, addresses, ports or localhost).
func ValidHost(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") || net.ParseIP(s) != nil || strings.HasSuffix(s, ".localhost") {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !hostLabel.MatchString(part) {
			return false
		}
	}
	return true
}

// Read-only compute, no network or DNS writes. Caller provides a transaction
// and holds the execution slot; only callers at the domain layer can apply NS.
func Resolve(ctx context.Context, tx *gorm.DB, cfg *config.Config, id, scope string, user uint, domain string, test bool) ([]string, error) {
	if !ValidHost(domain) || (scope != "user" || user == 0 || test) && (scope != "admin" || user != 0) {
		return nil, ErrInvalid
	}
	r, err := locked(tx, id, "SHARE")
	if err != nil {
		return nil, err
	}
	var ct string
	if scope == "user" {
		if !r.UserEnabled || !hasSchema(r.UserSchema) {
			return nil, ErrMissing
		}
		var row PersonalRecord
		err = tx.Select("encrypted_config").Where("plugin_id = ? AND user_id = ?", id, user).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMissing
		}
		if err != nil {
			return nil, err
		}
		ct = row.EncryptedConfig
	} else {
		if !test && !r.Enabled {
			return nil, ErrMissing
		}
		ct = r.EncryptedConfig
	}
	data, err := open(cfg, r, scope, user, ct)
	if err != nil {
		return nil, err
	}
	p, err := verified(r)
	if err != nil {
		return nil, err
	}
	if p.ValidateConfig(scope, data) != nil {
		return nil, ErrInvalid
	}
	input, _ := json.Marshal(map[string]string{"domain": domain})
	output, err := wasmplugin.InvokeScoped(ctx, p, scope, "resolve_nameservers", data, input)
	if errors.Is(err, wasmplugin.ErrBusy) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, ErrGuest
	}
	return nameservers(output)
}
func nameservers(raw []byte) ([]string, error) {
	if len(raw) == 0 || len(raw) > 4096 {
		return nil, ErrGuest
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var out struct {
		NS []string `json:"nameservers"`
	}
	if err := dec.Decode(&out); err != nil || dec.Decode(new(any)) != io.EOF || len(out.NS) < 2 || len(out.NS) > 8 {
		return nil, ErrGuest
	}
	seen := map[string]bool{}
	for i, s := range out.NS {
		n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
		if !ValidHost(n) || seen[n] {
			return nil, ErrGuest
		}
		seen[n] = true
		out.NS[i] = n
	}
	return out.NS, nil
}
