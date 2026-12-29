package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"gorm.io/gorm"
	"net/url"
	"opendomain/internal/models"
	"opendomain/internal/wasmhost"
	"opendomain/plugins/wasmplugin"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// A host-authorized, single-shot broker. No external response, API key,
// cookie, token, personal information or database handle crosses into WASM.
var upstreamRequest = wasmhost.BackendRequest
var confirmed = json.RawMessage(`{"confirmed":true}`)

func backendForward(ctx context.Context, p *wasmplugin.Package, action string, input any, run func(context.Context, json.RawMessage) error) error {
	raw, e := json.Marshal(input)
	if e != nil {
		return ErrBackendInput
	}
	var cause error
	done := false
	e = p.BackendInvocation(ctx, action, raw, func(c context.Context, scope, op, method string, args json.RawMessage) (json.RawMessage, error) {
		if done || scope != "backend" || op != action || method != "upstream.forward" {
			return nil, ErrDisabled
		}
		done = true
		cause = run(c, args)
		if cause != nil {
			return nil, cause
		}
		return confirmed, nil
	})
	if cause != nil {
		return cause
	}
	if e != nil || !done {
		return ErrBackendUnknown
	}
	return nil
}

type upstreamResponse struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

func responseBody(raw json.RawMessage, e error) (json.RawMessage, error) {
	var r upstreamResponse
	if e != nil || json.Unmarshal(raw, &r) != nil || r.Status < 200 || r.Status > 299 || len(r.Body) == 0 {
		return nil, ErrBackendUnknown
	}
	return r.Body, nil
}

type backendRegistrar struct {
	snapshot string
	claimRef string
	ledger   *gorm.DB
	plugin   Plugin
	pkg      *wasmplugin.Package
	fields   json.RawMessage
}
type registrarState struct {
	CreationIntent string   `json:"creation_intent"`
	Domain         string   `json:"domain"`
	State          string   `json:"state"`
	Revision       string   `json:"revision"`
	Owner          string   `json:"owner_ref"`
	Nameservers    []string `json:"nameservers"`
}

func stableToken(s string) bool {
	return len(s) > 0 && len(s) <= 128 && strings.IndexFunc(s, func(r rune) bool { return r > 126 || r < 33 || unicode.IsSpace(r) }) < 0
}
func ownerRef(id string, user uint) string { return id + ":" + strconv.FormatUint(uint64(user), 10) }
func nsSet(in []string) ([]string, bool) {
	ns, e := normalizeNS(in)
	if e != nil {
		return nil, false
	}
	sort.Strings(ns)
	return ns, true
}
func (d *backendRegistrar) state(ctx context.Context, dom string, w providerWire) (registrarState, error) {
	var state registrarState
	raw, e := responseBody(upstreamRequest(ctx, d.pkg.Manifest.Backend.Endpoints["state"], "GET", "Bearer "+d.plugin.apiKey, "application/json", url.Values{w.key("domain"): {dom}}, nil))
	if e != nil || !w.state(raw, &state) || state.Domain != dom || !stableToken(state.Revision) {
		return registrarState{}, ErrBackendUnknown
	}
	switch state.State {
	case "absent":
		if state.Owner != "" || len(state.Nameservers) != 0 {
			return registrarState{}, ErrBackendUnknown
		}
	case "active":
		ns, ok := nsSet(state.Nameservers)
		if !ok || !stableToken(state.Owner) {
			return registrarState{}, ErrBackendUnknown
		}
		state.Nameservers = ns
	case "pending":
		if !stableToken(state.Owner) {
			return registrarState{}, ErrBackendUnknown
		}
	default:
		return registrarState{}, ErrBackendUnknown
	}
	return state, nil
}
func (d *backendRegistrar) check(ctx context.Context, label, root string) (availability, error) {
	dom := label + "." + root
	var s registrarState
	if !validHost(dom) || !slices.Contains(d.pkg.Manifest.Backend.Suffixes, root) {
		return availability{}, ErrSuffix
	}
	if d.pkg.Manifest.Backend.Protocol == wasmplugin.FreeDNSProtocol {
		return d.freeDNSCheck(ctx, dom)
	}
	e := backendForward(ctx, d.pkg, "registrar.state", map[string]string{"domain": dom}, func(c context.Context, args json.RawMessage) error {
		w, ok := d.wire(args)
		if !ok {
			return ErrBackendInput
		}
		var e error
		s, e = d.state(c, dom, w)
		return e
	})
	return availability{available: s.State == "absent"}, e
}
func (d *backendRegistrar) change(ctx context.Context, action, dom, root string, user uint, ns []string) error {
	if user == 0 || !validHost(dom) || !strings.HasSuffix(dom, "."+root) || !slices.Contains(d.pkg.Manifest.Backend.Suffixes, root) {
		return ErrSuffix
	}
	own := ownerRef(d.plugin.Manifest.ID, user)
	var ok bool
	if action != "release" {
		ns, ok = nsSet(ns)
		if !ok {
			return ErrNS
		}
	}
	if len(d.fields) == 0 {
		d.fields = json.RawMessage("{}")
	}
	if action == "create" && !d.pkg.Manifest.Backend.ValidateOrder(d.fields) {
		return ErrBackendInput
	}
	if d.pkg.Manifest.Backend.Protocol == wasmplugin.FreeDNSProtocol {
		return d.freeDNSChange(ctx, action, dom, root, user, ns)
	}
	input := map[string]any{"domain": dom, "nameservers": ns}
	if action == "create" {
		input["fields"] = d.fields
	}
	return backendForward(ctx, d.pkg, "registrar."+action, input, func(c context.Context, args json.RawMessage) error {
		w, ok := d.wire(args)
		if !ok {
			return ErrBackendInput
		}
		parameters := d.fields
		ledger, e := independentLedger(c, d.ledger)
		if e != nil {
			return e
		}
		frozen, _ := json.Marshal([]any{d.plugin.Manifest.BackendDigest, action, dom, own, ns, parameters, d.claimRef})
		key := sha256.Sum256(frozen)
		opID := hex.EncodeToString(key[:])
		found, match, e := fenceMatches(ledger, d.plugin.Manifest.ID, dom, opID)
		if e != nil || found && !match {
			return ErrBackendUnknown
		}
		s, e := d.state(c, dom, w)
		if e != nil {
			return e
		}
		if found {
			if (action == "release" && s.State == "absent") || (action != "release" && s.State == "active" && s.Owner == own && slices.Equal(s.Nameservers, ns) && (action != "create" || s.CreationIntent == opID)) {
				return endDispatch(ledger, d.plugin.Manifest.ID, dom, opID)
			}
			return ErrBackendUnknown
		}
		if s.State == "pending" {
			return ErrBackendUnknown
		}
		if s.State == "active" && s.Owner != own {
			return ErrTaken
		}
		// A prior ACK may have been lost. Only independently read-back, host-bound
		// ownership and the exact requested NS can count as already applied.
		if s.State == "active" && action != "release" && slices.Equal(s.Nameservers, ns) && (action != "create" || s.CreationIntent == opID) {
			return nil
		}
		if action == "create" && s.State != "absent" {
			return ErrBackendUnknown
		}
		if action != "create" && s.State == "absent" {
			if action == "release" {
				return nil
			}
			return ErrBackendUnknown
		}
		intent := map[string]any{"protocol": 1, "action": action, "domain": dom, "owner_ref": own, "if_revision": s.Revision}
		if action != "release" {
			intent["nameservers"] = ns
		}
		if action == "create" {
			intent["parameters"] = parameters
			intent["creation_intent"] = opID
		}
		b, e := json.Marshal(intent)
		if e != nil || len(b) > 30000 {
			return ErrBackendInput
		}
		sum := sha256.Sum256(append([]byte(d.plugin.Manifest.BackendDigest+"\n"), b...))
		intent["idempotency_key"] = hex.EncodeToString(sum[:])
		b, _ = json.Marshal(w.encode(intent))
		// Never retry a write here, even after a timeout. The upstream must enforce
		// expected revision + idempotency. Verify through a separately pinned GET.
		if !beginDispatch(ledger, d.plugin.Manifest.ID, dom, opID) {
			return ErrBackendUnknown
		}
		_, _ = upstreamRequest(c, d.pkg.Manifest.Backend.Endpoints[action], "POST", "Bearer "+d.plugin.apiKey, "application/json", nil, b)
		after, e := d.state(c, dom, w)
		if e != nil || after.Revision == s.Revision {
			return ErrBackendUnknown
		}
		if action == "release" && after.State == "absent" {
			return endDispatch(ledger, d.plugin.Manifest.ID, dom, opID)
		}
		if action != "release" && after.State == "active" && after.Owner == own && slices.Equal(after.Nameservers, ns) && (action != "create" || after.CreationIntent == opID) {
			return endDispatch(ledger, d.plugin.Manifest.ID, dom, opID)
		}
		return ErrBackendUnknown
	})
}
func (d *backendRegistrar) register(c context.Context, u uint, l, r string, ns []string) error {
	return d.change(c, "create", l+"."+r, r, u, ns)
}
func (d *backendRegistrar) updateNS(c context.Context, m *models.Domain, ns []string) error {
	return d.change(c, "set_ns", m.FullDomain, m.RootDomain.Domain, m.UserID, ns)
}
func (d *backendRegistrar) remove(c context.Context, m *models.Domain, ns []string, scanner bool) error {
	// Scanner only reaches remove for final release; temporary abuse uses SetSuspended.
	return d.change(c, "release", m.FullDomain, m.RootDomain.Domain, m.UserID, nil)
}
