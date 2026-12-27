package wasmplugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

const samplePath = "examples/zone-policy/dist/zone-policy.ldplugin"

func sample(t *testing.T) []byte {
	t.Helper()
	b, e := os.ReadFile(samplePath)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func samplePackage(t *testing.T) *Package {
	t.Helper()
	p, e := ParsePackage(sample(t))
	if e != nil {
		t.Fatal(e)
	}
	return p
}

type contents struct {
	name string
	b    []byte
	mode os.FileMode
}

func entries(t *testing.T) []contents {
	t.Helper()
	base := sample(t)
	z, e := zip.NewReader(bytes.NewReader(base), int64(len(base)))
	if e != nil {
		t.Fatal(e)
	}
	var all []contents
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		all = append(all, contents{f.Name, b, 0644})
	}
	return all
}
func archive(t *testing.T, files []contents) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name}
		h.SetMode(f.mode)
		w, e := z.CreateHeader(h)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write(f.b); e != nil {
			t.Fatal(e)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func edit(t *testing.T, name string, fn func([]byte) []byte) []byte {
	fs := entries(t)
	for i := range fs {
		if fs[i].name == name {
			fs[i].b = fn(fs[i].b)
			return archive(t, fs)
		}
	}
	t.Fatal(name)
	return nil
}

func TestTinyGoArtifactScopes(t *testing.T) {
	p := samplePackage(t)
	if p.Manifest.ID != "zone-policy" || p.Manifest.Icon != "network" || p.Manifest.Version != "1.0.0" {
		t.Fatal(p.Manifest)
	}
	input := json.RawMessage(`{"domain":"TEST.Example.Net."}`)
	for _, scope := range []string{"user", "admin"} {
		for _, pool := range []string{"green", "blue"} {
			raw := json.RawMessage(`{ "pool": "` + pool + `" }`)
			b, e := InvokeScoped(context.Background(), p, scope, "resolve_nameservers", raw, input)
			if e != nil || string(b) != `{"nameservers":["`+pool+`1.example.net","`+pool+`2.example.net"]}` {
				t.Fatal(scope, pool, string(b), e)
			}
		}
	}
	// Without personal schema, the admin configuration must never stand in.
	p.user = nil
	if _, e := InvokeScoped(context.Background(), p, "user", "resolve_nameservers", []byte(`{"pool":"blue"}`), input); !errors.Is(e, ErrConfig) {
		t.Fatal(e)
	}
}
func TestEnforcedResourceBudget(t *testing.T) {
	p := samplePackage(t)
	// A standard finite integer countdown models a slow guest initializer. Set no
	// imports and do not touch any external service or mutable host resource.
	// Body: local i32; set to 1,000,000,000; repeat decrement until zero.
	longInit := []byte{1, 1, 0x7f, 0x41, 0x80, 0x94, 0xeb, 0xdc, 0x03, 0x21, 0, 0x03, 0x40, 0x20, 0, 0x41, 1, 0x6b, 0x22, 0, 0x0d, 0, 0x0b, 0x0b}
	// Tiny, valid friendly fixture module with 3 exports/typed no-op alloc+invoke.
	putU := func(n int) []byte {
		var b []byte
		for n >= 128 {
			b = append(b, byte(n)|0x80)
			n >>= 7
		}
		return append(b, byte(n))
	}
	sec := func(id byte, b []byte) []byte { return append(append([]byte{id}, putU(len(b))...), b...) }
	w := []byte{0, 97, 115, 109, 1, 0, 0, 0}
	w = append(w, sec(1, []byte{3, 0x60, 1, 0x7f, 1, 0x7f, 0x60, 2, 0x7f, 0x7f, 1, 0x7e, 0x60, 0, 0})...)
	w = append(w, sec(3, []byte{3, 0, 1, 2})...)
	w = append(w, sec(5, []byte{1, 0, 1})...)
	ex := []byte{4}
	for i, s := range []string{"alloc", "invoke", "_initialize", "memory"} {
		ex = append(ex, byte(len(s)))
		ex = append(ex, s...)
		if i < 3 {
			ex = append(ex, 0, byte(i))
		} else {
			ex = append(ex, 2, 0)
		}
	}
	w = append(w, sec(7, ex)...)
	bodies := []byte{3, 4, 0, 0x41, 1, 0x0b, 4, 0, 0x42, 0, 0x0b}
	bodies = append(bodies, putU(len(longInit))...)
	bodies = append(bodies, longInit...)
	w = append(w, sec(10, bodies)...)
	norm, ok := sanitizeWASM(w)
	if !ok || validateWASM(context.Background(), norm) != nil {
		t.Fatal("bad finite-work test fixture")
	}
	p.wasm = norm
	start := time.Now()
	_, e := InvokeScoped(context.Background(), p, "user", "resolve_nameservers", []byte(`{"pool":"blue"}`), []byte(`{"domain":"test.example.net"}`))
	if !errors.Is(e, ErrExecution) || time.Since(start) > 3*time.Second {
		t.Fatal("guest did not terminate within bounded execution", e, time.Since(start))
	}
}
func TestRefusesUnexpectedCapabilitiesAndPackageFiles(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"network", `"network": []`, `"network":["example.net"]`},
		{"secret", `"secrets": false`, `"secrets":true`},
		{"storage", `"storage": false`, `"storage":true`},
		{"other cap", `"dns.nameservers"`, `"billing.charge"`},
		{"api", `"^2.0.0"`, `"^4.0.0"`},
		{"entry", `"plugin.wasm"`, `"nested/plugin.wasm"`},
		{"alias", `"id":`, `"ID":`},
		{"duplicate", `"runtime": "wasm"`, `"runtime":"none","runtime":"wasm"`},
		{"bad-icon", `"network",`, `"https://example.net/icon.svg",`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := edit(t, "manifest.json", func(x []byte) []byte {
				if !bytes.Contains(x, []byte(tc.from)) {
					t.Fatal("fixture mismatch")
				}
				return bytes.Replace(x, []byte(tc.from), []byte(tc.to), 1)
			})
			if p, e := ParsePackage(b); e == nil || p != nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
	for _, c := range []contents{{"../README.md", []byte("text"), 0644}, {"README.md", []byte("text"), os.ModeSymlink | 0777}, {"plugin.wasm", []byte("second"), 0644}, {"icon.svg", []byte("inert"), 0644}, {"README.md", bytes.Repeat([]byte("x"), MaxConfigSize+1), 0644}} {
		if _, e := ParsePackage(archive(t, append(entries(t), c))); e == nil {
			t.Fatal("accepted disallowed file", c.name)
		}
	}
	for _, b := range [][]byte{nil, sample(t)[:30], append(sample(t), 1), make([]byte, MaxPackageSize+1)} {
		if _, e := ParsePackage(b); e == nil {
			t.Fatal("accepted invalid zip")
		}
	}
	if _, e := ParsePackage(edit(t, "plugin.wasm", func(b []byte) []byte { return []byte("not wasm") })); e == nil {
		t.Fatal("accepted invalid wasm")
	}
}
func TestStaticModuleLimits(t *testing.T) {
	// Standard WASM declarations: tests reject unsupported imports and start
	// sections before compilation. Nothing is instantiated or called.
	header := []byte{0, 97, 115, 109, 1, 0, 0, 0}
	for _, sec := range [][]byte{
		{2, 9, 1, 3, 'e', 'n', 'v', 1, 'f', 0, 0},     // any function import
		{2, 10, 1, 3, 'e', 'n', 'v', 1, 'm', 2, 0, 1}, // any memory import
		{8, 1, 0}, {5, 4, 1, 0, 0x81, 1}, // start / memory beyond the host cap
		{4, 4, 1, 0x70, 0, 1}, // table without an enforced safe maximum
	} {
		if _, ok := sanitizeWASM(append(bytes.Clone(header), sec...)); ok {
			t.Fatal("accepted unsupported module declaration")
		}
	}
}
func TestInputOutputAndAdmission(t *testing.T) {
	p := samplePackage(t)
	cfg := []byte(`{"pool":"green"}`)
	for _, in := range []string{`{"domain":"localhost"}`, `{"domain":"127.0.0.1"}`, `{"domain":"a.example","extra":1}`, `{"domain":"first.example","domain":"second.example"}`, `{"domain":"x。example"}`} {
		_, e := InvokeScoped(context.Background(), p, "user", "resolve_nameservers", cfg, []byte(in))
		if !errors.Is(e, ErrRequest) {
			t.Fatal(in, e)
		}
	}
	if _, e := InvokeScoped(context.Background(), p, "user", "register", cfg, []byte(`{"domain":"valid.example"}`)); !errors.Is(e, ErrRequest) {
		t.Fatal(e)
	}
	for _, out := range []string{`{"nameservers":["ns1.example"]}`, `{"nameservers":["Ns1.example.","ns1.example"]}`, `{"nameservers":["ns1.example","ns2.example"],"extra":"x"}`, `{"nameservers":["ns1.example",3]}`} {
		if _, e := output([]byte(out)); e == nil {
			t.Fatal("accepted unexpected result")
		}
	}
	b, e := output([]byte(`{"nameservers":["NS1.example.","nS2.Example"]}`))
	if e != nil || string(b) != `{"nameservers":["ns1.example","ns2.example"]}` {
		t.Fatal(e, string(b))
	}
	var count int
	for takeSlot() {
		count++
	}
	defer func() {
		for i := 0; i < count; i++ {
			freeSlot()
		}
	}()
	if count != 4 {
		t.Fatal("capacity", count)
	}
	if _, e := ParsePackage(sample(t)); !errors.Is(e, ErrBusy) {
		t.Fatal(e)
	}
	if _, e := InvokeScoped(context.Background(), p, "user", "resolve_nameservers", cfg, []byte(`{"domain":"valid.example"}`)); !errors.Is(e, ErrBusy) {
		t.Fatal(e)
	}
}
func TestSchemaContract(t *testing.T) {
	schema := `{"type":"object","additionalProperties":false,"required":["region","limit","active","tags"],"properties":{"region":{"type":"string","minLength":2,"maxLength":8,"enum":["west","east"]},"limit":{"type":"integer","minimum":-1,"maximum":10},"active":{"type":"boolean"},"tags":{"type":"array","minItems":1,"maxItems":3,"items":{"type":"string","maxLength":5}}}}`
	s, e := parseSchema([]byte(schema))
	if e != nil {
		t.Fatal(e)
	}
	good := `{"region":"west","limit":2,"active":true,"tags":["a"]}`
	if !s.valid([]byte(good)) {
		t.Fatal("valid data rejected")
	}
	for _, r := range [][2]string{{"west", "other"}, {"true", "2"}, {`"limit":2`, `"limit":11`}, {`["a"]`, "[]"}, {`["a"]`, `["longer"]`}, {`"limit":2`, `"limit":2,"other":"x"`}, {`"limit":2`, `"limit":1,"limit":2`}, {`"active":true,`, ""}} {
		if s.valid([]byte(strings.Replace(good, r[0], r[1], 1))) {
			t.Fatal(r)
		}
	}
	for _, r := range [][2]string{{"region", "apiToken"}, {`"type":"string"`, `"type":"string","format":"password"`}, {`"type":"string"`, `"type":"string","writeOnly":true`}, {`"additionalProperties":false`, `"additionalProperties":true`}, {`"maxLength":8`, `"maxLength":9000`}, {`"minimum":-1`, `"minimum":22`}, {`"region"`, `"constructor"`}} {
		if _, e := parseSchema([]byte(strings.ReplaceAll(schema, r[0], r[1]))); e == nil {
			t.Fatal(r)
		}
	}
}
