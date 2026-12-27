// Package wasmplugin validates and runs bounded, compute-only Lezi Domains plugins.
// The host never instantiates WASI or exposes I/O, credentials or a Go plugin loader.
package wasmplugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrPackage   = errors.New("invalid or unsupported plugin package")
	ErrSchema    = errors.New("unsupported configuration schema")
	ErrConfig    = errors.New("configuration does not match the plugin schema")
	ErrRequest   = errors.New("invalid plugin action or input")
	ErrModule    = errors.New("invalid or unsupported WebAssembly module")
	ErrExecution = errors.New("plugin execution failed")
	ErrResult    = errors.New("invalid plugin result")
	ErrBusy      = errors.New("plugin capacity temporarily exhausted")
)

// Parse once into exact-key maps. Standard encoding/json silently accepts duplicate
// keys and case-insensitive struct fields; neither is a valid permission declaration.
func readJSON(raw []byte, limit int) (any, bool) {
	if len(raw) == 0 || len(raw) > limit || !utf8.Valid(raw) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	budget := 1024
	var read func(int) (any, bool)
	read = func(depth int) (any, bool) {
		budget--
		if depth > 12 || budget < 0 {
			return nil, false
		}
		t, err := dec.Token()
		if err != nil {
			return nil, false
		}
		switch t {
		case json.Delim('{'):
			m := map[string]any{}
			for dec.More() {
				kt, e := dec.Token()
				k, ok := kt.(string)
				if e != nil || !ok || len(k) > 128 {
					return nil, false
				}
				if _, exists := m[k]; exists {
					return nil, false
				}
				v, ok := read(depth + 1)
				if !ok {
					return nil, false
				}
				m[k] = v
			}
			end, e := dec.Token()
			return m, e == nil && end == json.Delim('}')
		case json.Delim('['):
			a := []any{}
			for dec.More() {
				v, ok := read(depth + 1)
				if !ok {
					return nil, false
				}
				a = append(a, v)
			}
			end, e := dec.Token()
			return a, e == nil && end == json.Delim(']')
		default:
			switch t.(type) {
			case nil, string, bool, json.Number:
				return t, true
			}
			return nil, false
		}
	}
	v, ok := read(0)
	if !ok {
		return nil, false
	}
	if _, e := dec.Token(); e != io.EOF {
		return nil, false
	}
	return v, true
}

func only(m map[string]any, allowed ...string) bool {
	if m == nil {
		return false
	}
	for k := range m {
		ok := false
		for _, a := range allowed {
			if k == a {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
func safeText(s string, n int) bool {
	return s != "" && utf8.RuneCountInString(s) <= n && !strings.ContainsAny(s, "<>") && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}
func optionalText(m map[string]any, k string, n int) bool {
	if x, ok := m[k]; ok {
		s, ok := x.(string)
		return ok && safeText(s, n)
	}
	return true
}
