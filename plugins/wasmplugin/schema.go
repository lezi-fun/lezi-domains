package wasmplugin

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"
)

const MaxConfigSize = 32 << 10

var fieldKey = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,47}$")

type scalar struct {
	typ, format  string
	lower, upper int64
	enum         []any
}
type field struct {
	secret bool
	scalar
	item               *scalar
	minItems, maxItems int64
}
type configSchema struct {
	fields   map[string]field
	required map[string]bool
}

func integer(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, e := n.Int64()
	// Keep exact round trips through JavaScript forms.
	return i, e == nil && i >= -9007199254740991 && i <= 9007199254740991
}
func bound(m map[string]any, k string, def, min, max int64) (int64, bool) {
	v, ok := m[k]
	if !ok {
		return def, true
	}
	n, ok := integer(v)
	return n, ok && n >= min && n <= max
}
func textInfo(m map[string]any) bool {
	return optionalText(m, "title", 100) && optionalText(m, "description", 500)
}
func scalarRules(m map[string]any) (scalar, bool) {
	var s scalar
	t, _ := m["type"].(string)
	s.typ = t
	keys := []string{"type", "title", "description", "enum"}
	if !textInfo(m) {
		return s, false
	}
	switch t {
	case "string":
		keys = append(keys, "minLength", "maxLength", "format")
		if x, exists := m["format"]; exists {
			f, _ := x.(string)
			if f != "ipv4" && f != "ipv6" && f != "hostname" {
				return s, false
			}
			s.format = f
		}
		a, ok := bound(m, "minLength", 0, 0, 1024)
		b, ok2 := bound(m, "maxLength", 1024, 0, 1024)
		if !ok || !ok2 || a > b {
			return s, false
		}
		s.lower, s.upper = a, b
	case "integer":
		keys = append(keys, "minimum", "maximum")
		a, ok := bound(m, "minimum", -9007199254740991, -9007199254740991, 9007199254740991)
		b, ok2 := bound(m, "maximum", 9007199254740991, -9007199254740991, 9007199254740991)
		if !ok || !ok2 || a > b {
			return s, false
		}
		s.lower, s.upper = a, b
	case "boolean":
	default:
		return s, false
	}
	if !only(m, keys...) {
		return s, false
	}
	if e, has := m["enum"]; has {
		a, ok := e.([]any)
		if !ok || len(a) < 1 || len(a) > 40 {
			return s, false
		}
		seen := map[any]bool{}
		for _, v := range a {
			if !s.unrestricted(v) || seen[s.key(v)] {
				return s, false
			}
			seen[s.key(v)] = true
		}
		s.enum = a
	}
	return s, true
}
func (s scalar) unrestricted(v any) bool {
	switch s.typ {
	case "string":
		x, ok := v.(string)
		if !ok {
			return false
		}
		n := int64(utf8.RuneCountInString(x))
		if n < s.lower || n > s.upper {
			return false
		}
		switch s.format {
		case "ipv4", "ipv6":
			ip, err := netip.ParseAddr(x)
			return err == nil && ip.Zone() == "" && ((s.format == "ipv4" && ip.Is4()) || (s.format == "ipv6" && ip.Is6() && !ip.Is4In6()))
		case "hostname":
			_, ok := hostname(x)
			return ok
		}
		return true
	case "integer":
		n, ok := integer(v)
		return ok && n >= s.lower && n <= s.upper
	case "boolean":
		_, ok := v.(bool)
		return ok
	}
	return false
}
func (s scalar) key(v any) any {
	if s.typ == "integer" {
		n, _ := integer(v)
		return n
	}
	return v
}
func (s scalar) valid(v any) bool {
	if !s.unrestricted(v) {
		return false
	}
	if s.enum == nil {
		return true
	}
	for _, a := range s.enum {
		if s.key(a) == s.key(v) {
			return true
		}
	}
	return false
}
func parseSchema(raw []byte) (*configSchema, error) {
	return parseConfigSchema(raw, false)
}

func parseConfigSchema(raw []byte, allowSecrets bool) (*configSchema, error) {
	v, ok := readJSON(raw, MaxConfigSize)
	m, _ := v.(map[string]any)
	if !ok || !only(m, "type", "title", "description", "properties", "required", "additionalProperties") || m["type"] != "object" || m["additionalProperties"] != false || !textInfo(m) {
		return nil, ErrSchema
	}
	props, ok := m["properties"].(map[string]any)
	if !ok || len(props) > 32 {
		return nil, ErrSchema
	}
	cs := &configSchema{fields: map[string]field{}, required: map[string]bool{}}
	for k, v := range props {
		if !fieldKey.MatchString(k) || k == "constructor" || k == "prototype" || k == "toString" || k == "valueOf" || k == "hasOwnProperty" || k == "isPrototypeOf" || k == "propertyIsEnumerable" || k == "toLocaleString" {
			return nil, ErrSchema
		}
		p, ok := v.(map[string]any)
		if !ok {
			return nil, ErrSchema
		}
		var f field
		if _, marked := p["writeOnly"]; marked {
			if !allowSecrets || p["writeOnly"] != true || p["type"] != "string" || !textInfo(p) ||
				!only(p, "type", "title", "description", "writeOnly", "minLength", "maxLength") {
				return nil, ErrSchema
			}
			lower, ok1 := bound(p, "minLength", 1, 1, MaxSecretSize)
			upper, ok2 := bound(p, "maxLength", MaxSecretSize, 1, MaxSecretSize)
			if !ok1 || !ok2 || lower > upper {
				return nil, ErrSchema
			}
			f.secret = true
			f.scalar = scalar{typ: "string", lower: lower, upper: upper}
		} else if p["type"] == "array" {
			if !only(p, "type", "title", "description", "items", "minItems", "maxItems") || !textInfo(p) {
				return nil, ErrSchema
			}
			im, _ := p["items"].(map[string]any)
			it, ok := scalarRules(im)
			min, ok1 := bound(p, "minItems", 0, 0, 32)
			max, ok2 := bound(p, "maxItems", 32, 0, 32)
			if !ok || it.typ != "string" || !ok1 || !ok2 || min > max {
				return nil, ErrSchema
			}
			f.item = &it
			f.minItems, f.maxItems = min, max
		} else {
			s, ok := scalarRules(p)
			if !ok {
				return nil, ErrSchema
			}
			f.scalar = s
		}
		fk := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(k), "_", ""), "-", "")
		for _, sensitive := range []string{"password", "secret", "token", "apikey", "privatekey", "credential"} {
			if !f.secret && strings.Contains(fk, sensitive) {
				return nil, ErrSchema
			}
		}
		cs.fields[k] = f
	}
	if req, found := m["required"]; found {
		a, ok := req.([]any)
		if !ok || len(a) > len(props) {
			return nil, ErrSchema
		}
		for _, v := range a {
			k, ok := v.(string)
			if _, found := props[k]; !ok || !found || cs.required[k] {
				return nil, ErrSchema
			}
			cs.required[k] = true
		}
	}
	return cs, nil
}
func (cs *configSchema) valid(raw []byte) bool {
	if cs == nil {
		return false
	}
	v, ok := readJSON(raw, MaxConfigSize)
	m, ok2 := v.(map[string]any)
	if !ok || !ok2 {
		return false
	}
	for k := range cs.required {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	for k, x := range m {
		f, known := cs.fields[k]
		if !known {
			return false
		}
		if f.item == nil {
			if !f.valid(x) || (f.secret && !validSecret(x)) {
				return false
			}
			continue
		}
		a, ok := x.([]any)
		if !ok || int64(len(a)) < f.minItems || int64(len(a)) > f.maxItems {
			return false
		}
		for _, v := range a {
			if !f.item.valid(v) {
				return false
			}
		}
	}
	return true
}
func (p *Package) ValidateConfig(scope string, raw []byte) error {
	if p == nil {
		return ErrConfig
	}
	switch scope {
	case "admin":
		if p.admin.valid(raw) {
			return nil
		}
	case "user":
		if p.user.valid(raw) {
			return nil
		}
	}
	return ErrConfig
}

// DomainInput normalizes typed address/host fields after exact schema
// validation. It cannot be used to widen any permission, scope or authority.
func (p *Package) NormalizeDomainInput(raw []byte) (any, error) {
	if p == nil || p.domainInput == nil || !p.domainInput.valid(raw) {
		return nil, ErrConfig
	}
	v, _ := readJSON(raw, MaxConfigSize)
	m := v.(map[string]any)
	canonical := func(s scalar, value any) any {
		if s.enum != nil {
			return value
		}
		x, ok := value.(string)
		if !ok {
			return value
		}
		switch s.format {
		case "ipv4", "ipv6":
			ip, _ := netip.ParseAddr(x)
			return ip.String()
		case "hostname":
			host, _ := hostname(x)
			return host
		}
		return value
	}
	for k, x := range m {
		f := p.domainInput.fields[k]
		if f.item != nil {
			a := x.([]any)
			for i, v := range a {
				a[i] = canonical(*f.item, v)
			}
		} else {
			m[k] = canonical(f.scalar, x)
		}
	}
	return m, nil
}
