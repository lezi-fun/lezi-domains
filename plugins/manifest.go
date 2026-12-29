// Package plugins binds declarative plugins to reviewed API drivers.
// Uploaded files never supply code, network destinations or credentials.
package plugins

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"opendomain/plugins/wasmplugin"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxManifestSize = 64 << 10
const MaxSettingsSize = 16 << 10
const (
	ZerexaV1      = "zerexa-v1"
	NoxcV2        = "noxc-v2"
	CloudflareV4  = "cloudflare-v4"
	DNSPodV3      = "dnspod-v3"
	Delegation    = "delegation"
	OAuthV1       = "oauth2-userinfo-v1"
	PowerDNSV1    = "powerdns-v1"
	NameserversV1 = "nameservers-v1"
	Registrar     = "registrar"
	Login         = "oauth"
	DNS           = "dns"
	Nameservers   = "nameservers"
)

type Manifest struct {
	Backend       *wasmplugin.BackendSpec `json:"backend,omitempty"`
	BackendDigest string                  `json:"backend_digest,omitempty"`
	SchemaVersion int                     `json:"schema_version"`
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Version       string                  `json:"version"`
	Driver        string                  `json:"driver"`
	Description   string                  `json:"description"`
	Icon          string                  `json:"icon,omitempty"`
	Suffixes      []string                `json:"suffixes,omitempty"`
	DNSSEC        bool                    `json:"dnssec,omitempty"`
}

// Symbolic icons select bundled artwork; manifests cannot provide URLs or markup.
func validPluginIcon(s string) bool {
	switch s {
	case "globe", "network", "server", "cloud", "shield", "key", "layers", "orbit", "puzzle", "code", "fingerprint", "workflow":
		return true
	default:
		return false
	}
}

func (m Manifest) Kind() string {
	switch m.Driver {
	case ZerexaV1, NoxcV2, wasmRegistrar:
		return Registrar
	case CloudflareV4, DNSPodV3:
		return Delegation
	case OAuthV1, wasmOAuth:
		return Login
	case PowerDNSV1:
		return DNS
	case NameserversV1:
		return Nameservers
	default:
		return ""
	}
}

//go:embed examples/*.json
var exampleFiles embed.FS

// Examples are templates only. Installing them still requires an admin upload.
func Examples() []Manifest {
	var out []Manifest
	for _, name := range []string{"oauth", "noxc-login", "cloudflare", "dnspod", "powerdns", "nameservers"} {
		data, err := exampleFiles.ReadFile("examples/" + name + ".json")
		if err != nil {
			panic(err)
		}
		m, err := Parse(data)
		if err != nil {
			panic(err)
		}
		out = append(out, m)
	}
	return out
}

//go:embed zerexa.json noxc.json
var manifests embed.FS
var builtins = map[string]Manifest{}
var (
	identifier = regexp.MustCompile("^[a-z][a-z0-9-]{0,19}$")
	version    = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`)
	label      = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
)

func init() {
	for _, id := range []string{"zerexa", "noxc"} {
		raw, err := manifests.ReadFile(id + ".json")
		if err != nil {
			panic(err)
		}
		m, err := Parse(raw)
		if err != nil || m.ID != id {
			panic(fmt.Sprintf("invalid bundled plugin %s: %v", id, err))
		}
		builtins[id] = m
	}
}

func validHost(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return true
}

func validText(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= limit && !strings.ContainsAny(s, "<>") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func Parse(data []byte) (Manifest, error) {
	var m Manifest
	if len(data) > MaxManifestSize || !utf8.Valid(data) {
		return m, errors.New("插件需要是 64 KiB 以内的 UTF-8 JSON 文件")
	}
	// Decode each field once. The default struct decoder silently accepts
	// duplicate keys, case variants and unknown fields.
	dec := json.NewDecoder(bytes.NewReader(data))
	var dnssec json.RawMessage
	fields := map[string]any{"id": &m.ID, "name": &m.Name, "description": &m.Description, "schema_version": &m.SchemaVersion, "version": &m.Version, "driver": &m.Driver, "suffixes": &m.Suffixes, "icon": &m.Icon, "dnssec": &dnssec}
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return m, errors.New("插件文件必须是 JSON 对象")
	}
	for dec.More() {
		token, err := dec.Token()
		key, _ := token.(string)
		dest, ok := fields[key]
		if err != nil || !ok || dec.Decode(dest) != nil {
			return m, errors.New("存在未知、重复或类型不匹配的字段")
		}
		delete(fields, key)
	}
	if _, absent := fields["icon"]; !absent && !validPluginIcon(m.Icon) {
		return m, errors.New("不支持此图标，请使用内置图标标识")
	}
	delete(fields, "icon") // Optional; legacy manifests remain valid.
	if _, absent := fields["dnssec"]; !absent {
		switch string(dnssec) {
		case "true":
			// A declaration is not an implementation. Only the PowerDNS
			// authoritative driver currently implements local signing/DS APIs.
			if m.Driver != PowerDNSV1 {
				return m, errors.New("当前驱动未实现 DNSSEC")
			}
			m.DNSSEC = true
		case "false":
		default:
			return m, errors.New("dnssec 必须是布尔值")
		}
	}
	delete(fields, "dnssec")
	if m.Kind() != Registrar {
		if _, absent := fields["suffixes"]; !absent {
			return m, errors.New("仅注册插件可以声明后缀")
		}
		delete(fields, "suffixes")
	}
	if _, err := dec.Token(); err != nil || dec.Decode(new(any)) != io.EOF || len(fields) != 0 {
		return m, errors.New("请检查必填字段和文件结尾")
	}
	if m.SchemaVersion != 1 || m.Kind() == "" || m.BackendKind() != "" {
		return m, errors.New("不支持该插件版本或接口协议")
	}
	if !identifier.MatchString(m.ID) || m.ID == "local" || !version.MatchString(m.Version) {
		return m, errors.New("请检查插件 ID 和版本号")
	}
	if !validText(m.Name, 48) || !validText(m.Description, 200) {
		return m, errors.New("请检查插件名称和简介")
	}
	if m.Kind() == Login {
		switch m.ID {
		case "github", "google", "nodeloc", "partner", "fossbilling", "email":
			return m, errors.New("该登录来源 ID 已保留")
		}
	}
	if m.Kind() != Registrar {
		return m, nil
	}
	if len(m.Suffixes) == 0 || len(m.Suffixes) > 64 {
		return m, errors.New("请声明 1 至 64 个可用后缀")
	}
	seen := map[string]bool{}
	for _, suffix := range m.Suffixes {
		if !validHost(suffix) || len(suffix) > 100 || seen[suffix] {
			return m, errors.New("后缀必须是唯一的小写域名，不能带前导点")
		}
		seen[suffix] = true
	}
	return m, nil
}
