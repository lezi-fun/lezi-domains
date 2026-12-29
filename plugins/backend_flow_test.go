package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"net/url"
	"opendomain/internal/config"
	"opendomain/internal/models"
	"opendomain/plugins/wasmplugin"
	"os"
	"strings"
	"testing"
)

func testBackend(t *testing.T, typ string) (*gorm.DB, *config.Config, Plugin) {
	t.Helper()
	raw, e := os.ReadFile("wasmplugin/examples/backend-adapter/" + typ + ".ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	p, e := wasmplugin.ParsePackage(raw)
	if e != nil {
		t.Fatal(e)
	}
	db, e := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { pool.Close() })
	pool.SetMaxOpenConns(3)
	if e = db.AutoMigrate(&Record{}, &DispatchFence{}); e != nil {
		t.Fatal(e)
	}
	if e = db.Exec("CREATE TABLE wasm_plugin_packages (id TEXT PRIMARY KEY,digest TEXT,bundle BLOB)").Error; e != nil {
		t.Fatal(e)
	}
	h := sha256.Sum256(raw)
	hash := hex.EncodeToString(h[:])
	if e = db.Exec("INSERT INTO wasm_plugin_packages (id,digest,bundle) VALUES (?,?,?)", p.Manifest.ID, hash, raw).Error; e != nil {
		t.Fatal(e)
	}
	if e = BindBackend(db, p.Manifest, hash); e != nil {
		t.Fatal(e)
	}
	cfg := &config.Config{PluginEncryptionKey: strings.Repeat("z", 40)}
	prep := Settings{APIKey: "registrar-only-key"}
	if typ == "oauth" {
		prep = Settings{Options: Options{ClientID: "client"}, ClientSecret: "oauth-only-secret"}
	}
	if e = Configure(db, cfg, p.Manifest.ID, prep); e != nil {
		t.Fatal(e)
	}
	if e = SetEnabled(db, cfg, p.Manifest.ID, true); e != nil {
		t.Fatal(e)
	}
	plug, e := Get(db, cfg, p.Manifest.ID)
	if e != nil {
		t.Fatal(e)
	}
	return db, cfg, plug
}
func goodBody(v any) (json.RawMessage, error) {
	b, e := json.Marshal(map[string]any{"status": 200, "body": v})
	return b, e
}
func TestBackendRegistrarInstalledFulfillment(t *testing.T) {
	db, cfg, p := testBackend(t, "registrar")
	rd := &models.RootDomain{ID: 33, Domain: "example.net", Provider: p.Manifest.ID}
	d := &models.Domain{UserID: 42, RootDomain: rd, FullDomain: "alpha.example.net"}
	selected := &models.RegistrarInput{Digest: p.Manifest.BackendDigest, Fields: json.RawMessage(`{"region":"ap"}`)}
	snapshot, e := PrepareRegistrar(db, cfg, rd, 42, "alpha", selected, "ORDER-1")
	if e != nil {
		t.Fatal(e)
	}
	if _, e := PrepareRegistrar(db, cfg, rd, 42, "alpha", &models.RegistrarInput{Digest: selected.Digest, Fields: json.RawMessage(`{"region":"wrong"}`)}); !errors.Is(e, ErrBackendInput) {
		t.Fatal(e)
	}
	ns := []string{"ns1.example.org", "ns2.example.org"}
	newNS := []string{"a.example.org", "b.example.org"}
	state := registrarState{Domain: d.FullDomain, State: "absent", Revision: "zero"}
	writes := 0
	apply := true
	revision := 0
	old := upstreamRequest
	defer func() { upstreamRequest = old }()
	upstreamRequest = func(c context.Context, endpoint, verb, auth, typ string, q url.Values, body []byte) (json.RawMessage, error) {
		if !strings.HasPrefix(endpoint, "https://api.example.net/v1/") || auth != "Bearer registrar-only-key" || typ != "application/json" {
			t.Fatal("scope")
		}
		if verb == "GET" {
			if q.Get("domain") != d.FullDomain {
				t.Fatal("resource")
			}
			return goodBody(state)
		}
		if verb != "POST" {
			t.Fatal(verb)
		}
		writes++
		var intent struct {
			Domain   string            `json:"domain"`
			Action   string            `json:"action"`
			Owner    string            `json:"owner_ref"`
			Expected string            `json:"if_revision"`
			Key      string            `json:"idempotency_key"`
			Creation string            `json:"creation_intent"`
			NS       []string          `json:"nameservers"`
			Params   map[string]string `json:"parameters"`
		}
		if json.Unmarshal(body, &intent) != nil || intent.Domain != d.FullDomain || intent.Owner != "demo-registrar:42" || intent.Expected != state.Revision || len(intent.Key) != 64 {
			t.Fatal("incorrect host intent")
		}
		if apply {
			revision++
			state.Revision = string(rune('a' + revision))
			state.State = "active"
			state.Owner = intent.Owner
			state.Nameservers = intent.NS
			if intent.Action == "create" {
				if intent.Params["region"] != "ap" || len(intent.Creation) != 64 {
					t.Fatal("order fields or ID")
				}
				state.CreationIntent = intent.Creation
			}
			if intent.Action == "release" {
				state.State = "absent"
				state.Owner = ""
				state.Nameservers = nil
			}
		}
		return goodBody(map[string]bool{"acknowledged": true})
	}
	if e = RegisterWithIntent(db, cfg, rd, 99, "alpha", true, snapshot, ns, "ORDER-1"); !errors.Is(e, ErrBackendInput) || writes != 0 {
		t.Fatal("ciphertext replay", e)
	}
	if available, e := Check(t.Context(), db, cfg, rd, "alpha", true); e != nil || !available || writes != 0 {
		t.Fatal(e)
	}
	if e = RegisterWithIntent(db, cfg, rd, 42, "alpha", true, snapshot, ns, "ORDER-1"); e != nil || writes != 1 {
		t.Fatal(e)
	}
	if e = RegisterWithIntent(db, cfg, rd, 42, "alpha", true, snapshot, ns, "ORDER-1"); e != nil || writes != 1 {
		t.Fatal("repeated", e)
	}
	other, _ := PrepareRegistrar(db, cfg, rd, 42, "alpha", selected, "ORDER-2")
	if e = RegisterWithIntent(db, cfg, rd, 42, "alpha", true, other, ns, "ORDER-2"); !errors.Is(e, ErrBackendUnknown) || writes != 1 {
		t.Fatal("different order", e)
	}
	if e = UpdateNameservers(db, cfg, d, newNS); e != nil || writes != 2 {
		t.Fatal("set ns", e)
	}
	apply = false
	if e = UpdateNameservers(db, cfg, d, ns); !errors.Is(e, ErrBackendUnknown) || writes != 3 {
		t.Fatal("must not mark unconfirmed successful", e)
	}
	if e = UpdateNameservers(db, cfg, d, ns); !errors.Is(e, ErrBackendUnknown) || writes != 3 {
		t.Fatal("unconfirmed was reissued", e)
	}
	if e = Delete(db, cfg, d, false); !errors.Is(e, ErrBackendUnknown) || writes != 3 {
		t.Fatal("cross-intent dispatch", e)
	}
	state.Nameservers = ns
	state.Revision = "eventual"
	if e = UpdateNameservers(db, cfg, d, ns); e != nil || writes != 3 {
		t.Fatal("readback reconcile", e)
	}
	apply = true
	if e = Delete(db, cfg, d, false); e != nil || writes != 4 || state.State != "absent" {
		t.Fatal(e)
	}
	views, _ := json.Marshal(p)
	if strings.Contains(string(views), "registrar-only-key") || strings.Contains(snapshot, "region") {
		t.Fatal("plaintext leaked")
	}
}
func TestBackendOAuthHostProof(t *testing.T) {
	_, _, p := testBackend(t, "oauth")
	before := upstreamRequest
	defer func() { upstreamRequest = before }()
	var calls []string
	var useSub = true
	upstreamRequest = func(c context.Context, endpoint, verb, auth, typ string, q url.Values, body []byte) (json.RawMessage, error) {
		calls = append(calls, verb+" "+endpoint)
		switch endpoint {
		case p.Manifest.Backend.Endpoints["token"]:
			vals, e := url.ParseQuery(string(body))
			if e != nil || vals.Get("redirect_uri") != "https://site.example.net/oauth/callback" || vals.Get("code_verifier") != strings.Repeat("b", 43) || vals.Get("code") != "synthetic-code" || !strings.HasPrefix(auth, "Basic ") {
				t.Fatal("host exchange")
			}
			return goodBody(map[string]string{"access_token": "mock-identity-reader", "token_type": "Bearer"})
		case p.Manifest.Backend.Endpoints["userinfo"]:
			if auth != "Bearer mock-identity-reader" || verb != "GET" {
				t.Fatal("wrong userinfo credential")
			}
			r := map[string]any{"email": "proof@example.net", "email_verified": true}
			if useSub {
				r["sub"] = "synthetic-sub"
			}
			return goodBody(r)
		}
		t.Fatal("undeclared target")
		return nil, nil
	}
	run := func() (Identity, error) {
		return p.Exchange(t.Context(), "https://site.example.net/oauth/callback", "synthetic-code", strings.Repeat("b", 43))
	}
	result, e := run()
	if e != nil || !result.Unverified || result.Verified || result.Subject != "synthetic-sub" || len(calls) != 2 {
		t.Fatal(result, e, calls)
	}
	useSub = false
	if _, e = run(); !errors.Is(e, ErrIdentity) {
		t.Fatal("missing canonical subject accepted")
	}
}

func TestBackendWireVocabularyIsGuestSelectedNotValueOverride(t *testing.T) {
	db, cfg, p := testBackend(t, "mapped")
	rd := &models.RootDomain{ID: 1, Domain: "example.net", Provider: p.Manifest.ID}
	ns := []string{"ns1.example.org", "ns2.example.org"}
	raw := &models.RegistrarInput{Digest: p.Manifest.BackendDigest, Fields: json.RawMessage(`{"region":"eu"}`)}
	snap, e := PrepareRegistrar(db, cfg, rd, 1, "sample", raw)
	if e != nil {
		t.Fatal(e)
	}
	old := upstreamRequest
	defer func() { upstreamRequest = old }()
	state := map[string]any{"fqdn": "sample.example.net", "state": "absent", "serial": "a"}
	calls := 0
	upstreamRequest = func(c context.Context, endpoint, verb, auth, typ string, q url.Values, b []byte) (json.RawMessage, error) {
		if verb == "GET" {
			if q.Get("fqdn") != "sample.example.net" || q.Has("domain") {
				t.Fatal("wrong query")
			}
			return goodBody(state)
		}
		var m map[string]any
		if json.Unmarshal(b, &m) != nil || m["fqdn"] != "sample.example.net" || m["domain"] != nil || m["account"] != "demo-mapped:1" || m["parameters"].(map[string]any)["region"] != "eu" {
			t.Fatal("not using reviewed aliases")
		}
		calls++
		state = map[string]any{"state": "active", "fqdn": m["fqdn"], "serial": "b", "account": m["account"], "delegation": m["delegation"], "creation_intent": m["creation_intent"]}
		return goodBody(true)
	}
	if e = RegisterWithIntent(db, cfg, rd, 1, "sample", true, snap, ns); e != nil || calls != 1 {
		t.Fatal(e, calls)
	}
}
