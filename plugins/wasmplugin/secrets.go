package wasmplugin

import (
	"encoding/json"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const MaxSecretSize = 2048

func validSecret(v any) bool {
	s, ok := v.(string)
	return ok && len(s) <= MaxSecretSize && strings.TrimSpace(s) != "" &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func (cs *configSchema) hasSecrets() bool {
	if cs != nil {
		for _, f := range cs.fields {
			if f.secret {
				return true
			}
		}
	}
	return false
}

// SecretValues only ever contains the writeOnly fields from one verified
// package and configuration. An absent optional field has an empty value.
// Do not serialize or persist the contents outside the encrypted configuration.
type SecretValues struct{ fields map[string]string }

// SecretKeys exposes names only, for scope-specific install and consent review.
func (p *Package) SecretKeys(scope string) []string {
	var cs *configSchema
	switch scope {
	case "admin":
		cs = p.admin
	case "user":
		cs = p.user
	}
	var keys []string
	if cs != nil {
		for k, f := range cs.fields {
			if f.secret {
				keys = append(keys, k)
			}
		}
	}
	slices.Sort(keys)
	return keys
}

func (p *Package) splitConfig(scope string, raw []byte) (map[string]any, SecretValues) {
	v, _ := readJSON(raw, MaxConfigSize)
	m, _ := v.(map[string]any)
	var secrets SecretValues
	cs := p.admin
	if scope == "user" {
		cs = p.user
	}
	if cs.hasSecrets() {
		secrets.fields = make(map[string]string)
		for k, f := range cs.fields {
			if f.secret {
				secrets.fields[k], _ = m[k].(string)
				delete(m, k)
			}
		}
	}
	return m, secrets
}

// BindSecrets is called by the trusted broker after approval/consent checks.
// The schema is the immutable parsed schema, never a display or guest field.
func (p *Package) BindSecrets(scope string, raw []byte) (SecretValues, error) {
	if err := p.ValidateConfig(scope, raw); err != nil {
		return SecretValues{}, err
	}
	_, s := p.splitConfig(scope, raw)
	return s, nil
}
func (s SecretValues) declared(k string) bool { _, ok := s.fields[k]; return ok }
func (s SecretValues) Read(perms Permissions, key string) (json.RawMessage, error) {
	if !perms.Secrets || !s.declared(key) {
		return nil, ErrRequest
	}
	value := s.fields[key]
	if value == "" {
		return json.RawMessage(`{"found":false}`), nil
	}
	return json.Marshal(map[string]any{"found": true, "value": value})
}

// Guard against accidentally echoing a configured value. A module trusted
// with plaintext can transform it; this is not an information-flow sandbox.
func (s SecretValues) contains(str string) bool {
	for _, value := range s.fields {
		if value != "" && (str == value || strings.HasSuffix(str, " "+value) || len(value) >= 4 && strings.Contains(str, value)) {
			return true
		}
	}
	return false
}
func (s SecretValues) containsValue(value any) bool {
	switch v := value.(type) {
	case string:
		return s.contains(v)
	case json.Number:
		return s.contains(string(v))
	case map[string]any:
		for k, item := range v {
			if s.contains(k) || s.containsValue(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if s.containsValue(item) {
				return true
			}
		}
	}
	return false
}
func (s SecretValues) ContainsJSON(b []byte) bool {
	if len(s.fields) == 0 {
		return false
	}
	v, ok := readJSON(b, maxHostResponse)
	return !ok || s.containsValue(v)
}

// ReflectsCredentials checks the decoded upstream body, including escaped
// strings. The host envelope and status code are not provider data.
func (s SecretValues) ReflectsCredentials(reply []byte, auth string) bool {
	if len(s.fields) == 0 && auth == "" {
		return false
	}
	v, ok := readJSON(reply, maxHostResponse)
	m, isObject := v.(map[string]any)
	if !ok || !isObject || s.containsValue(m["body"]) {
		return true
	}
	return auth != "" && (SecretValues{fields: map[string]string{"header": auth}}).containsValue(m["body"])
}

var authScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._+-]{0,31}$`)

// Only a single printable header value is permitted. Whitespace at the
// edges, folded lines, controls and non-ASCII values fail before any dial.
func ValidAuthorization(value string) bool {
	return len(value) > 0 && len(value) <= 3072 && strings.TrimSpace(value) == value &&
		strings.IndexFunc(value, func(r rune) bool { return r < 0x20 || r > 0x7e }) < 0
}
func (s SecretValues) authorization(raw any) (string, bool) {
	headers, ok := raw.(map[string]any)
	if !ok || len(headers) != 1 {
		return "", false
	}
	for key, v := range headers {
		if !strings.EqualFold(key, "Authorization") || len(key) != len("Authorization") {
			return "", false
		}
		if literal, ok := v.(string); ok {
			return literal, ValidAuthorization(literal)
		}
		ref, _ := v.(map[string]any)
		if !only(ref, "secret", "scheme") {
			return "", false
		}
		name, _ := ref["secret"].(string)
		value := s.fields[name]
		if !ValidAuthorization(value) {
			return "", false
		}
		scheme := "Bearer"
		if x, present := ref["scheme"]; present {
			scheme, ok = x.(string)
			if !ok || (scheme != "" && !authScheme.MatchString(scheme)) {
				return "", false
			}
		}
		if scheme != "" {
			value = scheme + " " + value
		}
		return value, ValidAuthorization(value)
	}
	return "", false
}

// Keep Authorization separate from the URL and body. Both the ABI and
// the authenticated host check the same grants before transport validation.
func (p Permissions) httpParams(verb string, m map[string]any, s SecretValues) (map[string]any, string, bool) {
	var auth string
	if headers, present := m["headers"]; present {
		if !p.Authorization {
			return nil, "", false
		}
		var ok bool
		auth, ok = s.authorization(headers)
		if !ok {
			return nil, "", false
		}
		m = maps.Clone(m)
		delete(m, "headers")
	}
	if s.containsValue(m) {
		return nil, "", false
	}
	if verb != "GET" {
		_, _, ok := p.writeParams(verb, m)
		return m, auth, ok
	}
	raw, ok := m["url"].(string)
	if !only(m, "url") || !ok || len(raw) > 2048 || strings.ContainsAny(raw, "#\\") {
		return nil, "", false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || !exactPublicHost(u.Host) || !slices.Contains(p.Network, u.Host) {
		return nil, "", false
	}
	return m, auth, true
}
func (p Permissions) PrepareHTTP(verb string, raw json.RawMessage, s SecretValues) (json.RawMessage, string, bool) {
	x, ok := readJSON(raw, maxHostRequest)
	if !ok {
		return nil, "", false
	}
	m, _ := x.(map[string]any)
	plain, auth, ok := p.httpParams(verb, m, s)
	if !ok {
		return nil, "", false
	}
	clean, err := json.Marshal(plain)
	return clean, auth, err == nil && len(clean) <= maxHostRequest
}
