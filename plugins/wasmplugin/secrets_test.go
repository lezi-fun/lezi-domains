package wasmplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

const personalSchema = `{"type":"object","additionalProperties":false,"properties":{"api_token":{"type":"string","writeOnly":true},"label":{"type":"string"}}}`
const siteSchema = `{"type":"object","additionalProperties":false,"required":["site_key"],"properties":{"site_key":{"type":"string","writeOnly":true,"minLength":3}}}`
const personalConfig = `{"api_token":"unique-key-982","label":"hello"}`

func secretPackage(t *testing.T, version, perms, admin, user string, guest hostFixture) (*Package, error) {
	t.Helper()
	files := hostedFiles(t)
	for i, file := range files {
		switch file.name {
		case "manifest.json":
			var m map[string]any
			if err := json.Unmarshal(file.b, &m); err != nil {
				t.Fatal(err)
			}
			m["host_api"] = version
			m["permissions"] = json.RawMessage(perms)
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			files[i].b = raw
		case "config.schema.json":
			files[i].b = []byte(admin)
		case "user-config.schema.json":
			files[i].b = []byte(user)
		case "plugin.wasm":
			files[i].b = guest.bytes()
		}
	}
	return ParsePackage(archive(t, files))
}

func TestSecretDeclarationAndScope(t *testing.T) {
	const empty = `{"type":"object","additionalProperties":false,"properties":{}}`
	const read = `{"secrets":true}`
	const header = `{"network":["api.example.com"],"authorization":true}`
	for _, tc := range []struct{ version, perms, admin, user string }{
		{"2.2.0", read, siteSchema, personalSchema}, {"2.2.0", header, siteSchema, personalSchema},
		{"2.3.0", read, empty, empty}, {"2.3.0", `{"authorization":true}`, siteSchema, personalSchema},
		{"2.3.0", `{"network":["api.example.com"],"authorization":"true"}`, siteSchema, personalSchema},
		{"2.3.0", `{"storage":true}`, siteSchema, personalSchema},
	} {
		if _, e := secretPackage(t, tc.version, tc.perms, tc.admin, tc.user, defaultFixture()); e == nil {
			t.Fatal("accepted invalid permission", tc)
		}
	}
	for _, field := range []string{
		`{"type":"string"}`, `{"type":"string","writeOnly":false}`, `{"type":"integer","writeOnly":true}`,
		`{"type":"string","writeOnly":true,"default":"x"}`, `{"type":"string","writeOnly":true,"enum":["a"]}`,
		`{"type":"string","writeOnly":true,"format":"hostname"}`, `{"type":"string","writeOnly":true,"maxLength":2049}`,
		`{"type":"array","items":{"type":"string","writeOnly":true}}`,
	} {
		if _, err := parseConfigSchema([]byte(strings.Replace(personalSchema, `{"type":"string","writeOnly":true}`, field, 1)), true); err == nil {
			t.Fatal(field)
		}
	}
	if _, err := parseSchema([]byte(siteSchema)); err == nil {
		t.Fatal("accepted a secret in a domain form")
	}
	p, err := secretPackage(t, "^2.3.0", read, siteSchema, personalSchema, defaultFixture())
	if err != nil {
		t.Fatal(err)
	}
	if !p.HostPermissions().Any() || !slices.Equal(p.SecretKeys("admin"), []string{"site_key"}) || !slices.Equal(p.SecretKeys("user"), []string{"api_token"}) {
		t.Fatal("bad review metadata")
	}
	if p.ValidateConfig("admin", []byte(`{}`)) == nil || p.ValidateConfig("admin", []byte(`{"site_key":"xy"}`)) == nil {
		t.Fatal("missing or short required key")
	}
	for _, v := range []string{"", "  ", "newline\r\n", "zero\u0000", "invisible\u200b", strings.Repeat("a", 2049), strings.Repeat("令", 700)} {
		raw, _ := json.Marshal(map[string]string{"api_token": v})
		if _, err := p.BindSecrets("user", raw); err == nil {
			t.Fatal("accepted invalid credential")
		}
	}
	config, secrets := p.splitConfig("user", []byte(personalConfig))
	if len(config) != 1 || config["label"] != "hello" {
		t.Fatal("ordinary guest config must exclude writeOnly fields")
	}
	encoded, _ := json.Marshal(secrets)
	if string(encoded) != "{}" {
		t.Fatal("secret values serialized")
	}
	for _, key := range []string{"label", "site_key", "PLUGIN_ENCRYPTION_KEY", "other.api_token", "Api_Token"} {
		if _, err := secrets.Read(p.HostPermissions(), key); err == nil {
			t.Fatal("unscoped read", key)
		}
	}
	optional, err := p.BindSecrets("user", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := optional.Read(p.HostPermissions(), "api_token"); err != nil || string(out) != `{"found":false}` {
		t.Fatal(err)
	}
	p, err = secretPackage(t, "2.3.0", header, siteSchema, personalSchema, defaultFixture())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Read(p.HostPermissions(), "api_token"); err == nil {
		t.Fatal("header-only permission disclosed plaintext")
	}
}

func TestGuestSecretCalls(t *testing.T) {
	const read = `{"method":"secrets.get","params":{"key":"api_token"}}`
	const headers = `{"method":"http.get","params":{"url":"https://api.example.com/check","headers":{"Authorization":{"secret":"api_token"}}}}`
	const both = `{"secrets":true,"authorization":true,"network":["api.example.com"],"storage":true}`
	const inject = `{"authorization":true,"network":["api.example.com"]}`
	for _, tc := range []struct {
		name, request, perms, result string
		calls                        int
		success                      bool
	}{
		{"read", read, both, "", 1, true}, {"no plaintext", read, inject, "", 0, false}, {"host injection", headers, inject, "", 1, true},
		{"scope", `{"method":"secrets.get","params":{"key":"site_key"}}`, both, "", 0, false},
		{"owner", `{"method":"secrets.get","params":{"key":"api_token","user":2}}`, both, "", 0, false},
		{"wrong reply", read, both, "", 1, false},
		{"echo", read, both, `{"message":"value unique\u002dkey-982"}`, 1, false},
		{"reflected header", headers, inject, "", 1, false},
		{"store", `{"method":"storage.set","params":{"key":"x","value":"unique-key-982"}}`, both, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := defaultFixture()
			f.req = tc.request
			if tc.result != "" {
				f.result = tc.result
			}
			p, e := secretPackage(t, "2.3.0", tc.perms, siteSchema, personalSchema, f)
			if e != nil {
				t.Fatal(e)
			}
			s, e := p.BindSecrets("user", []byte(personalConfig))
			if e != nil {
				t.Fatal(e)
			}
			calls := 0
			host := func(_ context.Context, scope, action, method string, params json.RawMessage) (json.RawMessage, error) {
				calls++
				if scope != "user" || action != "run" {
					t.Fatal(scope, action)
				}
				if method == "secrets.get" {
					if tc.name == "wrong reply" {
						return json.RawMessage(`{"found":true,"value":"wrong-account"}`), nil
					}
					if string(params) != `{"key":"api_token"}` {
						t.Fatal("unexpected key")
					}
					return s.Read(p.HostPermissions(), "api_token")
				}
				if method != "http.get" {
					t.Fatal(method)
				}
				if tc.name == "reflected header" {
					return json.RawMessage(`{"status":200,"body":{"echo":"Bearer unique\u002dkey-982"}}`), nil
				}
				return json.RawMessage(`{"status":200,"body":{}}`), nil
			}
			out, e := InvokeWithHost(context.Background(), p, "user", "run", []byte(personalConfig), []byte("{}"), host)
			denied := ErrExecution
			if tc.name == "echo" {
				denied = ErrResult
			}
			if calls != tc.calls || (tc.success && (e != nil || string(out) != f.result)) || (!tc.success && (!errors.Is(e, denied) || out != nil)) {
				t.Fatalf("got %d calls, err %v", calls, e)
			}
		})
	}
}

func TestAuthorizationRequest(t *testing.T) {
	const url = "https://api.example.com/v1"
	p := Permissions{Network: []string{"api.example.com"}, Authorization: true, HTTPWrite: []HTTPWriteRule{{URL: url, Methods: []string{"POST", "DELETE"}}}}
	s := SecretValues{fields: map[string]string{"api_token": "unique-key-982"}}
	for _, tc := range []struct{ verb, headers, expected string }{
		{"GET", `{"Authorization":{"secret":"api_token"}}`, "Bearer unique-key-982"},
		{"GET", `{"authorization":"Basic dGVzdA=="}`, "Basic dGVzdA=="},
		{"POST", `{"AUTHORIZATION":{"scheme":"Token","secret":"api_token"}}`, "Token unique-key-982"},
		{"DELETE", `{"Authorization":{"scheme":"","secret":"api_token"}}`, "unique-key-982"},
	} {
		q := `{"url":"` + url + `","headers":` + tc.headers
		if tc.verb == "POST" {
			q += `,"body":{"zone":"example.com"}`
		}
		raw := json.RawMessage(q + "}")
		clean, auth, ok := p.PrepareHTTP(tc.verb, raw, s)
		if !ok || auth != tc.expected || bytes.Contains(clean, []byte("headers")) || bytes.Contains(clean, []byte("unique-key")) {
			t.Fatal(tc.verb)
		}
		no := p
		no.Authorization = false
		if _, _, ok = no.PrepareHTTP(tc.verb, raw, s); ok {
			t.Fatal("without grant")
		}
	}
	for _, h := range []string{
		`null`, `{}`, `{"Cookie":"x"}`, `{"Authorization":"x","authorization":"y"}`, `{"Authorization":"x","Authorization":"y"}`,
		`{"Authorization":"x","Host":"evil.net"}`, `{"Authorization":["a"]}`, `{"Authorization":"X\r\nCookie: y"}`, `{"Authorization":" abc"}`,
		`{"Authorization":{"secret":"missing"}}`, `{"Authorization":{"secret":"api_token","scope":"admin"}}`,
		`{"Authorization":{"secret":"api_token","scheme":"Bad scheme"}}`, `{"Authorization":"` + strings.Repeat("x", 3073) + `"}`,
	} {
		raw := json.RawMessage(`{"url":"` + url + `","headers":` + h + "}")
		if _, _, ok := p.PrepareHTTP("GET", raw, s); ok {
			t.Fatal("accepted malformed header")
		}
	}
	for _, tc := range []struct{ method, url, body string }{
		{"GET", "https://other.example.com", ""}, {"GET", url + "?key=unique-key-982", ""},
		{"POST", url + "/other", `,"body":{}`}, {"PUT", url, `,"body":{}`}, {"POST", url, `,"body":{"key":"unique-key-982"}`},
	} {
		raw := json.RawMessage(`{"url":"` + tc.url + `","headers":{"Authorization":"Bearer example"}` + tc.body + "}")
		if _, _, ok := p.PrepareHTTP(tc.method, raw, s); ok {
			t.Fatal("authorization expanded request scope")
		}
	}
}

// Exercise the shipped TinyGo guest without sending tokens or traffic upstream.
func TestCloudflareTokenExample(t *testing.T) {
	b, err := os.ReadFile("examples/cloudflare-token/dist/cloudflare-token.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParsePackage(b)
	if err != nil {
		t.Fatal(err)
	}
	perm := p.HostPermissions()
	if !perm.Authorization || perm.Secrets || perm.Storage || perm.DomainRead || len(perm.HTTPWrite) != 0 || !slices.Equal(perm.Network, []string{"api.cloudflare.com"}) {
		t.Fatal("unexpected sample permissions")
	}
	cfg := json.RawMessage(`{"api_token":"fake-cf-value"}`)
	for _, tc := range []struct{ scope, reply, want string }{
		{"admin", `{"status":200,"body":{"success":true,"result":{"id":"private","status":"active"}}}`, "已确认令牌有效"},
		{"user", `{"status":200,"body":{"result":{"status":"active"},"success":true}}`, "已确认令牌有效"},
		{"user", `{"status":200,"body":{"success":false,"result":{"status":"active"}}}`, "未确认令牌有效"},
		{"user", `{"status":200,"body":{"success":true,"result":{"hint":"\"active\"","nested":{"status":"active"},"status":"disabled"}}}`, "未确认令牌有效"},
		{"admin", `{"status":401,"body":null}`, "未确认令牌有效"},
		{"user", `{"status":429,"body":null}`, "暂时无法验证"},
	} {
		s, err := p.BindSecrets(tc.scope, cfg)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		broker := func(_ context.Context, scope, action, method string, params json.RawMessage) (json.RawMessage, error) {
			calls++
			clean, auth, ok := perm.PrepareHTTP("GET", params, s)
			if !ok || action != "run" || scope != tc.scope || method != "http.get" || auth != "Bearer fake-cf-value" || string(clean) != `{"url":"https://api.cloudflare.com/client/v4/user/tokens/verify"}` || bytes.Contains(params, []byte("fake-cf-value")) {
				t.Fatal("unexpected integration request")
			}
			return json.RawMessage(tc.reply), nil
		}
		out, e := InvokeWithHost(context.Background(), p, tc.scope, "run", cfg, []byte("{}"), broker)
		if e != nil || calls != 1 || !strings.Contains(string(out), tc.want) || bytes.Contains(out, []byte("private")) {
			t.Fatalf("%v: %s", e, out)
		}
	}
}
