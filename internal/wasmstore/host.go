// The explicit host privilege boundary. Installed packages are immutable; every
// approval, consent and data row is bound to an exact digest and execution
// scope. No host callback can obtain the operator's application credentials.
package wasmstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"opendomain/internal/config"
	"opendomain/internal/wasmhost"
	"opendomain/pkg/crypto"
	"opendomain/plugins/wasmplugin"
)

var ErrExternalUnknown = errors.New("外部服务可能已处理请求，请先核对，不要自动重试")

var ErrDenied = errors.New("插件所需宿主权限尚未批准，或个人授权已撤回")

type HostGrant struct {
	PluginID  string    `gorm:"primaryKey;size:64" json:"-"`
	Scope     string    `gorm:"primaryKey;size:8" json:"-"`
	Digest    string    `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

func (HostGrant) TableName() string { return "wasm_plugin_host_grants" }

type HostConsent struct {
	PluginID  string    `gorm:"primaryKey;size:64" json:"-"`
	UserID    uint      `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Digest    string    `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

func (HostConsent) TableName() string { return "wasm_plugin_host_consents" }

type HostValue struct {
	PluginID   string    `gorm:"primaryKey;size:64" json:"-"`
	Digest     string    `gorm:"primaryKey;size:64" json:"-"`
	Scope      string    `gorm:"primaryKey;size:8" json:"-"`
	ActorID    uint      `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Key        string    `gorm:"primaryKey;size:64" json:"-"`
	Ciphertext string    `json:"-"`
	UpdatedAt  time.Time `json:"-"`
}

func (HostValue) TableName() string { return "wasm_plugin_host_values" }

type ZoneContext struct {
	Domain string `json:"domain"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

func (z *ZoneContext) valid() bool {
	return z != nil && ValidHost(z.Domain) && z.Status == "active" && (z.Kind == "registered" || z.Kind == "external")
}

func requiresHostReview(m wasmplugin.Manifest) bool {
	p := m.Permissions
	if p.Any() {
		return true
	}
	for _, c := range m.Capabilities {
		if c == "plugin.task" {
			return true
		}
	}
	return false
}

func needsHostReview(p *wasmplugin.Package) bool {
	perms := p.HostPermissions()
	return p.HasCapability("plugin.task") || perms.Any()
}
func hasGrant(tx *gorm.DB, id, hash, scope string) (bool, error) {
	var n int64
	err := tx.Model(&HostGrant{}).Where("plugin_id = ? AND digest = ? AND scope = ?", id, hash, scope).Count(&n).Error
	return n == 1, err
}
func hasConsent(tx *gorm.DB, id, hash string, user uint) (bool, error) {
	var n int64
	err := tx.Model(&HostConsent{}).Where("plugin_id = ? AND digest = ? AND user_id = ?", id, hash, user).Count(&n).Error
	return n == 1, err
}
func SetHostGrant(tx *gorm.DB, id, hash, scope string, allow bool) error {
	if scope != "admin" && scope != "user" {
		return ErrInvalid
	}
	r, err := locked(tx, id, "UPDATE")
	if err != nil {
		return err
	}
	if hash != r.Digest {
		return ErrConflict
	}
	p, err := verified(r)
	if err != nil {
		return err
	}
	if !needsHostReview(p) || (scope == "user" && !hasSchema(r.UserSchema)) {
		return ErrInvalid
	}
	if !allow {
		if err := tx.Where("plugin_id = ? AND scope = ?", id, scope).Delete(&HostGrant{}).Error; err != nil {
			return err
		}
		// Reapproval after a site-level user-scope revoke must also require each
		// person to consent again. The bounded private storage is intentionally kept.
		if scope == "user" {
			return tx.Where("plugin_id = ?", id).Delete(&HostConsent{}).Error
		}
		return nil
	}
	row := HostGrant{PluginID: id, Scope: scope, Digest: hash}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "plugin_id"}, {Name: "scope"}}, DoUpdates: clause.AssignmentColumns([]string{"digest", "updated_at"})}).Create(&row).Error
}

// Privileged member route calls must not reveal a disabled, hidden package
// merely because an attacker guessed its ID or submitted a stale digest.
func personalVisible(tx *gorm.DB, r *PackageRecord, user uint) (bool, error) {
	if r.UserEnabled {
		return true, nil
	}
	var count int64
	err := tx.Raw("SELECT (SELECT count(*) FROM wasm_plugin_personal_configs WHERE plugin_id = ? AND user_id = ?) + (SELECT count(*) FROM wasm_plugin_host_consents WHERE plugin_id = ? AND user_id = ?) + (SELECT count(*) FROM wasm_plugin_host_values WHERE plugin_id = ? AND scope = 'user' AND actor_id = ?)", r.ID, user, r.ID, user, r.ID, user).Scan(&count).Error
	return count > 0, err
}

func SetHostConsent(tx *gorm.DB, id, hash string, user uint, consent bool) error {
	if user == 0 {
		return ErrMissing
	}
	r, err := locked(tx, id, "UPDATE")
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
	if hash != r.Digest {
		return ErrConflict
	}
	// A member can always discard existing consent even after a scope is
	// disabled. Do not allow ordinary members to enumerate hidden packages.
	if !consent {
		return tx.Where("plugin_id = ? AND user_id = ?", id, user).Delete(&HostConsent{}).Error
	}
	if !r.UserEnabled || !hasSchema(r.UserSchema) {
		return ErrMissing
	}
	p, err := verified(r)
	if err != nil {
		return err
	}
	if !needsHostReview(p) {
		return ErrInvalid
	}
	granted, err := hasGrant(tx, id, hash, "user")
	if err != nil {
		return err
	}
	if !granted {
		return ErrDenied
	}
	row := HostConsent{PluginID: id, UserID: user, Digest: hash}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "plugin_id"}, {Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"digest", "updated_at"})}).Create(&row).Error
}

func removeHostPersonal(tx *gorm.DB, id string, user uint) error {
	if err := tx.Where("plugin_id = ? AND user_id = ?", id, user).Delete(&HostConsent{}).Error; err != nil {
		return err
	}
	return tx.Where("plugin_id = ? AND scope = ? AND actor_id = ?", id, "user", user).Delete(&HostValue{}).Error
}
func removeHostAll(tx *gorm.DB, id string) error {
	if err := tx.Where("plugin_id = ?", id).Delete(&HostConsent{}).Error; err != nil {
		return err
	}
	if err := tx.Where("plugin_id = ?", id).Delete(&HostValue{}).Error; err != nil {
		return err
	}
	return tx.Where("plugin_id = ?", id).Delete(&HostGrant{}).Error
}

// A bounded process-local rate budget complements the global four slots,
// runtime memory/call/deadline limits and HTTP broker. It cannot authorize an
// operation. Every replica has its own budget, so deploy a gateway limit too.
type rateKey struct {
	actor     uint
	id, scope string
}
type rateEntry struct {
	minute int64
	count  uint8
}

var hostRates struct {
	sync.Mutex
	entries map[rateKey]rateEntry
}

func allowHostRate(actor uint, id, scope string) bool {
	const capActors = 4096
	key := rateKey{actor, id, scope}
	now := time.Now().Unix() / 60
	hostRates.Lock()
	defer hostRates.Unlock()
	if hostRates.entries == nil {
		hostRates.entries = make(map[rateKey]rateEntry)
	}
	e := hostRates.entries[key]
	if e.minute != now {
		if len(hostRates.entries) >= capActors {
			for k, v := range hostRates.entries {
				if v.minute != now {
					delete(hostRates.entries, k)
				}
			}
			if len(hostRates.entries) >= capActors {
				return false
			}
		}
		e = rateEntry{minute: now}
	}
	if e.count >= 16 {
		return false
	}
	e.count++
	hostRates.entries[key] = e
	return true
}

type hostInvocation struct {
	tx                      *gorm.DB
	cfg                     *config.Config
	id, hash, scope, action string
	actor                   uint
	zone                    *ZoneContext
	perms                   wasmplugin.Permissions
	values                  map[string]HostValue
	staged                  map[string]string
	failed                  error
	writeAttempted          bool
	secrets                 wasmplugin.SecretValues
	request                 func(context.Context, wasmplugin.Permissions, string, json.RawMessage, string) (json.RawMessage, error)
}

func newHostInvocation(tx *gorm.DB, cfg *config.Config, r *PackageRecord, p *wasmplugin.Package, scope, action string, actor uint, z *ZoneContext, data json.RawMessage) (*hostInvocation, error) {
	if !needsHostReview(p) {
		return nil, nil
	}
	if actor == 0 {
		return nil, ErrDenied
	}
	granted, err := hasGrant(tx, r.ID, r.Digest, scope)
	if err != nil {
		return nil, err
	}
	if !granted {
		return nil, ErrDenied
	}
	if scope == "user" {
		consent, err := hasConsent(tx, r.ID, r.Digest, actor)
		if err != nil {
			return nil, err
		}
		if !consent {
			return nil, ErrDenied
		}
	}
	if !allowHostRate(actor, r.ID, scope) {
		return nil, ErrBusy
	}
	perms := p.HostPermissions()
	// invocationConfig decrypted the data for this plugin, digest, scope
	// and owner. Bind only those fields after grant and consent checks.
	var secrets wasmplugin.SecretValues
	if perms.Secrets || perms.Authorization {
		secrets, err = p.BindSecrets(scope, data)
		if err != nil {
			return nil, ErrInvalid
		}
	}
	return &hostInvocation{secrets: secrets, tx: tx, cfg: cfg, id: r.ID, hash: r.Digest, scope: scope, action: action, actor: actor, zone: z, perms: perms, staged: make(map[string]string), request: wasmhost.Request}, nil
}

const MaxStorageEntries = 32
const MaxStorageValueSize = 2048

var storageKey = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func (h *hostInvocation) valueQuery(ctx context.Context) *gorm.DB {
	return h.tx.WithContext(ctx).Where("plugin_id = ? AND digest = ? AND scope = ? AND actor_id = ?", h.id, h.hash, h.scope, h.actor)
}
func (h *hostInvocation) loadValues(ctx context.Context) error {
	if h.values != nil {
		return nil
	}
	var list []HostValue
	if err := h.valueQuery(ctx).Limit(MaxStorageEntries + 1).Find(&list).Error; err != nil {
		return err
	}
	if len(list) > MaxStorageEntries {
		return ErrInvalid
	}
	h.values = make(map[string]HostValue, len(list))
	for _, v := range list {
		if !storageKey.MatchString(v.Key) || len(v.Ciphertext) > 8192 {
			return ErrInvalid
		}
		h.values[v.Key] = v
	}
	return nil
}
func (h *hostInvocation) valueBinding(key string) string {
	return fmt.Sprintf("lezi-wasm-host-v1\n%s\n%s\n%s\n%d\n%s\n", h.id, h.hash, h.scope, h.actor, key)
}
func (h *hostInvocation) value(ctx context.Context, key string) (string, bool, error) {
	if err := h.loadValues(ctx); err != nil {
		return "", false, err
	}
	if v, ok := h.staged[key]; ok {
		return v, true, nil
	}
	row, ok := h.values[key]
	if !ok {
		return "", false, nil
	}
	plain, err := crypto.Decrypt(row.Ciphertext, h.cfg.PluginEncryptionKey)
	prefix := h.valueBinding(key)
	if err != nil || !strings.HasPrefix(plain, prefix) {
		return "", false, ErrKey
	}
	v := strings.TrimPrefix(plain, prefix)
	if len(v) > MaxStorageValueSize || !utf8.ValidString(v) {
		return "", false, ErrInvalid
	}
	return v, true, nil
}
func (h *hostInvocation) stage(ctx context.Context, key, v string) error {
	if h.action != "run" {
		return ErrDenied
	}
	if len(v) > MaxStorageValueSize || !utf8.ValidString(v) {
		return ErrInvalid
	}
	if err := h.loadValues(ctx); err != nil {
		return err
	}
	n := len(h.values)
	for k := range h.staged {
		if _, ok := h.values[k]; !ok {
			n++
		}
	}
	if _, stored := h.values[key]; !stored {
		if _, staged := h.staged[key]; !staged && n >= MaxStorageEntries {
			return ErrInvalid
		}
	}
	h.staged[key] = v
	return nil
}
func (h *hostInvocation) commit(ctx context.Context) error {
	if h.failed != nil {
		return h.failed
	}
	if len(h.staged) != 0 && h.action != "run" {
		return ErrDenied
	}
	// No write is sent to the database until the final result is validated.
	// All rows and the current grant/consent share the caller's transaction.
	for key, v := range h.staged {
		if err := ctx.Err(); err != nil {
			return err
		}
		ct, err := crypto.Encrypt(h.valueBinding(key)+v, h.cfg.PluginEncryptionKey)
		if err != nil {
			return ErrKey
		}
		row := HostValue{PluginID: h.id, Digest: h.hash, Scope: h.scope, ActorID: h.actor, Key: key, Ciphertext: ct}
		err = h.tx.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "plugin_id"}, {Name: "digest"}, {Name: "scope"}, {Name: "actor_id"}, {Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"ciphertext", "updated_at"})}).Create(&row).Error
		if err != nil {
			return err
		}
	}
	return nil
}
func exactParams(raw json.RawMessage, fields map[string]*string) bool {
	if len(raw) > 4096 || !utf8.Valid(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, e := dec.Token(); e != nil || t != json.Delim('{') {
		return false
	}
	for dec.More() {
		t, e := dec.Token()
		if e != nil {
			return false
		}
		s, ok := t.(string)
		if !ok {
			return false
		}
		dst, known := fields[s]
		if !known {
			return false
		}
		delete(fields, s)
		var str *string
		if dec.Decode(&str) != nil || str == nil {
			return false
		}
		*dst = *str
	}
	t, e := dec.Token()
	return e == nil && t == json.Delim('}') && len(fields) == 0 && dec.Decode(new(any)) == io.EOF
}
func (h *hostInvocation) call(ctx context.Context, scope, action, method string, params json.RawMessage) (out json.RawMessage, err error) {
	defer func() {
		if err != nil && h.failed == nil {
			h.failed = err
		}
	}()
	if h.failed != nil {
		return nil, h.failed
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if scope != h.scope || action != h.action || h.actor == 0 {
		return nil, ErrDenied
	}
	var key, value string
	switch method {
	case "secrets.get":
		if !exactParams(params, map[string]*string{"key": &key}) {
			return nil, ErrInvalid
		}
		result, err := h.secrets.Read(h.perms, key)
		if err != nil {
			return nil, ErrDenied
		}
		return result, nil
	case "http.get", "http.post", "http.put", "http.patch", "http.delete":
		verb := strings.ToUpper(strings.TrimPrefix(method, "http."))
		clean, auth, ok := h.perms.PrepareHTTP(verb, params, h.secrets)
		if !ok || h.request == nil {
			return nil, ErrDenied
		}
		if verb != "GET" {
			if h.action != "run" || h.writeAttempted {
				return nil, ErrDenied
			}
			h.writeAttempted = true
		}
		reply, err := h.request(ctx, h.perms, verb, clean, auth)
		if err != nil {
			return nil, err
		}
		// Do not turn a provider's reflected header into a secrets.get
		// capability for a module that only requested header injection.
		if h.secrets.ReflectsCredentials(reply, auth) {
			return nil, ErrInvalid
		}
		return reply, nil
	case "domain.read":
		if !h.perms.DomainRead || !h.zone.valid() {
			return nil, ErrDenied
		}
		if !exactParams(params, map[string]*string{}) {
			return nil, ErrInvalid
		}
		return json.Marshal(h.zone)
	case "storage.get":
		if !h.perms.Storage {
			return nil, ErrDenied
		}
		if !exactParams(params, map[string]*string{"key": &key}) || !storageKey.MatchString(key) {
			return nil, ErrInvalid
		}
		v, found, err := h.value(ctx, key)
		if err != nil {
			return nil, err
		}
		result := map[string]any{"found": found}
		if found {
			result["value"] = v
		}
		return json.Marshal(result)
	case "storage.set":
		if !h.perms.Storage || h.action != "run" {
			return nil, ErrDenied
		}
		if !exactParams(params, map[string]*string{"key": &key, "value": &value}) || !storageKey.MatchString(key) {
			return nil, ErrInvalid
		}
		if h.secrets.ContainsJSON(params) {
			return nil, ErrInvalid
		}
		if err := h.stage(ctx, key, value); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"stored":true}`), nil
	default:
		return nil, ErrDenied
	}
}

// InvokeWithHost is used only for immutable reviewed packages. Pure 2.0 DNS
// guests continue down the original import-free path.
func execute(ctx context.Context, tx *gorm.DB, cfg *config.Config, r *PackageRecord, p *wasmplugin.Package, scope, action string, actor uint, z *ZoneContext, data, input json.RawMessage) (json.RawMessage, *hostInvocation, error) {
	h, err := newHostInvocation(tx, cfg, r, p, scope, action, actor, z, data)
	if err != nil {
		return nil, nil, err
	}
	var out json.RawMessage
	if h == nil {
		out, err = wasmplugin.InvokeScoped(ctx, p, scope, action, data, input)
	} else {
		out, err = wasmplugin.InvokeWithHost(ctx, p, scope, action, data, input, h.call)
		if h.failed != nil && err == nil {
			err = h.failed
		}
	}
	if err != nil && h != nil && h.writeAttempted {
		return nil, nil, ErrExternalUnknown
	}
	if errors.Is(err, wasmplugin.ErrBusy) || errors.Is(err, context.DeadlineExceeded) {
		return nil, nil, ErrBusy
	}
	if h != nil && errors.Is(h.failed, ErrDenied) {
		return nil, nil, ErrDenied
	}
	if err != nil {
		return nil, nil, ErrGuest
	}
	return out, h, nil
}
