package wasmplugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const hostExample = "examples/workspace-check/dist/workspace-check.ldplugin"

func hostedFiles(t *testing.T) (fs []contents) {
	t.Helper()
	b, err := os.ReadFile(hostExample)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		fs = append(fs, contents{f.Name, b, 0644})
	}
	return
}
func hostedPackage(t *testing.T, per map[string]any, caps []string, module []byte) (*Package, error) {
	t.Helper()
	fs := hostedFiles(t)
	for i, f := range fs {
		switch f.name {
		case "manifest.json":
			var obj map[string]any
			if err := json.Unmarshal(f.b, &obj); err != nil {
				t.Fatal(err)
			}
			if per != nil {
				obj["permissions"] = per
			}
			if caps != nil {
				obj["capabilities"] = caps
			}
			objb, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			fs[i].b = objb
		case "plugin.wasm":
			if module != nil {
				fs[i].b = module
			}
		}
	}
	return ParsePackage(archive(t, fs))
}

func TestHostedDeclaration(t *testing.T) {
	valid := map[string]any{"network": []string{"api.example.net"}, "domain_read": true, "storage": true, "secrets": false}
	p, err := hostedPackage(t, valid, []string{"plugin.task", "dns.nameservers"}, nil)
	if err != nil || !p.HasCapability("plugin.task") || !p.HasCapability("dns.nameservers") || !p.HostPermissions().Any() {
		t.Fatal(err)
	}
	// The public metadata and copies returned to callers are not authority.
	p.HostPermissions().Network[0] = "ignored.example.org"
	p.Manifest.Permissions.Network[0] = "ignored.example.com"
	p.Manifest.Capabilities[0] = "billing.charge"
	if p.HostPermissions().Network[0] != "api.example.net" || p.HasCapability("billing.charge") || !p.HasCapability("plugin.task") {
		t.Fatal("mutable authorization")
	}
	for _, x := range []map[string]any{
		{"network": []string{"api.example.net", "api.example.net"}}, {"network": []string{"*.example.net"}},
		{"network": []string{"LOCALHOST"}}, {"network": []string{"api.example.net:443"}}, {"network": []string{"127.0.0.1"}},
		{"network": []string{"api.local"}}, {"network": []string{"node.cluster.internal"}}, {"network": []string{"api.example.net."}},
		{"network": []string{"dn.12"}}, {"network": []int{1}}, {"network": nil}, {"secrets": true}, {"storage": 1},
		{"domain_read": nil}, {"Domain_Read": true}, {"filesystem": true}, {"network": strings.Repeat("a", 300)},
		{"network": strings.Split("a.net b.net c.net d.net e.net f.net g.net h.net i.net", " ")},
	} {
		if _, e := hostedPackage(t, x, nil, nil); !errors.Is(e, ErrPackage) {
			t.Errorf("accepted %v: %v", x, e)
		}
	}
	for _, caps := range [][]string{{}, {"plugin.task", "plugin.task"}, {"dns.write"}, {"unknown.task", "plugin.task"}} {
		if _, e := hostedPackage(t, valid, caps, nil); !errors.Is(e, ErrPackage) {
			t.Fatal(caps, e)
		}
	}
	if _, e := hostedPackage(t, map[string]any{}, nil, nil); !errors.Is(e, ErrModule) {
		t.Fatal("import not bound to declared permissions", e)
	}
	if _, e := hostedPackage(t, valid, nil, samplePackage(t).wasm); !errors.Is(e, ErrModule) {
		t.Fatal("permissions without declared import", e)
	}
	p, err = hostedPackage(t, map[string]any{}, []string{"plugin.task"}, samplePackage(t).wasm)
	if err != nil {
		t.Fatal("an import-free task without permissions must be loadable", err)
	}
}

func TestActuallyInvokesGuestImport(t *testing.T) {
	p, err := hostedPackage(t, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	host := func(_ context.Context, scope, action, method string, params json.RawMessage) (json.RawMessage, error) {
		if scope != "user" || action != "run" {
			t.Fatal(scope, action)
		}
		calls = append(calls, method+" "+string(params))
		switch method {
		case "storage.get":
			return json.RawMessage(` { "found" : true, "value": "yes" } `), nil
		case "domain.read":
			return json.RawMessage(`{"domain":"demo.example.net","kind":"external","status":"active"}`), nil
		case "storage.set":
			return json.RawMessage(`{"stored":true}`), nil
		}
		return nil, errors.New("unhandled fixture")
	}
	in := func(b string) (string, error) {
		r, e := InvokeWithHost(context.Background(), p, "user", "run", []byte("{}"), []byte(b), host)
		return string(r), e
	}
	if out, e := in("{}"); e != nil || !strings.Contains(out, "previous private marker was found") {
		t.Fatal(out, e)
	}
	if got := strings.Join(calls, ";"); got != `storage.get {"key":"visited"};storage.set {"key":"visited","value":"yes"}` {
		t.Fatal(got)
	}
	calls = nil
	if out, e := in(`{"domain":"DEMO.EXAMPLE.NET."}`); e != nil || !strings.Contains(out, "Selected domain verified") {
		t.Fatal(out, e)
	}
	if got := strings.Join(calls, ";"); got != `storage.get {"key":"visited"};domain.read {};storage.set {"key":"visited","value":"yes"}` {
		t.Fatal(got)
	}
	for _, in := range []string{`{"domain_id":123}`, `{"domain":null}`, `{"domain":""}`} {
		if _, e := InvokeWithHost(context.Background(), p, "user", "run", []byte("{}"), []byte(in), host); !errors.Is(e, ErrRequest) {
			t.Fatal(in, e)
		}
	}
	if _, e := InvokeScoped(context.Background(), p, "user", "run", []byte("{}"), []byte("{}")); !errors.Is(e, ErrRequest) {
		t.Fatal("missing explicit broker", e)
	}
	if _, e := InvokeWithHost(context.Background(), p, "user", "resolve_nameservers", []byte("{}"), []byte(`{"domain":"demo.example.net"}`), host); !errors.Is(e, ErrRequest) {
		t.Fatal("wrong capability", e)
	}
}

// Functional ABI fixture: exports standard alloc/invoke/_initialize; one
// fixed host request, no system imports, network, DB calls or real domain.
type hostFixture struct {
	module, name        string
	importParams, calls int
	phase               string
	req, result         string
	in, n, out, cap     int
}

func defaultFixture() hostFixture {
	return hostFixture{hostModule, hostImport, 4, 1, "invoke", `{"method":"storage.get","params":{"key":"demo"}}`, `{"message":"ready"}`, 32, -1, 1200, 512}
}
func uleb(n uint64) []byte {
	var b []byte
	for n >= 128 {
		b = append(b, byte(n)|0x80)
		n >>= 7
	}
	return append(b, byte(n))
}
func sleb(n uint64) []byte {
	b := uleb(n)
	if b[len(b)-1]&0x40 != 0 {
		b[len(b)-1] |= 0x80
		b = append(b, 0)
	}
	return b
}
func lp(b []byte) []byte { return append(uleb(uint64(len(b))), b...) }
func (f hostFixture) bytes() []byte {
	w := []byte{0, 97, 115, 109, 1, 0, 0, 0}
	section := func(id byte, data []byte) { w = append(w, id); w = append(w, lp(data)...) }
	types := []byte{4, 0x60, byte(f.importParams)}
	for i := 0; i < f.importParams; i++ {
		types = append(types, 0x7f)
	}
	types = append(types, 1, 0x7f, 0x60, 1, 0x7f, 1, 0x7f, 0x60, 2, 0x7f, 0x7f, 1, 0x7e, 0x60, 0, 0)
	section(1, types)
	im := append([]byte{1}, lp([]byte(f.module))...)
	im = append(im, lp([]byte(f.name))...)
	section(2, append(im, 0, 0))
	section(3, []byte{3, 1, 2, 3})
	section(5, []byte{1, 1, 1, 1})
	exports := []byte{4}
	for i, name := range []string{"alloc", "invoke", "_initialize", "memory"} {
		exports = append(exports, lp([]byte(name))...)
		if i == 3 {
			exports = append(exports, 2, 0)
		} else {
			exports = append(exports, 0, byte(i+1))
		}
	}
	section(7, exports)
	code := []byte{3}
	for _, phase := range []string{"alloc", "invoke", "_initialize"} {
		body := []byte{0}
		if phase == f.phase {
			for i := 0; i < f.calls; i++ {
				n := f.n
				if n < 0 {
					n = len(f.req)
				}
				args := []int{f.in, n, f.out, f.cap}
				for _, x := range args[:f.importParams] {
					body = append(body, 0x41)
					body = append(body, sleb(uint64(x))...)
				}
				body = append(body, 0x10, 0, 0x1a)
			}
		}
		switch phase {
		case "alloc":
			body = append(body, 0x41)
			body = append(body, sleb(8192)...)
		case "invoke":
			body = append(body, 0x42)
			body = append(body, sleb(uint64(512)<<32|uint64(len(f.result)))...)
		}
		code = append(code, lp(append(body, 0x0b))...)
	}
	section(10, code)
	d := []byte{2}
	for _, x := range []struct {
		offset int
		value  string
	}{{32, f.req}, {512, f.result}} {
		d = append(d, 0, 0x41)
		d = append(d, sleb(uint64(x.offset))...)
		d = append(d, 0x0b)
		d = append(d, lp([]byte(x.value))...)
	}
	section(11, d)
	return w
}

func TestImportedABIBounds(t *testing.T) {
	for _, f := range []func(*hostFixture){
		func(f *hostFixture) { f.module = "other" }, func(f *hostFixture) { f.name = "get" },
		func(f *hostFixture) { f.importParams = 3 },
	} {
		v := defaultFixture()
		f(&v)
		if _, e := hostedPackage(t, nil, nil, v.bytes()); !errors.Is(e, ErrModule) {
			t.Fatal("wrong import admitted", e)
		}
	}
	run := func(t *testing.T, f hostFixture, callback HostCall) (json.RawMessage, error) {
		t.Helper()
		p, e := hostedPackage(t, nil, nil, f.bytes())
		if e != nil {
			t.Fatal(e)
		}
		return InvokeWithHost(context.Background(), p, "user", "run", []byte("{}"), []byte("{}"), callback)
	}
	for _, tc := range []struct {
		name      string
		change    func(*hostFixture)
		permitted int
	}{
		{"initializer", func(f *hostFixture) { f.phase = "_initialize" }, 0},
		{"allocator", func(f *hostFixture) { f.phase = "alloc" }, 0},
		{"request-bounds", func(f *hostFixture) { f.in = 65530 }, 0},
		{"response-bounds", func(f *hostFixture) { f.out = 65534 }, 0},
		{"zero-response", func(f *hostFixture) { f.cap = 0 }, 0},
		{"request-size", func(f *hostFixture) { f.n = maxHostRequest + 1 }, 0},
		{"response-size", func(f *hostFixture) { f.cap = maxHostResponse + 1 }, 0},
		{"too-small-for-valid-result", func(f *hostFixture) { f.cap = 1 }, 1},
		{"call-quota", func(f *hostFixture) { f.calls = maxHostCalls + 1 }, maxHostCalls},
		{"unknown-method", func(f *hostFixture) { f.req = `{"method":"other","params":{}}` }, 0},
		{"extra-principal", func(f *hostFixture) { f.req = `{"method":"storage.get","params":{"key":"k","owner":"other"}}` }, 0},
		{"missing-permission", func(f *hostFixture) { f.req = `{"method":"http.get","params":{"url":"https://api.example.net/"}}` }, 0},
		{"bad-envelope", func(f *hostFixture) { f.req = `{"method":"storage.get","method":"storage.get","params":{"key":"k"}}` }, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := defaultFixture()
			tc.change(&f)
			n := 0
			b, e := run(t, f, func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
				n++
				return json.RawMessage(`{"found":false}`), nil
			})
			if !errors.Is(e, ErrExecution) || b != nil || n != tc.permitted {
				t.Fatal(string(b), e, n)
			}
		})
	}
	f := defaultFixture()
	f.calls = maxHostCalls
	n := 0
	if b, e := run(t, f, func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
		n++
		return json.RawMessage(`{"found":false}`), nil
	}); e != nil || string(b) != f.result || n != maxHostCalls {
		t.Fatal(string(b), e, n)
	}
	for _, r := range []string{`{"found":false,"diagnostic":"internal detail"}`, `{"found":true}`, `not json`} {
		if b, e := run(t, defaultFixture(), func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(r), nil
		}); b != nil || !errors.Is(e, ErrExecution) {
			t.Fatal(string(b), e)
		}
	}
	onError := func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
		return nil, errors.New("private provider details")
	}
	if b, e := run(t, defaultFixture(), onError); b != nil || e != ErrExecution {
		t.Fatal(b, e)
	}
	onPanic := func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
		panic("private provider details")
	}
	if b, e := run(t, defaultFixture(), onPanic); b != nil || e != ErrExecution {
		t.Fatal(b, e)
	}
}

func TestVersionedActionPolicies(t *testing.T) {
	test := func(method string, params map[string]any, reply string, allow bool) {
		t.Helper()
		f := defaultFixture()
		b, _ := json.Marshal(map[string]any{"method": method, "params": params})
		f.req = string(b)
		p, e := hostedPackage(t, map[string]any{"network": []string{"api.example.net"}, "domain_read": true, "storage": true}, nil, f.bytes())
		if e != nil {
			t.Fatal(e)
		}
		calls := 0
		v, e := InvokeWithHost(context.Background(), p, "admin", "run", []byte("{}"), []byte(`{"domain":"demo.example.net"}`), func(_ context.Context, _, _, got string, _ json.RawMessage) (json.RawMessage, error) {
			calls++
			if got != method {
				t.Fatal(got)
			}
			return []byte(reply), nil
		})
		if allow && (e != nil || string(v) != f.result || calls != 1) || !allow && (!errors.Is(e, ErrExecution) || v != nil) {
			t.Fatal(method, params, string(v), e, calls)
		}
	}
	test("domain.read", map[string]any{}, `{"domain":"demo.example.net","kind":"external","status":"active"}`, true)
	test("domain.read", map[string]any{}, `{"domain":"different.example.net","kind":"external","status":"active"}`, false)
	test("domain.read", map[string]any{"domain": "different.example.net"}, "{}", false)
	test("storage.set", map[string]any{"key": "seen", "value": "yes"}, `{"stored":true}`, true)
	test("storage.set", map[string]any{"key": "seen", "value": strings.Repeat("a", maxStoreValue+1)}, `{"stored":true}`, false)
	test("http.get", map[string]any{"url": "https://api.example.net/v1?count=1"}, `{"status":200,"body":{"count":1}}`, true)
	test("http.get", map[string]any{"url": "https://api.example.net/"}, `{"status":200,"body":true,"headers":{}}`, false)
	test("http.get", map[string]any{"url": "https://api.example.net/"}, `{"status":404,"body":null}`, true)
	test("http.get", map[string]any{"url": "https://api.example.net/"}, `{"status":404,"body":"upstream detail"}`, false)
	test("http.get", map[string]any{"url": "https://api.example.net/"}, `{"status":302,"body":null}`, false)
	for _, url := range []string{"http://api.example.net", "https://another.example.net/", "https://api.example.net:443/", "https://u@api.example.net", "https://api.example.net/#frag", "https://[::1]/", "https://api.example.net.local/", "https://api.example.net./"} {
		test("http.get", map[string]any{"url": url}, "{}", false)
	}
	test("http.get", map[string]any{"url": "https://api.example.net", "headers": map[string]string{"x-demo": "value"}}, "{}", false)
	f := defaultFixture()
	f.req = `{"method":"storage.set","params":{"key":"seen","value":"yes"}}`
	f.result = `{"nameservers":["one.example.net","two.example.net"]}`
	p, e := hostedPackage(t, nil, []string{"dns.nameservers", "plugin.task"}, f.bytes())
	if e != nil {
		t.Fatal(e)
	}
	_, e = InvokeWithHost(context.Background(), p, "admin", "resolve_nameservers", []byte("{}"), []byte(`{"domain":"demo.example.net"}`), func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
		t.Fatal("write reached a DNS preview")
		return nil, nil
	})
	if e != ErrExecution {
		t.Fatal(e)
	}
	for _, res := range []string{`{"message":"  "}`, `{"message":"<b>markup</b>"}`, `{"message":"ok","extra":1}`, `{"message":"bad\nline"}`, `{"message":` + strconv.Quote(strings.Repeat("期", 513)) + `}`} {
		f := defaultFixture()
		f.result = res
		p, e := hostedPackage(t, nil, nil, f.bytes())
		if e != nil {
			t.Fatal(e)
		}
		b, e := InvokeWithHost(context.Background(), p, "user", "run", []byte("{}"), []byte("{}"), func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
			return []byte(`{"found":false}`), nil
		})
		if b != nil || e != ErrResult {
			t.Fatal(res, string(b), e)
		}
	}
}

func TestHostedDeadlineAndCancellation(t *testing.T) {
	p, e := hostedPackage(t, nil, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	check := func(ctx context.Context, _, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > hostedTime {
			t.Fatal("unbounded callback")
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Millisecond)
	defer cancel()
	start := time.Now()
	b, e := InvokeWithHost(ctx, p, "user", "run", []byte("{}"), []byte("{}"), check)
	if b != nil || e != ErrExecution || time.Since(start) > time.Second {
		t.Fatal(b, e, time.Since(start))
	}
}

// Stable, reproducible integration-test packages for exercising full HTTP/DB
// routes, including rollback. These are not SDK examples or install suggestions.
func TestReproducibleHostRouteFixtures(t *testing.T) {
	for _, tc := range []struct {
		id, cap, request, result string
		perms                    map[string]any
	}{
		{"qa-http-notice", "plugin.task", `{"method":"http.post","params":{"url":"https://api.example.com/v1/notices","body":{"status":"ready"}}}`, `{"message":"notice dispatched"}`, map[string]any{"http_write": []any{map[string]any{"url": "https://api.example.com/v1/notices", "methods": []string{"POST"}}}}},
		{"qa-dns-read", "dns.nameservers", `{"method":"domain.read","params":{}}`, `{"nameservers":["ns1.example.net","ns2.example.net"]}`, map[string]any{"domain_read": true}},
		{"qa-reject-write", "dns.nameservers", `{"method":"storage.set","params":{"key":"visited","value":"rejected"}}`, `{"nameservers":["ns1.example.net","ns2.example.net"]}`, map[string]any{"storage": true}},
		{"qa-task-rollback", "plugin.task", `{"method":"storage.set","params":{"key":"visited","value":"rollback"}}`, `{"unexpected":"not a task result"}`, map[string]any{"storage": true}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			f := defaultFixture()
			f.req = tc.request
			f.result = tc.result
			fs := hostedFiles(t)
			for i, file := range fs {
				switch file.name {
				case "plugin.wasm":
					fs[i].b = f.bytes()
				case "manifest.json":
					var m map[string]any
					if err := json.Unmarshal(file.b, &m); err != nil {
						t.Fatal(err)
					}
					m["id"] = tc.id
					if tc.perms["http_write"] != nil {
						m["host_api"] = "2.2.0"
					}
					m["name"] = "Integration fixture"
					m["capabilities"] = []string{tc.cap}
					m["permissions"] = tc.perms
					m["description"] = "Deterministic synthetic integration fixture, not for installation."
					b, err := json.Marshal(m)
					if err != nil {
						t.Fatal(err)
					}
					fs[i].b = b
				}
			}
			blob := archive(t, fs)
			if _, err := ParsePackage(blob); err != nil {
				t.Fatal(err)
			}
			path := "testdata/host/" + tc.id + ".ldplugin"
			if os.Getenv("LDPLUGIN_REGEN_HOST_FIXTURES") == "1" {
				if err := os.MkdirAll("testdata/host", 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, blob, 0644); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(blob, saved) {
				t.Fatal("committed fixture differs from its source", err)
			}
		})
	}
}
