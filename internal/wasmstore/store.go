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
	"sort"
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
	// Import rejections are explicit and do not indicate an unconfirmed write.
	ErrImportID       = fmt.Errorf("%w: plugin ID already in use", ErrConflict)
	ErrImportDigest   = fmt.Errorf("%w: reviewed bytes changed", ErrConflict)
	ErrImportCapacity = fmt.Errorf("%w: package registry capacity reached", ErrConflict)
	ErrImportMetadata = fmt.Errorf("%w: provider metadata rejected", ErrInvalid)
	ErrModule         = errors.New("WASM 文件未通过 Lezi ABI 或沙箱限制校验")
	ErrMissing        = errors.New("该插件或配置不可用")
	ErrInvalid        = errors.New("插件包或配置不符合此版本的规范")
	ErrConflict       = errors.New("该操作与当前插件状态冲突")
	ErrKey            = errors.New("插件加密配置不可用，请联系管理员")
	ErrBusy           = errors.New("插件工作区正忙，请稍后重试")
	ErrGuest          = errors.New("插件未返回有效的域名服务器")
	ErrTask           = errors.New("插件任务未返回有效结果")
)

func IsPluginError(err error) bool {
	return errors.Is(err, ErrMissing) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || errors.Is(err, ErrKey) || errors.Is(err, ErrBusy) || errors.Is(err, ErrGuest) || errors.Is(err, ErrTask) || errors.Is(err, ErrDenied)
}

// Neither record type may be passed to an HTTP renderer.
type PackageRecord struct {
	ID              string    `gorm:"primaryKey;size:64" json:"-"`
	Digest          string    `json:"-"`
	Bundle          []byte    `json:"-"`
	IconOverride    string    `json:"-"`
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
	IconOverride     string          `json:"icon_override,omitempty"`
	Manifest         json.RawMessage `json:"manifest"`
	Digest           string          `json:"digest"`
	AdminSchema      json.RawMessage `json:"admin_schema,omitempty"`
	UserSchema       json.RawMessage `json:"user_schema"`
	Enabled          bool            `json:"enabled"`
	UserEnabled      bool            `json:"user_enabled"`
	Configured       bool            `json:"configured"`
	HostAdminGranted bool            `json:"host_admin_granted,omitempty"`
	HostUserGranted  bool            `json:"host_user_granted,omitempty"`
	HostConsented    bool            `json:"host_consented,omitempty"`
}

const maxInstalled = 128

// Keep the original worst-case registry byte budget across all installed packages.
const maxRegistryBytes = 512 << 20

var (
	pluginID  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// Include package loading, validation and execution in the admission
	// budget; a slow guest cannot queue unlimited builds or allocate a copy of
	// a bounded archive for every waiting request.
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
		Manifest, Digest, AdminSchema, UserSchema, IconOverride string
		Enabled, UserEnabled, Configured                        bool
	}
	q := db.Table("wasm_plugin_packages AS p")
	if administrative {
		q = q.Select("p.icon_override, p.manifest, p.digest, p.admin_schema, p.user_schema, p.enabled, p.user_enabled, (p.encrypted_config <> '') AS configured")
	} else {
		if user == 0 {
			return nil, ErrMissing
		}
		q = q.Joins("LEFT JOIN wasm_plugin_personal_configs AS c ON c.plugin_id = p.id AND c.user_id = ?", user).
			Select("p.icon_override, p.manifest, p.digest, p.user_schema, p.user_enabled, (c.plugin_id IS NOT NULL) AS configured").
			Where("p.user_enabled OR c.plugin_id IS NOT NULL OR EXISTS (SELECT 1 FROM wasm_plugin_host_consents AS hc WHERE hc.plugin_id = p.id AND hc.user_id = ?) OR EXISTS (SELECT 1 FROM wasm_plugin_host_values AS hv WHERE hv.plugin_id = p.id AND hv.scope = ? AND hv.actor_id = ?)", user, "user", user)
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
		v := View{IconOverride: r.IconOverride, Manifest: json.RawMessage(r.Manifest), Digest: r.Digest, Enabled: r.Enabled, UserEnabled: r.UserEnabled, Configured: r.Configured}
		if hasSchema(r.UserSchema) {
			v.UserSchema = json.RawMessage(r.UserSchema)
		}
		if administrative {
			v.AdminSchema = json.RawMessage(r.AdminSchema)
		} else {
			v.Enabled = v.UserEnabled && v.Configured && canEncrypt
		}
		var meta wasmplugin.Manifest
		if json.Unmarshal(v.Manifest, &meta) != nil {
			return nil, ErrInvalid
		}
		if requiresHostReview(meta) {
			granted, err := hasGrant(db, meta.ID, v.Digest, "user")
			if err != nil {
				return nil, err
			}
			v.HostUserGranted = granted
			if administrative {
				granted, err = hasGrant(db, meta.ID, v.Digest, "admin")
				if err != nil {
					return nil, err
				}
				v.HostAdminGranted = granted
			} else {
				consented, err := hasConsent(db, meta.ID, v.Digest, user)
				if err != nil {
					return nil, err
				}
				v.HostConsented = consented
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// Display metadata is never part of the module digest or its grants.
func SetIcon(tx *gorm.DB, id, hash string, icon plugins.DisplayIcon) error {
	var r PackageRecord
	if !validID(id) || len(hash) != 64 {
		return ErrInvalid
	}
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "digest", "manifest").Where("id = ?", id).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrMissing
	}
	if err != nil {
		return err
	}
	if r.Digest != hash {
		return ErrConflict
	}
	var m wasmplugin.Manifest
	if json.Unmarshal([]byte(r.Manifest), &m) != nil {
		return ErrInvalid
	}
	for _, capability := range m.Capabilities {
		if capability == "dns.nameservers" {
			return tx.Model(&r).UpdateColumn("icon_override", icon.Value()).Error
		}
	}
	return ErrInvalid
}

// ImportReview is produced only from the validated package bytes. No settings
// values, package bytes, registry rows, grants or execution are created here.
type ImportReview struct {
	AdminSecrets []string            `json:"admin_secrets,omitempty"`
	UserSecrets  []string            `json:"user_secrets,omitempty"`
	Manifest     wasmplugin.Manifest `json:"manifest"`
	Digest       string              `json:"digest"`
	AdminFields  []string            `json:"admin_fields"`
	UserFields   []string            `json:"user_fields"`
	Personal     bool                `json:"personal"`
}

func (*ImportReview) Error() string { return "plugin permissions must be reviewed before import" }
func configFieldNames(raw json.RawMessage) []string {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(raw, &schema) // already schema-validated by ParsePackage
	out := make([]string, 0, len(schema.Properties))
	for k := range schema.Properties {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Install must be called behind Acquire. A privileged installation explicitly
// acknowledges the digest of the exact (canonical-packed for raw WASM) bytes.
func Install(db *gorm.DB, data []byte, acknowledgement ...string) (string, string, error) {
	if len(data) == 0 || len(data) > wasmplugin.MaxPackageSize {
		return "", "", ErrInvalid
	}
	p, err := wasmplugin.ParsePackage(data)
	if errors.Is(err, wasmplugin.ErrBusy) {
		return "", "", ErrBusy
	}
	if errors.Is(err, wasmplugin.ErrModule) {
		return "", "", ErrModule
	}
	if err != nil || !validID(p.Manifest.ID) {
		return "", "", ErrInvalid
	}
	hash := digest(data)
	var approved string
	if len(acknowledgement) > 1 {
		return "", "", ErrInvalid
	}
	if len(acknowledgement) == 1 {
		approved = acknowledgement[0]
	}
	if approved != "" && approved != hash {
		return "", "", ErrImportDigest
	}
	if (p.HostPermissions().Any() || p.Manifest.Backend != nil) && approved == "" {
		return "", "", &ImportReview{
			Manifest: p.Manifest, Digest: hash, Personal: p.UserSchema != nil,
			AdminFields: configFieldNames(p.AdminSchema), UserFields: configFieldNames(p.UserSchema),
			AdminSecrets: p.SecretKeys("admin"), UserSecrets: p.SecretKeys("user"),
		}
	}
	manifest, err := json.Marshal(p.Manifest)
	if err != nil {
		return "", "", ErrInvalid
	}
	r := PackageRecord{ID: p.Manifest.ID, Digest: hash, Bundle: data, Manifest: string(manifest), AdminSchema: string(p.AdminSchema), UserSchema: string(p.UserSchema)}
	err = db.Transaction(func(tx *gorm.DB) error {
		// Serialize the registry size check across replicas; never overwrite an
		// artifact, its operator grants, or a personal configuration.
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("LOCK TABLE wasm_plugin_packages IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
		}
		var total struct{ Packages, Bytes int64 }
		if err := tx.Model(&PackageRecord{}).Select("count(*) AS packages, coalesce(sum(length(bundle)), 0) AS bytes").Scan(&total).Error; err != nil {
			return err
		}
		if total.Packages >= maxInstalled || total.Bytes+int64(len(data)) > maxRegistryBytes {
			return ErrImportCapacity
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&r)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrImportID
		}
		if p.Manifest.Backend != nil {
			// Binding and immutable WASM insertion share the transaction. A
			// native ID collision is a known rejection, not a 500/unknown write.
			err := plugins.BindBackend(tx, p.Manifest, hash)
			switch {
			case errors.Is(err, plugins.ErrDuplicate):
				return ErrImportID
			case errors.Is(err, plugins.ErrSettings):
				return ErrImportMetadata
			default:
				return err
			}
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
	bytes int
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
	const cacheBytes = 8 << 20 // the previous 4 × 2 MiB module-byte budget
	size := p.ResidentModuleBytes()
	if size > cacheBytes {
		return p, nil
	}
	for len(checked.fifo) > 0 && (len(checked.fifo) >= 4 || checked.bytes+size > cacheBytes) {
		checked.bytes -= checked.items[checked.fifo[0]].ResidentModuleBytes()
		delete(checked.items, checked.fifo[0])
		checked.fifo = checked.fifo[1:]
	}
	checked.bytes += size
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
	return SaveConfigForDigest(tx, cfg, id, scope, user, raw, "")
}

func SaveConfigForDigest(tx *gorm.DB, cfg *config.Config, id, scope string, user uint, raw json.RawMessage, digest string) error {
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
	// A stale form must not hand a key to a different package reusing an ID.
	// Legacy configs without secret fields still accept the old request shape.
	if (digest != "" && digest != r.Digest) || (digest == "" && len(p.SecretKeys(scope)) > 0) {
		return ErrConflict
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
	var meta wasmplugin.Manifest
	if json.Unmarshal([]byte(r.Manifest), &meta) != nil || meta.Backend != nil {
		return ErrInvalid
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
	r, err := locked(tx.Select("id", "user_enabled"), id, "UPDATE")
	if err != nil {
		return err
	}
	visible, err := personalVisible(tx, r, user)
	if err != nil {
		return err
	}
	if !visible {
		return ErrMissing
	}
	if err := removeHostPersonal(tx, id, user); err != nil {
		return err
	}
	return tx.Where("user_id = ? AND plugin_id = ?", user, id).Delete(&PersonalRecord{}).Error
}
func Uninstall(tx *gorm.DB, id string) error {
	r, err := locked(tx.Select("id", "digest", "manifest", "enabled", "user_enabled"), id, "UPDATE")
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
	var meta wasmplugin.Manifest
	if json.Unmarshal([]byte(r.Manifest), &meta) != nil {
		return ErrInvalid
	}
	if meta.Backend != nil && len(meta.Capabilities) != 1 {
		return ErrInvalid
	}
	if meta.Backend != nil && meta.Capabilities[0] == wasmplugin.BackendPayment {
		// Disabled versions with no history can be removed in this transaction. The
		// composite package FK and attempt FK remain the final concurrency guards.
		var inUse int64
		if e := tx.Table("adapter_merchants AS m").Where("m.plugin_id=? AND (m.enabled OR EXISTS (SELECT 1 FROM adapter_attempts a WHERE a.method_id=m.id))", r.ID).Count(&inUse).Error; e != nil {
			return e
		}
		if inUse != 0 {
			return ErrBusy
		}
		if e := tx.Exec("DELETE FROM adapter_merchants WHERE plugin_id=? AND NOT enabled", r.ID).Error; e != nil {
			return e
		}
	}
	if meta.Backend != nil && (meta.Capabilities[0] == wasmplugin.BackendRegistrar || meta.Capabilities[0] == wasmplugin.BackendOAuth) {
		if e := plugins.UnbindBackend(tx, r.ID, r.Digest); e != nil {
			return e
		}
	}
	if err := removeHostAll(tx, id); err != nil {
		return err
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

// Read-only computation. Only handlers that verified and locked an owned
// zone may supply a ZoneContext. An admin's arbitrary test name is not proof.
func Resolve(ctx context.Context, tx *gorm.DB, cfg *config.Config, id, scope string, user uint, domain string, test bool) ([]string, error) {
	return ResolveBound(ctx, tx, cfg, id, scope, user, domain, test, nil)
}
func ResolveBound(ctx context.Context, tx *gorm.DB, cfg *config.Config, id, scope string, actor uint, domain string, test bool, zone *ZoneContext, values ...json.RawMessage) ([]string, error) {
	if !ValidHost(domain) || (scope != "admin" && (scope != "user" || actor == 0 || test)) || (zone != nil && (!zone.valid() || zone.Domain != domain)) {
		return nil, ErrInvalid
	}
	r, err := locked(tx, id, "SHARE")
	if err != nil {
		return nil, err
	}
	if scope == "user" && (!r.UserEnabled || !hasSchema(r.UserSchema)) {
		return nil, ErrMissing
	}
	p, err := verified(r)
	if err != nil {
		return nil, err
	}
	if !p.HasCapability("dns.nameservers") {
		return nil, ErrInvalid
	}
	if needsHostReview(p) && actor == 0 {
		return nil, ErrDenied
	}
	data, err := invocationConfig(tx, cfg, r, p, scope, actor, test)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{"domain": domain}
	if len(values) > 1 {
		return nil, ErrInvalid
	}
	if len(values) == 1 && len(values[0]) > 0 {
		fields["domain_input"] = values[0]
	}
	input, err := json.Marshal(fields)
	if err != nil {
		return nil, ErrInvalid
	}
	output, _, err := execute(ctx, tx, cfg, r, p, scope, "resolve_nameservers", actor, zone, data, input)
	if err != nil {
		return nil, err
	}
	return nameservers(output)
}
func invocationConfig(tx *gorm.DB, cfg *config.Config, r *PackageRecord, p *wasmplugin.Package, scope string, actor uint, test bool) (json.RawMessage, error) {
	var ct string
	user := actor
	if scope == "user" {
		if actor == 0 || !r.UserEnabled || !hasSchema(r.UserSchema) {
			return nil, ErrMissing
		}
		var row PersonalRecord
		err := tx.Select("encrypted_config").Where("plugin_id = ? AND user_id = ?", r.ID, actor).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMissing
		}
		if err != nil {
			return nil, err
		}
		ct = row.EncryptedConfig
	} else if scope == "admin" {
		if !test && !r.Enabled {
			return nil, ErrMissing
		}
		user = 0
		ct = r.EncryptedConfig
	} else {
		return nil, ErrInvalid
	}
	data, err := open(cfg, r, scope, user, ct)
	if err != nil {
		return nil, err
	}
	if p.ValidateConfig(scope, data) != nil {
		return nil, ErrInvalid
	}
	return data, nil
}

func Run(ctx context.Context, tx *gorm.DB, cfg *config.Config, id, hash, scope string, actor uint, zone *ZoneContext, confirmExternalWrite bool) (string, error) {
	if actor == 0 || (scope != "admin" && scope != "user") || (zone != nil && !zone.valid()) {
		return "", ErrInvalid
	}
	// Serializes storage staging and commit with any simultaneous run or
	// privilege change, following domain > package lock order.
	r, err := locked(tx, id, "UPDATE")
	if err != nil {
		return "", err
	}
	if scope == "user" && (!r.UserEnabled || !hasSchema(r.UserSchema)) {
		return "", ErrMissing
	}
	if hash != r.Digest {
		return "", ErrConflict
	}
	p, err := verified(r)
	if err != nil {
		return "", err
	}
	if !p.HasCapability("plugin.task") {
		return "", ErrInvalid
	}
	// Visibility, enabled/config state and both scope checks still apply. This
	// additional bit distinguishes an explicit write-capable manual run from
	// compatible 2.1 scripts that just post a digest to a previously read-only task.
	if len(p.HostPermissions().HTTPWrite) > 0 && !confirmExternalWrite {
		return "", ErrDenied
	}
	data, err := invocationConfig(tx, cfg, r, p, scope, actor, false)
	if err != nil {
		return "", err
	}
	in := map[string]string{}
	if zone != nil {
		in["domain"] = zone.Domain
	}
	input, _ := json.Marshal(in)
	output, h, err := execute(ctx, tx, cfg, r, p, scope, "run", actor, zone, data, input)
	if errors.Is(err, ErrGuest) {
		return "", ErrTask
	}
	if err != nil {
		return "", err
	}
	var message string
	if len(output) > 4096 || !exactParams(output, map[string]*string{"message": &message}) || len(message) > 2048 {
		if h != nil && h.writeAttempted {
			return "", ErrExternalUnknown
		}
		return "", ErrTask
	}
	if h == nil {
		return "", ErrDenied
	}
	if err := h.commit(ctx); err != nil {
		if h.writeAttempted {
			return "", ErrExternalUnknown
		}
		return "", err
	}
	return message, nil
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
