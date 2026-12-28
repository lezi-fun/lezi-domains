package wasmplugin_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"opendomain/plugins/wasmplugin"
)

// These matrix cases invoke the shipped, benign example modules. No
// customer data, HTTP transport, payment account or live zone is involved.
func TestIndependentBackendCapabilityMatrix(t *testing.T) {
	operations := []string{"registrar.state", "registrar.create", "registrar.set_ns", "registrar.release", "oauth.verify", "payment.create", "payment.verify"}
	kinds := map[string][]string{"registrar": operations[:4], "oauth": operations[4:5], "payment": operations[5:7], "v2task": {}}
	for kind, own := range kinds {
		path := filepath.Join("examples", "backend-adapter", kind+".ldplugin")
		if kind == "v2task" {
			path = filepath.Join("testdata", "host", "qa-http-notice.ldplugin")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		p, err := wasmplugin.ParsePackage(data)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		for _, op := range operations {
			t.Run(kind+"/"+op, func(t *testing.T) {
				calls := 0
				err := p.BackendInvocation(context.Background(), op, json.RawMessage(`{"domain":"demo.example.net"}`),
					func(_ context.Context, scope, action, method string, params json.RawMessage) (json.RawMessage, error) {
						calls++
						if scope != "backend" || action != op || method != "upstream.forward" {
							t.Fatalf("unexpected operation label: %s/%s/%s", scope, action, method)
						}
						var m map[string]json.RawMessage
						if err := json.Unmarshal(params, &m); err != nil || len(m) != 0 {
							t.Fatalf("example should forward only a host-owned operation, got %s", params)
						}
						return json.RawMessage(`{"confirmed":true}`), nil
					})
				want := slices.Contains(own, op)
				if (err == nil) != want || (want && calls != 1) || (!want && calls != 0) {
					t.Fatalf("want allowed=%v; calls=%d err=%v", want, calls, err)
				}
			})
		}
	}
}

func TestIndependentBackendNoReceiptDoesNotSucceed(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("examples", "backend-adapter", "payment.ldplugin"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := wasmplugin.ParsePackage(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		label    string
		response json.RawMessage
		err      error
	}{
		{"no-confirmation", json.RawMessage(`{"confirmed":false}`), nil},
		{"service-unavailable", nil, errors.New("test: temporarily unavailable")},
	} {
		t.Run(tc.label, func(t *testing.T) {
			calls := 0
			e := p.BackendInvocation(context.Background(), "payment.verify", json.RawMessage(`{}`), func(context.Context, string, string, string, json.RawMessage) (json.RawMessage, error) {
				calls++
				return tc.response, tc.err
			})
			if e == nil || calls != 1 {
				t.Fatalf("unconfirmed result must remain unconfirmed without a retry; calls=%d err=%v", calls, e)
			}
		})
	}
}
