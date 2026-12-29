package wasmstore

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/plugins/wasmplugin"
)

func credentialBundle(t *testing.T) []byte {
	t.Helper()
	z, err := zip.OpenReader("../../plugins/wasmplugin/examples/workspace-check/dist/workspace-check.ldplugin")
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	f, err := z.Open("plugin.wasm")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	mod, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	m := []byte(`{"schema_version":2,"id":"credential-check","name":"Credential check","version":"1.0.0",
      "runtime":"wasm","entrypoint":"plugin.wasm","host_api":"2.3.0","capabilities":["plugin.task"],
      "permissions":{"storage":true,"network":["api.example.com"],"authorization":true,"secrets":true},
      "config":{"admin":"config.schema.json","user":"user-config.schema.json"}}`)
	schema := []byte(`{"type":"object","additionalProperties":false,"required":["api_token"],"properties":{"api_token":{"type":"string","writeOnly":true}}}`)
	b, err := wasmplugin.PackRaw(mod, m, schema, schema)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestScopedSecretBroker(t *testing.T) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	must(err)
	sql, err := db.DB()
	must(err)
	defer sql.Close()
	must(db.AutoMigrate(&PackageRecord{}, &PersonalRecord{}, &HostGrant{}, &HostConsent{}, &HostValue{}))
	cfg := &config.Config{PluginEncryptionKey: strings.Repeat("synthetic", 6)}
	b := credentialBundle(t)
	var review *ImportReview
	if _, _, err = Install(db, b); !errors.As(err, &review) || !slices.Equal(review.AdminSecrets, []string{"api_token"}) || !slices.Equal(review.UserSecrets, review.AdminSecrets) {
		t.Fatal("missing secret review")
	}
	id, hash, err := Install(db, b, review.Digest)
	must(err)
	raw := func(value string) json.RawMessage { return json.RawMessage(`{"api_token":"` + value + `"}`) }
	for _, stale := range []string{"", strings.Repeat("0", 64)} {
		if err = SaveConfigForDigest(db, cfg, id, "admin", 0, raw("stale"), stale); !errors.Is(err, ErrConflict) {
			t.Fatal("accepted stale settings", err)
		}
	}
	must(SaveConfigForDigest(db, cfg, id, "admin", 0, raw("fixture-site"), hash))
	yes := true
	must(SetState(db, cfg, id, &yes, &yes))
	must(SaveConfigForDigest(db, cfg, id, "user", 10, raw("fixture-alice"), hash))
	must(SaveConfigForDigest(db, cfg, id, "user", 11, raw("fixture-bob"), hash))
	row, err := locked(db, id, "UPDATE")
	must(err)
	pkg, err := verified(row)
	must(err)
	var alice PersonalRecord
	must(db.Where("plugin_id = ? AND user_id = ?", id, 10).Take(&alice).Error)
	if strings.Contains(alice.EncryptedConfig, "fixture-") || strings.Contains(row.EncryptedConfig, "fixture-") {
		t.Fatal("cleartext persisted")
	}
	for _, other := range []struct {
		id, digest, scope string
		user              uint
	}{
		{id, hash, "user", 11}, {id, hash, "admin", 0}, {"other", hash, "user", 10}, {id, "old", "user", 10},
	} {
		r := &PackageRecord{ID: other.id, Digest: other.digest}
		if _, err = open(cfg, r, other.scope, other.user, alice.EncryptedConfig); !errors.Is(err, ErrKey) {
			t.Fatal("wrong binding accepted")
		}
	}
	if _, err = invocationConfig(db, cfg, row, pkg, "user", 12, false); !errors.Is(err, ErrMissing) {
		t.Fatal("fell back to another credential")
	}
	check := func(scope string, actor uint, want string) *hostInvocation {
		t.Helper()
		data, e := invocationConfig(db, cfg, row, pkg, scope, actor, false)
		must(e)
		h, e := newHostInvocation(db, cfg, row, pkg, scope, "run", actor, nil, data)
		if want == "" {
			if !errors.Is(e, ErrDenied) || h != nil {
				t.Fatal("missing approval", e)
			}
			return nil
		}
		must(e)
		ctx := context.Background()
		out, e := h.call(ctx, scope, "run", "secrets.get", json.RawMessage(`{"key":"api_token"}`))
		must(e)
		if string(out) != `{"found":true,"value":"`+want+`"}` {
			t.Fatal("wrong credential")
		}
		h.perms.Secrets = false // header-only invocation
		sent := false
		h.request = func(_ context.Context, perms wasmplugin.Permissions, verb string, raw json.RawMessage, auth string) (json.RawMessage, error) {
			sent = true
			if perms.Secrets || verb != "GET" || string(raw) != `{"url":"https://api.example.com/check"}` || auth != "Bearer "+want {
				t.Fatal("invalid injected credential")
			}
			return json.RawMessage(`{"status":200,"body":{"ok":true}}`), nil
		}
		_, e = h.call(ctx, scope, "run", "http.get", json.RawMessage(`{"url":"https://api.example.com/check","headers":{"Authorization":{"secret":"api_token"}}}`))
		must(e)
		if !sent {
			t.Fatal("request not dispatched")
		}
		return h
	}
	check("admin", 1, "")
	must(SetHostGrant(db, id, hash, "admin", true))
	check("admin", 1, "fixture-site")
	check("user", 10, "")
	must(SetHostGrant(db, id, hash, "user", true))
	check("user", 10, "")
	must(SetHostConsent(db, id, hash, 10, true))
	check("user", 11, "")
	must(SetHostConsent(db, id, hash, 11, true))
	aliceHost := check("user", 10, "fixture-alice")
	bobHost := check("user", 11, "fixture-bob")
	if out, err := bobHost.call(context.Background(), "user", "run", "secrets.get", json.RawMessage(`{"key":"api_token"}`)); out != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("read without plaintext permission")
	}
	aliceHost.request = func(context.Context, wasmplugin.Permissions, string, json.RawMessage, string) (json.RawMessage, error) {
		return json.RawMessage(`{"status":200,"body":{"echo":"Bearer fixture\u002dalice"}}`), nil
	}
	if out, err := aliceHost.call(context.Background(), "user", "run", "http.get", json.RawMessage(`{"url":"https://api.example.com/check","headers":{"Authorization":{"secret":"api_token"}}}`)); out != nil || !errors.Is(err, ErrInvalid) {
		t.Fatal("reflected credential")
	}
	must(SetHostConsent(db, id, hash, 10, false))
	check("user", 10, "")
	must(SetHostGrant(db, id, hash, "user", false))
	check("user", 11, "")
	must(SetHostGrant(db, id, hash, "admin", false))
	check("admin", 1, "")
}
