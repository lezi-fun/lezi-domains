package wasmhost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"opendomain/plugins/wasmplugin"
)

func TestAuthorizationOnPinnedTLS(t *testing.T) {
	const endpoint = "https://" + host + "/v1"
	perms := wasmplugin.Permissions{Authorization: true, Network: approved, HTTPWrite: []wasmplugin.HTTPWriteRule{{URL: endpoint, Methods: []string{"POST", "PUT", "PATCH", "DELETE"}}}}
	p, lookups, dials := localPolicy(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.TLS.ServerName != host || r.Header.Get("Cookie") != "" || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("unexpected origin or ambient credentials")
		}
		h := r.Header.Values("Authorization")
		if r.URL.Path == "/public" {
			if len(h) != 0 {
				t.Error("credential reused across calls")
			}
		} else if len(h) != 1 || h[0] != "Bearer fixture-"+r.Method {
			t.Error("missing or wrong authorization header")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), "fixture-") || strings.Contains(r.URL.String(), "fixture-") {
			t.Error("credential leaked to request payload")
		}
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, endpoint, http.StatusTemporaryRedirect)
		case "/denied":
			http.Error(w, r.Header.Get("Authorization"), http.StatusUnauthorized)
		case "/public", "/v1":
			w.WriteHeader(204)
		default:
			t.Error("unknown target")
		}
	})
	ctx := context.Background()
	no := perms
	no.Authorization = false
	for _, tc := range []struct {
		perm      wasmplugin.Permissions
		url, auth string
	}{
		{no, endpoint, "Bearer fake"}, {perms, endpoint, "abc\r\nX-Other: 1"}, {perms, endpoint, "a\tb"},
		{perms, endpoint, " leading"}, {perms, endpoint, "trailing "}, {perms, endpoint, strings.Repeat("a", 3073)},
		{perms, "https://other.example.com/", "Bearer fake"},
	} {
		if out, e := p.request(ctx, tc.perm, "GET", request(tc.url), tc.auth); !errors.Is(e, errHTTP) || out != nil {
			t.Fatal("unauthorized request")
		}
	}
	if lookups.Load() != 0 || dials.Load() != 0 {
		t.Fatal("invalid request reached network")
	}
	for _, verb := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		raw := request(endpoint)
		if verb != "GET" && verb != "DELETE" {
			raw = json.RawMessage(`{"url":"` + endpoint + `","body":{"ready":true}}`)
		}
		if out, e := p.request(ctx, perms, verb, raw, "Bearer fixture-"+verb); e != nil || string(out) != `{"status":204,"body":null}` {
			t.Fatal(verb, e)
		}
	}
	get := func(path, auth string) (json.RawMessage, error) {
		return p.request(ctx, perms, "GET", request("https://"+host+path), auth)
	}
	if out, e := get("/redirect", "Bearer fixture-GET"); !errors.Is(e, errHTTP) || out != nil || dials.Load() != 6 {
		t.Fatal("redirect followed")
	}
	if out, e := get("/denied", "Bearer fixture-GET"); e != nil || string(out) != `{"status":401,"body":null}` {
		t.Fatal("error body reflected")
	}
	if _, e := get("/public", ""); e != nil {
		t.Fatal(e)
	}
}
