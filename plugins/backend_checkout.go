package plugins

import (
	"encoding/json"
	"fmt"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/pkg/crypto"
	"opendomain/plugins/wasmplugin"
	"strings"
)

func snapshotPrefix(rd *models.RootDomain, uid uint, label, digest string) string {
	return fmt.Sprintf("registrar/v1\n%d\n%d\n%s\n%s\n%s\n", uid, rd.ID, label+"."+rd.Domain, rd.Provider, digest)
}

// A completed checkout is bound to account, FQDN, root, provider and immutable
// package bytes, not to browser labels or a later edited provider or schema.
func PrepareRegistrar(db *gorm.DB, cfg *config.Config, rd *models.RootDomain, uid uint, label string, req *models.RegistrarInput, orderRef ...string) (string, error) {
	if !External(rd) {
		if req != nil {
			return "", ErrBackendInput
		}
		return "", nil
	}
	p, e := Get(db, cfg, rd.Provider)
	if e != nil || !p.Enabled {
		return "", ErrDisabled
	}
	if p.Manifest.BackendKind() == "" {
		if req != nil {
			return "", ErrBackendInput
		}
		return "", nil
	}
	if p.Manifest.Driver != wasmRegistrar || req == nil || req.Digest != p.Manifest.BackendDigest || uid == 0 || !p.Manifest.Backend.ValidateOrder(req.Fields) {
		return "", ErrBackendInput
	}
	// Reject a configuration that FreeDNS cannot delegate before a (possibly
	// paid) order exists. Fulfillment still revalidates the current defaults.
	if p.Manifest.Backend.Protocol == wasmplugin.FreeDNSProtocol {
		ns, ok := fdNS(DefaultNS(cfg, rd))
		if !ok || !validFreeDNSNS(label+"."+rd.Domain, ns, p.Manifest.Backend.Suffixes) {
			return "", ErrNS
		}
	}
	b := req.Fields
	if len(b) == 0 {
		b = json.RawMessage("{}")
	}
	if !CanEncrypt(cfg) {
		return "", ErrEncryption
	}
	key := "free"
	if len(orderRef) > 0 {
		key = orderRef[0]
	}
	if !stableToken(key) {
		return "", ErrBackendInput
	}
	wrapper, _ := json.Marshal(struct {
		Ref    string
		Fields json.RawMessage
	}{key, b})
	return crypto.Encrypt(snapshotPrefix(rd, uid, label, req.Digest)+string(wrapper), cfg.PluginEncryptionKey)
}
func RegisterWithIntent(db *gorm.DB, cfg *config.Config, rd *models.RootDomain, uid uint, label string, newBusiness bool, snapshot string, desiredNS []string, orderRef ...string) error {
	if !External(rd) {
		if snapshot != "" {
			return ErrBackendInput
		}
		return nil
	}
	d, e := resolve(db, cfg, rd, newBusiness)
	if e != nil {
		return e
	}
	if b, ok := d.(*backendRegistrar); ok {
		if snapshot == "" || !CanEncrypt(cfg) {
			return ErrBackendInput
		}
		text, e := crypto.Decrypt(snapshot, cfg.PluginEncryptionKey)
		prefix := snapshotPrefix(rd, uid, label, b.plugin.Manifest.BackendDigest)
		if e != nil || !strings.HasPrefix(text, prefix) {
			return ErrBackendInput
		}
		var saved struct {
			Ref    string
			Fields json.RawMessage
		}
		expected := "free"
		if len(orderRef) > 0 {
			expected = orderRef[0]
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(text, prefix)), &saved) != nil || !stableToken(saved.Ref) || saved.Ref != expected {
			return ErrBackendInput
		}
		b.snapshot = snapshot
		b.claimRef = saved.Ref
		b.fields = saved.Fields
		if !b.pkg.Manifest.Backend.ValidateOrder(b.fields) {
			return ErrBackendInput
		}
	} else if snapshot != "" {
		return ErrBackendInput
	}
	if desiredNS == nil {
		desiredNS = DefaultNS(cfg, rd)
	}
	return upstreamError(d.register(db.Statement.Context, uid, label, rd.Domain, desiredNS))
}
