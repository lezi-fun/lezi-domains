package wasmhost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"

	"opendomain/plugins/wasmplugin"
)

// The real TLS transport dials a loopback test server through localPolicy;
// only this fixture maps the approved public address to loopback.
func TestWriteUsesPinnedTransportAndExactPolicies(t *testing.T) {
	calls := 0
	endpoint := "https://" + host + "/v1/notices"
	grants := wasmplugin.Permissions{HTTPWrite: []wasmplugin.HTTPWriteRule{{URL: endpoint, Methods: []string{"POST", "PUT", "PATCH", "DELETE"}}}}
	payload := json.RawMessage(`{"body":{"count":9007199254740993},"url":"` + endpoint + `"}`)
	desired := ""
	p, lookups, dials := localPolicy(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != desired || r.URL.Path != "/v1/notices" || r.Host != host || r.TLS.ServerName != host {
			t.Error("request not bound", r.Method, r.URL.Path)
		}
		for _, k := range []string{"Cookie", "Authorization", "Proxy-Authorization", "Referer", "X-Forwarded-For"} {
			if r.Header.Get(k) != "" {
				t.Error(k)
			}
		}
		b, _ := io.ReadAll(r.Body)
		if desired == "DELETE" {
			if len(b) != 0 || r.Header.Get("Content-Type") != "" {
				t.Error("unexpected body")
			}
		} else if string(b) != `{"count":9007199254740993}` || r.Header.Get("Content-Type") != "application/json" {
			t.Error(string(b))
		}
		w.WriteHeader(204)
	})
	for _, verb := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		desired = verb
		raw := payload
		if verb == "DELETE" {
			raw = request(endpoint)
		}
		out, e := p.write(context.Background(), grants, verb, raw)
		if e != nil || string(out) != `{"status":204,"body":null}` {
			t.Fatal(e, string(out))
		}
	}
	// No inference of write permissions from legacy GET hosts, sibling paths,
	// undeclared methods, alternate query targets or requested headers.
	for _, tc := range []struct {
		grants wasmplugin.Permissions
		verb   string
		raw    json.RawMessage
	}{
		{wasmplugin.Permissions{Network: []string{host}}, "POST", payload},
		{wasmplugin.Permissions{HTTPWrite: []wasmplugin.HTTPWriteRule{{URL: endpoint, Methods: []string{"PATCH"}}}}, "POST", payload},
		{grants, "DELETE", request(endpoint + "?x=1")}, {grants, "DELETE", request(endpoint + "/other")}, {grants, "CONNECT", request(endpoint)},
		{grants, "POST", json.RawMessage(`{"url":"` + endpoint + `","body":{},"headers":{"X":"y"}}`)},
	} {
		if _, e := p.write(context.Background(), tc.grants, tc.verb, tc.raw); e == nil {
			t.Fatal("unexpected request")
		}
	}
	if calls != 4 || lookups.Load() != 4 || dials.Load() != 4 {
		t.Fatal(calls, lookups.Load(), dials.Load())
	}
}
func TestWriteDoesNotFollowOrRepeat(t *testing.T) {
	endpoint := "https://" + host + "/v1/create"
	grants := wasmplugin.Permissions{HTTPWrite: []wasmplugin.HTTPWriteRule{{URL: endpoint, Methods: []string{"POST"}}}}
	for _, status := range []int{302, 307, 308, 401, 503} {
		calls := 0
		p, _, _ := localPolicy(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Location", "https://"+host+"/other")
			w.WriteHeader(status)
			w.Write([]byte("private upstream details"))
		})
		out, e := p.write(context.Background(), grants, "POST", json.RawMessage(`{"url":"`+endpoint+`","body":{}}`))
		if calls != 1 || (status < 400) != (e != nil) {
			t.Fatalf("%d: %d %s %v", status, calls, out, e)
		}
	}
}

func TestRealWASMGuestToHTTPSFixture(t *testing.T) {
	b, e := os.ReadFile("../../plugins/wasmplugin/testdata/host/qa-http-notice.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	pkg, e := wasmplugin.ParsePackage(b)
	if e != nil {
		t.Fatal(e)
	}
	received := 0
	p, _, _ := localPolicy(t, func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/v1/notices" || string(payload) != `{"status":"ready"}` {
			t.Fatalf("wrong fixture payload %s %s %s", r.Method, r.URL.Path, payload)
		}
		received++
		w.WriteHeader(204)
	})
	result, e := wasmplugin.InvokeWithHost(context.Background(), pkg, "user", "run", []byte("{}"), []byte("{}"), func(ctx context.Context, scope, action, method string, raw json.RawMessage) (json.RawMessage, error) {
		if scope != "user" || action != "run" || method != "http.post" {
			t.Fatal(scope, action, method)
		}
		return p.write(ctx, pkg.HostPermissions(), "POST", raw)
	})
	if e != nil || received != 1 || string(result) != `{"message":"notice dispatched"}` {
		t.Fatal(e, received, string(result))
	}
}
