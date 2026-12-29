package wasmstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/plugins/wasmplugin"
)

func TestHostStorageStagesAndEnforcesScopeDigestAndQuota(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&HostValue{}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{PluginEncryptionKey: strings.Repeat("fixture-secret", 3)}
	ctx := context.Background()
	hash := strings.Repeat("a", 64)
	makeEnv := func(tx *gorm.DB, scope, action, hash string, actor uint) *hostInvocation {
		return &hostInvocation{tx: tx, cfg: cfg, id: "test-host", scope: scope, action: action, hash: hash, actor: actor, perms: wasmplugin.Permissions{Storage: true, DomainRead: true, Network: []string{"api.example.org"}}, staged: map[string]string{}}
	}
	set := func(h *hostInvocation, k, v string) error {
		raw, _ := json.Marshal(map[string]string{"key": k, "value": v})
		_, err := h.call(ctx, h.scope, h.action, "storage.set", raw)
		return err
	}
	get := func(h *hostInvocation, k string) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"key": k})
		out, err := h.call(ctx, h.scope, h.action, "storage.get", raw)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	count := func(want int64) {
		t.Helper()
		var n int64
		if err := db.Model(&HostValue{}).Count(&n).Error; err != nil || n != want {
			t.Fatalf("rows %d want %d: %v", n, want, err)
		}
	}
	first := makeEnv(db, "user", "run", hash, 10)
	if err := set(first, "marker", "first"); err != nil {
		t.Fatal(err)
	}
	count(0)
	if got := get(first, "marker"); got != `{"found":true,"value":"first"}` {
		t.Fatal(got)
	}
	if _, err := first.call(ctx, "user", "run", "domain.read", json.RawMessage("{}")); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	if err := first.commit(ctx); !errors.Is(err, ErrDenied) {
		t.Fatal("failed guest wrote state", err)
	}
	count(0)
	// A caller may have validated output, then fail the surrounding transaction.
	rollback := errors.New("synthetic commit failure")
	if err := db.Transaction(func(tx *gorm.DB) error {
		h := makeEnv(tx, "user", "run", hash, 10)
		if err := set(h, "marker", "second"); err != nil {
			return err
		}
		if err := h.commit(ctx); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	count(0)
	// Commit only the final run result.
	if err := db.Transaction(func(tx *gorm.DB) error {
		h := makeEnv(tx, "user", "run", hash, 10)
		if err := set(h, "marker", "private"); err != nil {
			return err
		}
		return h.commit(ctx)
	}); err != nil {
		t.Fatal(err)
	}
	count(1)
	for _, h := range []*hostInvocation{
		makeEnv(db, "user", "run", hash, 11),
		makeEnv(db, "admin", "run", hash, 10),
		makeEnv(db, "user", "run", strings.Repeat("b", 64), 10),
	} {
		if got := get(h, "marker"); got != `{"found":false}` {
			t.Fatal("cross-scope value", got)
		}
	}
	good := makeEnv(db, "user", "resolve_nameservers", hash, 10)
	if got := get(good, "marker"); got != `{"found":true,"value":"private"}` {
		t.Fatal(got)
	}
	if err := set(good, "marker", "changed"); !errors.Is(err, ErrDenied) {
		t.Fatal("preview write allowed", err)
	}
	if err := good.commit(ctx); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	count(1)
	// Ciphertexts are bound to their exact actor/scope/plugin/digest/key.
	var row HostValue
	if err := db.First(&row).Error; err != nil {
		t.Fatal(err)
	}
	row.ActorID = 11
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	tampered := makeEnv(db, "user", "run", hash, 11)
	if _, err := tampered.call(ctx, "user", "run", "storage.get", json.RawMessage(`{"key":"marker"}`)); !errors.Is(err, ErrKey) {
		t.Fatal(err)
	}
	// A full namespace remains bounded, including multiple staged new keys.
	quota := makeEnv(db, "user", "run", hash, 10)
	for i := 1; i < MaxStorageEntries; i++ {
		if err := set(quota, fmt.Sprint("key-", i), strings.Repeat("x", MaxStorageValueSize)); err != nil {
			t.Fatal(err)
		}
	}
	if err := set(quota, "overflow", "x"); !errors.Is(err, ErrInvalid) {
		t.Fatal("quota not enforced", err)
	}
	if err := quota.commit(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	count(2)
	cancelled := makeEnv(db, "user", "run", hash, 12)
	if err := set(cancelled, "marker", "not-committed"); err != nil {
		t.Fatal(err)
	}
	closed, cancel := context.WithCancel(ctx)
	cancel()
	if err := cancelled.commit(closed); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	count(2)
}

func TestHostBrokerUsesOnlyExactApprovedContext(t *testing.T) {
	ctx := context.Background()
	h := hostInvocation{
		scope: "user", action: "run", actor: 10,
		perms: wasmplugin.Permissions{Network: []string{"api.example.org"}, DomainRead: true},
		zone:  &ZoneContext{Domain: "owned.example.net", Kind: "external", Status: "active"},
	}
	calls := 0
	h.request = func(_ context.Context, per wasmplugin.Permissions, method string, input json.RawMessage, auth string) (json.RawMessage, error) {
		if method != "GET" || auth != "" {
			t.Fatal("unexpected method or credentials")
		}
		hosts := per.Network
		calls++
		if len(hosts) != 1 || hosts[0] != "api.example.org" || string(input) != `{"url":"https://api.example.org/check"}` {
			t.Fatal("unreviewed host data", hosts, string(input))
		}
		return json.RawMessage(`{"status":200,"body":{"ok":true}}`), nil
	}
	if out, err := h.call(ctx, "user", "run", "http.get", json.RawMessage(`{"url":"https://api.example.org/check"}`)); err != nil || !strings.Contains(string(out), "true") {
		t.Fatal(string(out), err)
	}
	if out, err := h.call(ctx, "user", "run", "domain.read", json.RawMessage("{}")); err != nil || string(out) != `{"domain":"owned.example.net","kind":"external","status":"active"}` {
		t.Fatal(string(out), err)
	}
	if _, err := h.call(ctx, "user", "run", "domain.read", json.RawMessage(`{"domain":"other.net"}`)); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := h.call(ctx, "user", "run", "http.get", json.RawMessage(`{"url":"https://api.example.org/check"}`)); !errors.Is(err, ErrInvalid) || calls != 1 {
		t.Fatal("failed invocation continued", err, calls)
	}
	for _, bad := range []string{`{"key":"a","key":"b"}`, `{"key":"a","extra":"x"}`, `{"key":null}`, `{"Key":"a"}`, `{"key":"a"}{}`} {
		var k string
		if exactParams(json.RawMessage(bad), map[string]*string{"key": &k}) {
			t.Fatal("bad param accepted", bad)
		}
	}
}

func TestWriteGuestNeedsCurrentSiteGrantAndMemberConsent(t *testing.T) {
	db, e := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	sql, _ := db.DB()
	defer sql.Close()
	if e = db.AutoMigrate(&PackageRecord{}, &PersonalRecord{}, &HostGrant{}, &HostConsent{}, &HostValue{}); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile("../../plugins/wasmplugin/testdata/host/qa-http-notice.ldplugin")
	if e != nil {
		t.Fatal(e)
	}
	hash := digest(b)
	id, _, e := Install(db, b, hash)
	if e != nil {
		t.Fatal(e)
	}
	cfg := &config.Config{PluginEncryptionKey: strings.Repeat("synthetic", 6)}
	yes := true
	if e = SetState(db, cfg, id, nil, &yes); e != nil {
		t.Fatal(e)
	}
	if _, err := Run(context.Background(), db, cfg, id, hash, "user", 10, nil, false); !errors.Is(err, ErrDenied) {
		t.Fatal("missing explicit write confirmation", err)
	}
	row, e := locked(db, id, "UPDATE")
	if e != nil {
		t.Fatal(e)
	}
	pkg, e := verified(row)
	if e != nil {
		t.Fatal(e)
	}
	hits := 0
	run := func(scope string, actor uint, want bool) {
		t.Helper()
		h, err := newHostInvocation(db, cfg, row, pkg, scope, "run", actor, nil, nil)
		if !want {
			if !errors.Is(err, ErrDenied) || h != nil {
				t.Fatal(scope, actor, err)
			}
			return
		}
		if err != nil || h == nil {
			t.Fatal(err)
		}
		h.request = func(_ context.Context, per wasmplugin.Permissions, method string, inp json.RawMessage, auth string) (json.RawMessage, error) {
			if auth != "" {
				t.Fatal("unexpected credentials")
			}
			resource, _, ok := per.ValidateHTTPWrite(method, inp)
			if !ok || method != "POST" || resource != "https://api.example.com/v1/notices" {
				t.Fatal(method, resource)
			}
			hits++
			return []byte(`{"status":204,"body":null}`), nil
		}
		_, err = wasmplugin.InvokeWithHost(context.Background(), pkg, scope, "run", []byte("{}"), []byte("{}"), h.call)
		if err != nil {
			t.Fatal(err)
		}
	}
	run("user", 10, false)
	run("admin", 11, false)
	if e = SetHostGrant(db, id, hash, "user", true); e != nil {
		t.Fatal(e)
	}
	run("user", 10, false)
	if e = SetHostConsent(db, id, hash, 10, true); e != nil {
		t.Fatal(e)
	}
	run("user", 10, true)
	run("user", 11, false)
	run("admin", 10, false)
	if e = SetHostConsent(db, id, hash, 10, false); e != nil {
		t.Fatal(e)
	}
	run("user", 10, false)
	if e = SetHostGrant(db, id, hash, "admin", true); e != nil {
		t.Fatal(e)
	}
	run("admin", 11, true)
	if e = SetHostGrant(db, id, hash, "admin", false); e != nil {
		t.Fatal(e)
	}
	run("admin", 11, false)
	if hits != 2 {
		t.Fatal(hits)
	}
}
