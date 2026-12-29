package wasmplugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	MaxPackageSize  = 32 << 20
	MaxWASMSize     = 16 << 20
	MaxManifestSize = 16 << 10
)

type Manifest struct {
	Backend       *BackendSpec    `json:"backend,omitempty"`
	SchemaVersion int             `json:"schema_version"`
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Version       string          `json:"version"`
	Runtime       string          `json:"runtime"`
	HostAPI       string          `json:"host_api"`
	Entrypoint    string          `json:"entrypoint"`
	Capabilities  []string        `json:"capabilities"`
	Icon          string          `json:"icon,omitempty"`
	Description   string          `json:"description,omitempty"`
	Permissions   Permissions     `json:"permissions"`
	DomainInput   json.RawMessage `json:"domain_input,omitempty"`
}
type Package struct {
	guestCallback           bool
	backendType             string
	Manifest                Manifest
	AdminSchema, UserSchema json.RawMessage
	wasm                    []byte
	admin, user             *configSchema
	domainInput             *configSchema
	// Runtime grants never use the public (display-only, mutable) Manifest.
	permissions  Permissions
	capabilities []string
}

// ResidentModuleBytes measures the retained sanitized wasm buffer. It excludes
// bounded metadata and does not include discarded debug/custom sections.
func (p *Package) ResidentModuleBytes() int { return cap(p.wasm) }

var slugRE = regexp.MustCompile("^[a-z][a-z0-9-]{0,19}$")
var versionRE = regexp.MustCompile("^[0-9]{1,5}\\.[0-9]{1,5}\\.[0-9]{1,5}$")
var allowedIcon = map[string]bool{"globe": true, "network": true, "server": true, "cloud": true, "shield": true, "key": true, "layers": true, "orbit": true, "puzzle": true, "code": true, "fingerprint": true, "workflow": true}

func parseManifest(b []byte) (m Manifest, user bool, err error) {
	v, ok := readJSON(b, MaxManifestSize)
	d, _ := v.(map[string]any)
	if !ok || !only(d, "schema_version", "id", "name", "description", "version", "runtime", "entrypoint", "host_api", "capabilities", "permissions", "config", "icon", "domain_input", "backend") {
		return m, false, ErrPackage
	}
	if e := json.Unmarshal(b, &m); e != nil || m.SchemaVersion != 2 || !slugRE.MatchString(m.ID) || !safeText(m.Name, 80) || !versionRE.MatchString(m.Version) || m.Runtime != "wasm" || m.Entrypoint != "plugin.wasm" || !validCapabilities(m.HostAPI, m.Capabilities) || !optionalText(d, "description", 320) {
		return m, false, ErrPackage
	}
	if _, ok := d["icon"]; ok && !allowedIcon[m.Icon] {
		return m, false, ErrPackage
	}
	if m.HostAPI == BackendAPI {
		spec, ok := d["backend"].(map[string]any)
		if !ok || !only(spec, "endpoints", "suffixes", "order_schema", "field_aliases", "protocol", "callback_verification") || !m.Backend.Valid(m.Capabilities[0]) {
			return m, false, ErrPackage
		}
	} else if _, present := d["backend"]; present {
		return m, false, ErrPackage
	}
	if val, exists := d["permissions"]; exists {
		var valid bool
		m.Permissions, valid = parsePermissions(val, m.HostAPI)
		if !valid || (m.Backend != nil && m.Permissions.Any()) || (len(m.Permissions.HTTPWrite) != 0 && !slices.Contains(m.Capabilities, "plugin.task")) {
			return m, false, ErrPackage
		}
	}
	if _, present := d["domain_input"]; present {
		// Per-domain form input remains restricted to pure nameserver adapters.
		if m.Permissions.Any() || !slices.Contains(m.Capabilities, "dns.nameservers") || len(m.Capabilities) != 1 ||
			m.DomainInput == nil {
			return m, false, ErrPackage
		}
		if _, err := parseSchema(m.DomainInput); err != nil {
			return m, false, err
		}
	}
	cfg, _ := d["config"].(map[string]any)
	if !only(cfg, "admin", "user") || cfg["admin"] != "config.schema.json" {
		return m, false, ErrPackage
	}
	if x, ok := cfg["user"]; ok {
		if x != "user-config.schema.json" {
			return m, false, ErrPackage
		}
		if m.Backend != nil {
			return m, false, ErrPackage
		}
		user = true
	}
	return m, user, nil
}

// A closed allowlist is used rather than extracting archive paths; no path ever
// becomes a local file. Documentation is inert and is never served as HTML/SVG.
func fileLimit(name string) int {
	switch name {
	case "manifest.json":
		return MaxManifestSize
	case "plugin.wasm":
		return MaxWASMSize
	case "config.schema.json", "user-config.schema.json", "README.md", "LICENSE", "locales/zh-CN.json", "locales/en-US.json":
		return MaxConfigSize
	}
	return 0
}

func ParsePackage(raw []byte) (*Package, error) {
	// Bound the directory count before zip.NewReader builds its file slice.
	if len(raw) < 22 || len(raw) > MaxPackageSize {
		return nil, ErrPackage
	}
	tail := raw[len(raw)-22:]
	n := binary.LittleEndian.Uint16(tail[10:12])
	if string(tail[:4]) != "PK\x05\x06" || !bytes.Equal(tail[4:8], []byte{0, 0, 0, 0}) || binary.LittleEndian.Uint16(tail[8:10]) != n || n < 3 || n > 8 || binary.LittleEndian.Uint16(tail[20:]) != 0 {
		return nil, ErrPackage
	}
	// A forged EOCD count cannot bypass allocation bounds: also walk the
	// bounded central directory and require exactly n entries, without ZIP64.
	off := uint64(binary.LittleEndian.Uint32(tail[16:20]))
	count := uint64(binary.LittleEndian.Uint32(tail[12:16]))
	if off+count != uint64(len(raw)-22) || count > 4096 {
		return nil, ErrPackage
	}
	dir := raw[off : off+count]
	for i := uint16(0); i < n; i++ {
		if len(dir) < 46 || string(dir[:4]) != "PK\x01\x02" {
			return nil, ErrPackage
		}
		l := 46 + int(binary.LittleEndian.Uint16(dir[28:30])) + int(binary.LittleEndian.Uint16(dir[30:32])) + int(binary.LittleEndian.Uint16(dir[32:34]))
		if l > len(dir) {
			return nil, ErrPackage
		}
		dir = dir[l:]
	}
	if len(dir) != 0 {
		return nil, ErrPackage
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(z.File) != int(n) {
		return nil, ErrPackage
	}
	// Bound aggregate untrusted work, also on concurrent installs. No waiting
	// queue: this library is called by HTTP requests and must fail fast.
	if !takeSlot() {
		return nil, ErrBusy
	}
	defer freeSlot()
	files := map[string][]byte{}
	for _, f := range z.File {
		limit := fileLimit(f.Name)
		if _, dup := files[f.Name]; dup || limit == 0 || !f.Mode().IsRegular() || (f.Method != zip.Store && f.Method != zip.Deflate) || f.Flags & ^uint16(0x800|0x8|0x6) != 0 || f.UncompressedSize64 > uint64(limit) || f.CompressedSize64 > uint64(len(raw)) {
			return nil, ErrPackage
		}
		r, e := f.Open()
		if e != nil {
			return nil, ErrPackage
		}
		b, e := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		ce := r.Close()
		if e != nil || ce != nil || len(b) > limit || uint64(len(b)) != f.UncompressedSize64 {
			return nil, ErrPackage
		}
		if f.Name != "plugin.wasm" && !utf8.Valid(b) {
			return nil, ErrPackage
		}
		files[f.Name] = b
	}
	m, hasUser, e := parseManifest(files["manifest.json"])
	if e != nil {
		return nil, e
	}
	allowSecrets := m.Permissions.Secrets || m.Permissions.Authorization
	a, e := parseConfigSchema(files["config.schema.json"], allowSecrets)
	if e != nil {
		return nil, e
	}
	u, exists := files["user-config.schema.json"]
	if exists != hasUser {
		return nil, ErrPackage
	}
	var us *configSchema
	if exists {
		us, e = parseConfigSchema(u, allowSecrets)
		if e != nil {
			return nil, e
		}
	}
	if m.Permissions.Secrets && !a.hasSecrets() && !us.hasSecrets() {
		return nil, ErrSchema
	}
	for _, k := range []string{"locales/en-US.json", "locales/zh-CN.json"} {
		if b, ok := files[k]; ok {
			v, ok := readJSON(b, MaxConfigSize)
			pairs, ok2 := v.(map[string]any)
			if !ok || !ok2 || len(pairs) > 128 {
				return nil, ErrPackage
			}
			for k, x := range pairs {
				s, ok := x.(string)
				if !ok || !fieldKey.MatchString(k) || !safeText(s, 240) {
					return nil, ErrPackage
				}
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	module, ok := sanitizeWASM(files["plugin.wasm"])
	if !ok || validateWASMPolicy(ctx, module, m.Permissions.Any() || m.Backend != nil) != nil {
		return nil, ErrModule
	}
	var domainInput *configSchema
	if len(m.DomainInput) > 0 {
		domainInput, e = parseSchema(m.DomainInput)
		if e != nil || !hasUser {
			return nil, ErrSchema
		}
	}
	backendType := ""
	if m.Backend != nil {
		backendType = m.Capabilities[0]
		if len(a.fields) != 0 {
			return nil, ErrPackage
		}
	}
	return &Package{guestCallback: backendType == BackendPayment && m.Backend.CallbackVerification == "guest", domainInput: domainInput, backendType: backendType, Manifest: m, AdminSchema: files["config.schema.json"], UserSchema: u, admin: a, user: us, wasm: module, permissions: m.Permissions.clone(), capabilities: append([]string(nil), m.Capabilities...)}, nil
}
