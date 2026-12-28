package wasmplugin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const noticeEndpoint = "https://notify.example.net/v1/check"

func writeManifest(t *testing.T, api string, caps []string, rules any, guest hostFixture) (*Package, error) {
	t.Helper()
	fs := hostedFiles(t)
	for i, f := range fs {
		if f.name == "manifest.json" {
			var m map[string]any
			if err := json.Unmarshal(f.b, &m); err != nil {
				t.Fatal(err)
			}
			m["host_api"] = api
			m["capabilities"] = caps
			m["permissions"] = map[string]any{"http_write": rules}
			fs[i].b, _ = json.Marshal(m)
		} else if f.name == "plugin.wasm" {
			fs[i].b = guest.bytes()
		}
	}
	return ParsePackage(archive(t, fs))
}

func TestWriteManifestAndImmutableGrants(t *testing.T) {
	fixture := defaultFixture()
	rule := func(s string, methods ...string) any { return map[string]any{"url": s, "methods": methods} }
	rules := []any{rule(noticeEndpoint, "POST", "PATCH")}
	task := []string{"plugin.task"}
	for _, v := range []string{"2.0.0", "2.1.0", "^2.1.0"} {
		if _, err := writeManifest(t, v, task, rules, fixture); !errors.Is(err, ErrPackage) {
			t.Error(v, err)
		}
	}
	for _, v := range []string{"2.2.0", "^2.2.0"} {
		p, err := writeManifest(t, v, task, rules, fixture)
		if err != nil {
			t.Fatal(v, err)
		}
		p.Manifest.Permissions.HTTPWrite[0].Methods[0] = "DELETE"
		p.HostPermissions().HTTPWrite[0].Methods[0] = "PUT"
		if p.HostPermissions().HTTPWrite[0].Methods[0] != "POST" {
			t.Fatal("stored policy changed")
		}
	}
	if _, e := writeManifest(t, "2.2.0", []string{"dns.nameservers"}, rules, fixture); !errors.Is(e, ErrPackage) {
		t.Fatal(e)
	}
	for _, bad := range []any{nil, []any{}, []any{rule(noticeEndpoint)}, []any{rule(noticeEndpoint, "GET")}, []any{rule(noticeEndpoint, "POST", "POST")}, []any{rule(noticeEndpoint, "TRACE")}, []any{rule(noticeEndpoint, "put")}, []any{rule(noticeEndpoint, "POST"), rule(noticeEndpoint, "PUT")}, []any{map[string]any{"url": noticeEndpoint, "methods": []string{"POST"}, "headers": true}}} {
		if _, e := writeManifest(t, "2.2.0", task, bad, fixture); !errors.Is(e, ErrPackage) {
			t.Fatal("invalid rules accepted", bad, e)
		}
	}
	for _, badURL := range []string{"http://api.example.net/v1", "https://api.example.net:443/x", "https://*.example.net/x", "https://api.example.net/x/*", "https://api.example.net/x?q=2", "https://user@api.example.net/x", "https://api.example.net/%78", "https://api.example.net/a/../x", "https://127.0.0.1/x", "https://api.example.net/x#f", "https://api.example.net//x", "https://api.example.net/a%2Fx"} {
		if _, e := writeManifest(t, "2.2.0", task, []any{rule(badURL, "POST")}, fixture); !errors.Is(e, ErrPackage) {
			t.Fatal("invalid URL", badURL, e)
		}
	}
}

func TestWriteGuestCallsAreManualScopedAndBounded(t *testing.T) {
	rule := []any{map[string]any{"url": noticeEndpoint, "methods": []string{"POST", "PUT", "PATCH", "DELETE"}}}
	params := func(resource string, body any) string {
		m := map[string]any{"url": resource}
		if body != nil {
			m["body"] = body
		}
		b, _ := json.Marshal(m)
		return string(b)
	}
	msg := map[string]any{"status": "ready"}
	for _, c := range []struct {
		name, verb, p, action string
		nCalls, nDispatch     int
		ok                    bool
	}{
		{"post", "post", params(noticeEndpoint, msg), "run", 1, 1, true},
		{"put", "put", params(noticeEndpoint, msg), "run", 1, 1, true},
		{"patch", "patch", params(noticeEndpoint, msg), "run", 1, 1, true},
		{"delete", "delete", params(noticeEndpoint, nil), "run", 1, 1, true},
		{"scope", "post", params(noticeEndpoint, msg), "resolve_nameservers", 1, 0, false},
		{"once", "post", params(noticeEndpoint, msg), "run", 2, 1, false},
		{"missing-body", "post", params(noticeEndpoint, nil), "run", 1, 0, false},
		{"wrong-body", "post", params(noticeEndpoint, "data"), "run", 1, 0, false},
		{"delete-body", "delete", params(noticeEndpoint, msg), "run", 1, 0, false},
		{"wrong-path", "post", params(noticeEndpoint+"/another", msg), "run", 1, 0, false},
		{"wrong-origin", "post", params("https://different.example.net/v1/check", msg), "run", 1, 0, false},
		{"no-implicit-get", "get", params(noticeEndpoint, nil), "run", 1, 0, false},
		{"headers", "post", `{"url":"https://notify.example.net/v1/check","body":{},"headers":{}}`, "run", 1, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := defaultFixture()
			f.req = `{"method":"http.` + c.verb + `","params":` + c.p + `}`
			f.calls = c.nCalls
			input := []byte("{}")
			if c.action != "run" {
				input = []byte(`{"domain":"demo.example.net"}`)
				f.result = `{"nameservers":["ns1.example.net","ns2.example.net"]}`
			}
			p, e := writeManifest(t, "2.2.0", []string{"plugin.task", "dns.nameservers"}, rule, f)
			if e != nil {
				t.Fatal(e)
			}
			var dispatch int
			_, e = InvokeWithHost(context.Background(), p, "user", c.action, []byte("{}"), input, func(_ context.Context, scope, action, method string, b json.RawMessage) (json.RawMessage, error) {
				dispatch++
				if scope != "user" || action != "run" || method != "http."+c.verb {
					t.Fatal(scope, action, method)
				}
				return json.RawMessage(`{"status":204,"body":null}`), nil
			})
			if c.ok != (e == nil) || dispatch != c.nDispatch {
				t.Fatal(dispatch, e)
			}
		})
	}
	perms := Permissions{HTTPWrite: []HTTPWriteRule{{noticeEndpoint, []string{"POST"}}}}
	for _, raw := range []string{params(noticeEndpoint, map[string]string{"v": strings.Repeat("z", MaxHTTPWriteBody)}), `{"url":"https://notify.example.net/v1/check","body":{"a":1,"a":2}}`} {
		if _, _, ok := perms.ValidateHTTPWrite("POST", []byte(raw)); ok {
			t.Fatal("invalid body allowed")
		}
	}
}
