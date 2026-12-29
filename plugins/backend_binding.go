// Package bindings are created exclusively from validated, digest-approved
// executable packages. A v1 JSON installation cannot manufacture this link.
package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"net/url"
	"opendomain/plugins/wasmplugin"
	"strings"
)

var ErrBackendUnknown = errors.New("upstream result unconfirmed; reconcile before retrying")
var ErrBackendInput = errors.New("registration provider or fields changed; review checkout")

const wasmRegistrar = "wasm-registrar-v3"
const wasmOAuth = "wasm-oauth-v3"

func (m Manifest) BackendKind() string {
	switch m.Driver {
	case wasmRegistrar:
		return wasmplugin.BackendRegistrar
	case wasmOAuth:
		return wasmplugin.BackendOAuth
	}
	return ""
}
func parseStoredManifest(data []byte) (Manifest, error) {
	var m Manifest
	if json.Unmarshal(data, &m) != nil || m.BackendKind() == "" {
		return Parse(data)
	}
	if m.DNSSEC || len(m.BackendDigest) != 64 || m.Backend == nil || !m.Backend.Valid(m.BackendKind()) {
		return Manifest{}, ErrSettings
	}
	if _, err := hex.DecodeString(m.BackendDigest); err != nil {
		return Manifest{}, ErrSettings
	}
	return m, nil
}
func BindBackend(tx *gorm.DB, m wasmplugin.Manifest, digest string) error {
	if m.Backend == nil {
		return ErrSettings
	}
	if len(m.Capabilities) != 1 {
		return ErrSettings
	}
	drv := wasmRegistrar
	if m.Capabilities[0] == wasmplugin.BackendOAuth {
		drv = wasmOAuth
	} else if m.Capabilities[0] != wasmplugin.BackendRegistrar {
		return nil
	}
	n := Manifest{SchemaVersion: 1, ID: m.ID, Name: m.Name, Description: m.Description, Version: m.Version, Icon: m.Icon, Driver: drv, Suffixes: m.Backend.Suffixes, Backend: m.Backend, BackendDigest: digest}
	if n.Description == "" {
		n.Description = n.Name
	}
	if !identifier.MatchString(n.ID) || n.ID == "local" || !validText(n.Name, 48) || !validText(n.Description, 200) {
		return ErrSettings
	}
	if _, ok := builtins[n.ID]; ok {
		return ErrDuplicate
	}
	if n.Kind() == Login {
		switch n.ID {
		case "github", "google", "nodeloc", "partner", "fossbilling", "email":
			return ErrDuplicate
		}
	}
	b, e := json.Marshal(n)
	if e != nil {
		return ErrSettings
	}
	res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Record{ID: n.ID, Manifest: string(b)})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrDuplicate
	}
	return nil
}
func UnbindBackend(tx *gorm.DB, id, digest string) error {
	var r Record
	if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&r).Error; e != nil {
		return e
	}
	m, e := parseStoredManifest([]byte(r.Manifest))
	if e != nil || m.BackendDigest != digest {
		return ErrSettings
	}
	n, e := bindings(tx, id, m.Kind())
	if e != nil {
		return e
	}
	if n != 0 || r.Enabled {
		return ErrInUse
	}
	return tx.Delete(&r).Error
}

var backendSlots = make(chan struct{}, 4)

func LoadBackend(db *gorm.DB, id, digest, kind string) (*wasmplugin.Package, error) {
	if db == nil || len(digest) != 64 {
		return nil, ErrDisabled
	}
	select {
	case backendSlots <- struct{}{}:
		defer func() { <-backendSlots }()
	default:
		return nil, ErrDisabled
	}
	var row struct{ Bundle []byte }
	if err := db.Table("wasm_plugin_packages").Select("bundle").Where("id = ? AND digest = ? AND length(bundle) <= ?", id, digest, wasmplugin.MaxPackageSize).Take(&row).Error; err != nil {
		return nil, ErrDisabled
	}
	h := sha256.Sum256(row.Bundle)
	if hex.EncodeToString(h[:]) != digest {
		return nil, ErrDisabled
	}
	pkg, e := wasmplugin.ParsePackage(row.Bundle)
	if e != nil || pkg.Manifest.ID != id || pkg.Manifest.HostAPI != wasmplugin.BackendAPI || len(pkg.Manifest.Capabilities) != 1 || pkg.Manifest.Capabilities[0] != kind {
		return nil, ErrDisabled
	}
	return pkg, nil
}
func fixedSettings(s *Settings, m Manifest) error {
	if m.Backend == nil {
		return nil
	}
	ep := m.Backend.Endpoints
	if m.Kind() == Registrar {
		target := ep["state"]
		if m.Backend.Protocol == wasmplugin.FreeDNSProtocol {
			target = ep["api"]
		}
		u, e := url.Parse(target)
		if e != nil {
			return ErrSettings
		}
		origin := "https://" + u.Host
		// Accept the manifest endpoint itself (e.g. FreeDNS .../api.php) as
		// well as its origin; the stored BaseURL is always the origin.
		if s.BaseURL != "" && strings.TrimRight(s.BaseURL, "/") != origin && strings.TrimRight(s.BaseURL, "/") != strings.TrimRight(target, "/") || s.PartnerID != "" {
			return ErrSettings
		}
		s.BaseURL = origin
	} else {
		fields := []struct {
			p *string
			k string
		}{{&s.AuthorizeURL, "authorize"}, {&s.TokenURL, "token"}, {&s.UserInfoURL, "userinfo"}}
		for _, f := range fields {
			if *f.p != "" && *f.p != ep[f.k] {
				return ErrSettings
			}
			*f.p = ep[f.k]
		}
	}
	return nil
}
