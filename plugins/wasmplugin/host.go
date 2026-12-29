// The broker exposes named platform operations, never generic filesystem,
// environment, socket, SQL, application credential or process access.
package wasmplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tetratelabs/wazero/api"
)

const (
	hostModule      = "lezi_host_v2"
	hostImport      = "call"
	maxHostCalls    = 8
	maxHostRequest  = 4 << 10
	maxHostResponse = 24 << 10
	maxStoreValue   = 2 << 10
	hostedTime      = 2500 * time.Millisecond
)

// Permissions are requested, never granted, by the package. Empty network
// lists permit no destinations. Reading secrets and sending Authorization
// are independent permissions, both introduced in Host API 2.3.
type Permissions struct {
	Authorization bool            `json:"authorization,omitempty"`
	HTTPWrite     []HTTPWriteRule `json:"http_write,omitempty"`
	Network       []string        `json:"network,omitempty"`
	Storage       bool            `json:"storage"`
	DomainRead    bool            `json:"domain_read"`
	Secrets       bool            `json:"secrets"`
}

func (p Permissions) Any() bool {
	return len(p.HTTPWrite) != 0 || len(p.Network) != 0 || p.Storage || p.DomainRead || p.Secrets || p.Authorization
}
func (p Permissions) clone() Permissions {
	p.Network = append([]string(nil), p.Network...)
	p.HTTPWrite = append([]HTTPWriteRule(nil), p.HTTPWrite...)
	for i := range p.HTTPWrite {
		p.HTTPWrite[i].Methods = append([]string(nil), p.HTTPWrite[i].Methods...)
	}
	return p
}

func (p *Package) HostPermissions() Permissions {
	if p == nil {
		return Permissions{}
	}
	return p.permissions.clone()
}

func (p *Package) HasCapability(name string) bool {
	if p != nil {
		for _, c := range p.capabilities {
			if c == name {
				return true
			}
		}
	}
	return false
}

func secretVersion(v string) bool { return v == "2.3.0" || v == "^2.3.0" }
func hostedVersion(v string) bool { return v == "2.1.0" || v == "^2.1.0" || writeVersion(v) }
func validCapabilities(version string, caps []string) bool {
	if version == BackendAPI {
		return len(caps) == 1 && (caps[0] == BackendRegistrar || caps[0] == BackendOAuth || caps[0] == BackendPayment)
	}
	if !hostedVersion(version) {
		return (version == "2.0.0" || version == "^2.0.0") && len(caps) == 1 && caps[0] == "dns.nameservers"
	}
	if len(caps) < 1 || len(caps) > 2 {
		return false
	}
	seen := map[string]bool{}
	for _, c := range caps {
		if seen[c] || (c != "dns.nameservers" && c != "plugin.task") {
			return false
		}
		seen[c] = true
	}
	return true
}

var storeKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
var numericTLD = regexp.MustCompile(`^([0-9]+|0x[0-9a-f]+)$`)

func exactPublicHost(s string) bool {
	normal, valid := hostname(s)
	if !valid || s != normal {
		return false
	}
	for _, suffix := range []string{".localhost", ".localdomain", ".local", ".home", ".internal", ".intranet", ".lan", ".test", ".invalid", ".example", ".onion", ".arpa", ".svc", ".alt", ".corp", ".private"} {
		if strings.HasSuffix(s, suffix) {
			return false
		}
	}
	return !numericTLD.MatchString(s[strings.LastIndexByte(s, '.')+1:])
}
func parsePermissions(val any, version string) (Permissions, bool) {
	p := Permissions{}
	hosted := hostedVersion(version)
	m, _ := val.(map[string]any)
	if !only(m, "network", "storage", "domain_read", "secrets", "http_write", "authorization") {
		return p, false
	}
	if _, exists := m["authorization"]; exists && !secretVersion(version) {
		return p, false
	}
	if v, ok := m["http_write"]; ok {
		rules, valid := parseWrites(v)
		if !writeVersion(version) || !valid {
			return p, false
		}
		p.HTTPWrite = rules
	}
	if _, ok := m["domain_read"]; ok && !hosted {
		return p, false
	}
	if raw, exists := m["network"]; exists {
		list, ok := raw.([]any)
		if !ok || len(list) > 8 || (!hosted && len(list) != 0) {
			return p, false
		}
		seen := map[string]bool{}
		for _, v := range list {
			name, ok := v.(string)
			if !ok || !exactPublicHost(name) || seen[name] {
				return p, false
			}
			seen[name] = true
			p.Network = append(p.Network, name)
		}
	}
	for _, k := range []string{"storage", "domain_read", "secrets", "authorization"} {
		if raw, exists := m[k]; exists {
			b, ok := raw.(bool)
			if !ok || b && (!hosted || (k == "secrets" && !secretVersion(version))) {
				return p, false
			}
			switch k {
			case "secrets":
				p.Secrets = b
			case "authorization":
				p.Authorization = b
			case "storage":
				p.Storage = b
			case "domain_read":
				p.DomainRead = b
			}
		}
	}
	if p.Authorization && len(p.Network) == 0 && len(p.HTTPWrite) == 0 {
		return p, false
	}
	return p, true
}

// HostCall is a trusted, context-aware broker. It must independently recheck
// the approved package version and principal, bind all data to the invocation,
// pin/validate HTTP destinations, and stage local storage until successful completion.
// A confirmed external write is not transactional; do not automatically retry it.
// A callback must stop on ctx.Done(); Go cannot preempt a blocking host syscall.
type HostCall func(ctx context.Context, scope, action, method string, params json.RawMessage) (json.RawMessage, error)

type hostBridge struct {
	call                      HostCall
	perms                     Permissions
	secrets                   SecretValues
	scope, action, domain     string
	active, failed, sentWrite bool
	count                     int
}

func (h *hostBridge) permits(method string, p map[string]any) bool {
	if p == nil {
		return false
	}
	if h.scope == "backend-notification" {
		return h.action == "payment.callback" && method == "payment.verify_hmac" && h.count == 1 && len(p) == 0
	}
	if h.scope == "backend" {
		if method != "upstream.forward" || h.count != 1 {
			return false
		}
		return len(p) == 0 || (strings.HasPrefix(h.action, "registrar.") && only(p, "use_field_aliases") && p["use_field_aliases"] == true)
	}
	switch method {
	case "secrets.get":
		key, _ := p["key"].(string)
		return h.perms.Secrets && only(p, "key") && h.secrets.declared(key)
	case "storage.get", "storage.set":
		key, _ := p["key"].(string)
		if !h.perms.Storage || !storeKey.MatchString(key) {
			return false
		}
		if method == "storage.get" {
			return only(p, "key")
		}
		v, ok := p["value"].(string)
		return h.action == "run" && only(p, "key", "value") && ok && len(v) <= maxStoreValue && utf8.ValidString(v) && !h.secrets.contains(v) && !h.secrets.contains(key)
	case "domain.read":
		return h.perms.DomainRead && h.domain != "" && len(p) == 0
	case "http.get", "http.post", "http.put", "http.patch", "http.delete":
		if method != "http.get" && (h.action != "run" || h.sentWrite) {
			return false
		}
		_, _, ok := h.perms.httpParams(strings.ToUpper(strings.TrimPrefix(method, "http.")), p, h.secrets)
		return ok
	}
	return false
}

// A broker must only return the documented shape, even if richer internal data
// is available. Malformed/extra fields in broker responses are never returned.
func (h *hostBridge) validResult(method string, params map[string]any, raw []byte) bool {
	x, ok := readJSON(raw, maxHostResponse)
	m, _ := x.(map[string]any)
	if !ok || m == nil {
		return false
	}
	if h.scope == "backend-notification" {
		v, ok := m["verified"].(bool)
		return method == "payment.verify_hmac" && ok && v && only(m, "verified")
	}
	if h.scope == "backend" {
		return method == "upstream.forward" && only(m, "confirmed") && m["confirmed"] == true
	}
	switch method {
	case "storage.get", "secrets.get":
		found, ok := m["found"].(bool)
		if !ok {
			return false
		}
		if method == "secrets.get" {
			key, _ := params["key"].(string)
			value := h.secrets.fields[key]
			if found != (value != "") || (found && m["value"] != value) {
				return false
			}
		}
		if !found {
			return only(m, "found")
		}
		v, ok := m["value"].(string)
		return only(m, "found", "value") && ok && len(v) <= maxStoreValue
	case "storage.set":
		return only(m, "stored") && m["stored"] == true
	case "domain.read":
		d, ok := m["domain"].(string)
		kind, _ := m["kind"].(string)
		status, _ := m["status"].(string)
		return only(m, "domain", "kind", "status") && ok && d == h.domain && safeText(kind, 40) && safeText(status, 40)
	case "http.get", "http.post", "http.put", "http.patch", "http.delete":
		code, ok := integer(m["status"])
		_, has := m["body"]
		if !only(m, "status", "body") || !ok || !has || h.secrets.containsValue(m["body"]) {
			return false
		}
		if code == 204 || code == 205 || (code >= 400 && code <= 599) {
			return m["body"] == nil
		}
		return code >= 200 && code < 300
	}
	return false
}

// All errors become -1. A denied call invalidates the entire invocation even
// if the guest swallows it. Only active guest 'invoke' gets the broker; neither
// reactor initialization nor its allocator is an authorized action.
func (h *hostBridge) dispatch(ctx context.Context, guest api.Module, in, n, out, cap uint32) (result int32) {
	result = -1
	defer func() {
		if recover() != nil {
			result = -1
		} // never copy broker panic/error text to the guest
		if result < 0 {
			h.failed = true
		}
	}()
	h.count++
	if h.failed || !h.active || h.call == nil || ctx.Err() != nil || h.count > maxHostCalls || n == 0 || n > maxHostRequest || cap == 0 || cap > maxHostResponse {
		return
	}
	mem := guest.Memory()
	// Validate the complete claimed output buffer *before* entering host code.
	if _, ok := mem.Read(out, cap); !ok {
		return
	}
	b, ok := mem.Read(in, n)
	if !ok {
		return
	}
	x, ok := readJSON(bytes.Clone(b), maxHostRequest)
	env, _ := x.(map[string]any)
	if !ok || !only(env, "method", "params") {
		return
	}
	method, _ := env["method"].(string)
	p, _ := env["params"].(map[string]any)
	if !h.permits(method, p) {
		return
	}
	params, e := json.Marshal(p)
	if e != nil {
		return
	}
	if method == "http.post" || method == "http.put" || method == "http.patch" || method == "http.delete" {
		h.sentWrite = true
	}
	r, e := h.call(ctx, h.scope, h.action, method, params)
	if e != nil || ctx.Err() != nil || !h.validResult(method, p, r) {
		return
	}
	// Compact (not escaped or stringified twice) JSON for small embedded guests.
	var compact bytes.Buffer
	if json.Compact(&compact, r) != nil || compact.Len() > int(cap) || !mem.Write(out, compact.Bytes()) {
		return
	}
	return int32(compact.Len())
}
