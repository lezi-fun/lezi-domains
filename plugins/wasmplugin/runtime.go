package wasmplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const maxMemoryPages = 128 // 8 MiB per fresh instance
const maxResult = 4096
const executionTime = 250 * time.Millisecond

var slots = make(chan struct{}, 4)

func takeSlot() bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		return false
	}
}
func freeSlot() { <-slots }

type cursor struct{ b []byte }

func (c *cursor) byte() (byte, bool) {
	if len(c.b) == 0 {
		return 0, false
	}
	n := c.b[0]
	c.b = c.b[1:]
	return n, true
}
func (c *cursor) take(n uint32) ([]byte, bool) {
	if uint64(n) > uint64(len(c.b)) {
		return nil, false
	}
	x := c.b[:n]
	c.b = c.b[n:]
	return x, true
}
func (c *cursor) u32() (uint32, bool) {
	var v uint32
	for i := uint(0); i < 5; i++ {
		b, ok := c.byte()
		if !ok || i == 4 && b > 15 {
			return 0, false
		}
		v |= uint32(b&127) << (7 * i)
		if b&128 == 0 {
			return v, true
		}
	}
	return 0, false
}
func (c *cursor) count(max uint32) (uint32, bool) { n, ok := c.u32(); return n, ok && n <= max }

// Limit metadata allocations independently of linear memory. Use a conservative
// MVP-shaped subset; wazero still validates every non-custom instruction/section.
func sanitizeWASM(w []byte) ([]byte, bool) {
	if len(w) < 8 || len(w) > MaxWASMSize || !bytes.Equal(w[:8], []byte{0, 97, 115, 109, 1, 0, 0, 0}) {
		return nil, false
	}
	// Do not retain a large backing array for stripped debug/custom sections.
	out := make([]byte, 0, min(len(w), 128<<10))
	out = append(out, w[:8]...)
	c := cursor{w[8:]}
	sections, locals, ops := 0, uint32(0), 0
	for len(c.b) > 0 {
		origin := c.b
		id, ok := c.byte()
		sz, ok1 := c.u32()
		buf, ok2 := c.take(sz)
		sections++
		if !ok || !ok1 || !ok2 || sections > 128 || id > 12 || id == 8 {
			return nil, false
		}
		if id == 0 {
			continue
		} // No debug/name data or vendor custom payloads are needed to execute.
		s := cursor{buf}
		switch id {
		case 1: // Function type signatures.
			n, ok := s.count(512)
			if !ok {
				return nil, false
			}
			for i := uint32(0); i < n; i++ {
				t, ok := s.byte()
				if !ok || t != 0x60 {
					return nil, false
				}
				p, ok := s.count(32)
				if !ok {
					return nil, false
				}
				if _, ok = s.take(p); !ok {
					return nil, false
				}
				r, ok := s.count(1)
				if !ok {
					return nil, false
				}
				if _, ok = s.take(r); !ok {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 2: // One optional, versioned function. Never memory/table/global/WASI.
			n, ok := s.count(1)
			if !ok {
				return nil, false
			}
			if n == 1 {
				for _, expected := range []string{hostModule, hostImport} {
					l, ok := s.count(32)
					v, ok2 := s.take(l)
					if !ok || !ok2 || string(v) != expected {
						return nil, false
					}
				}
				kind, ok := s.byte()
				_, valid := s.count(511)
				if !ok || kind != 0 || !valid {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 4: // Bound indirect-call tables as well as linear memory.
			n, ok := s.count(1)
			if !ok {
				return nil, false
			}
			for i := uint32(0); i < n; i++ {
				t, a := s.byte()
				f, b := s.byte()
				lo, d := s.count(1024)
				if !a || !b || !d || t != 0x70 || f != 1 {
					return nil, false
				}
				hi, e := s.count(1024)
				if !e || hi < lo {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 5:
			n, ok := s.count(1)
			if !ok || n != 1 {
				return nil, false
			}
			f, ok := s.byte()
			lo, ok2 := s.count(maxMemoryPages)
			if !ok || !ok2 || f > 1 {
				return nil, false
			}
			if f == 1 {
				hi, ok := s.count(maxMemoryPages)
				if !ok || hi < lo {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 6: // Globals: MVP scalar initialization only.
			n, ok := s.count(256)
			if !ok {
				return nil, false
			}
			for i := uint32(0); i < n; i++ {
				if _, ok := s.take(2); !ok || !constantExpr(&s) {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 7: // Bound name lengths before handing the export section to a decoder.
			n, ok := s.count(256)
			if !ok {
				return nil, false
			}
			for i := uint32(0); i < n; i++ {
				l, ok := s.count(128)
				if !ok {
					return nil, false
				}
				if _, ok = s.take(l); !ok {
					return nil, false
				}
				if _, ok = s.byte(); !ok {
					return nil, false
				}
				if _, ok = s.u32(); !ok {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 9: // Active MVP funcref element segments only (constant offset).
			n, ok := s.count(32)
			if !ok {
				return nil, false
			}
			for i := uint32(0); i < n; i++ {
				mode, a := s.u32()
				op, b := s.byte()
				_, d := s.u32()
				end, e := s.byte()
				if !a || !b || !d || !e || mode != 0 || op != 0x41 || end != 0x0b {
					return nil, false
				}
				count, ok := s.count(1024)
				if !ok {
					return nil, false
				}
				for j := uint32(0); j < count; j++ {
					if _, ok := s.u32(); !ok {
						return nil, false
					}
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 10: // A declarations run can represent many locals using just a few bytes.
			n, ok := s.count(512)
			if !ok {
				return nil, false
			}
			for i := uint32(0); i < n; i++ {
				size, ok := s.count(128 << 10)
				if !ok {
					return nil, false
				}
				body, ok := s.take(size)
				if !ok {
					return nil, false
				}
				b := cursor{body}
				groups, ok := b.count(128)
				if !ok {
					return nil, false
				}
				var subtotal uint32
				for j := uint32(0); j < groups; j++ {
					v, ok := b.count(1024)
					if !ok {
						return nil, false
					}
					subtotal += v
					if _, ok := b.byte(); !ok {
						return nil, false
					}
				}
				if !boundedInstructions(&b, &ops) {
					return nil, false
				}
				locals += subtotal
				if subtotal > 1024 || locals > 16384 {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		case 11: // Limit and consume each literal inside its own declared section.
			n, ok := s.count(256)
			if !ok {
				return nil, false
			}
			for i := uint32(0); i < n; i++ {
				mode, ok := s.u32()
				if !ok || mode != 0 || !constantExpr(&s) {
					return nil, false
				}
				l, ok := s.count(maxMemoryPages * 65536)
				if !ok {
					return nil, false
				}
				if _, ok := s.take(l); !ok {
					return nil, false
				}
			}
			if len(s.b) != 0 {
				return nil, false
			}
		default:
			// MVP vector section counts. DataCount, if present, is a single count.
			bound := uint32(256)
			if id == 3 {
				bound = 512
			}
			if _, ok := s.count(bound); !ok {
				return nil, false
			}
		}
		out = append(out, origin[:len(origin)-len(c.b)]...)
	}
	return out, true
}

// Consume signed immediates; wazero checks their exact type/range later.
func (c *cursor) signed(max int) bool {
	for i := 0; i < max; i++ {
		b, ok := c.byte()
		if !ok {
			return false
		}
		if b < 128 {
			return true
		}
	}
	return false
}
func constantExpr(c *cursor) bool {
	t, ok := c.byte()
	if !ok {
		return false
	}
	switch t {
	case 0x41:
		ok = c.signed(5)
	case 0x42:
		ok = c.signed(10)
	case 0x43:
		_, ok = c.take(4)
	case 0x44:
		_, ok = c.take(8)
	default:
		return false
	}
	end, finish := c.byte()
	return ok && finish && end == 0x0b
}

// Bound declared branch vectors, total instruction count and control nesting
// before validation. The complete type and stack checks remain wazero's job.
func boundedInstructions(c *cursor, total *int) bool {
	depth := 1
	for len(c.b) > 0 {
		(*total)++
		if *total > 120000 || depth < 1 || depth > 256 {
			return false
		}
		op, _ := c.byte()
		ok := true
		switch {
		case op == 0x02 || op == 0x03 || op == 0x04:
			t, has := c.byte()
			ok = has && (t == 0x40 || t >= 0x7c && t <= 0x7f)
			depth++
		case op == 0x0b:
			depth--
		case op == 0x0c || op == 0x0d || op == 0x10 || op >= 0x20 && op <= 0x24:
			_, ok = c.u32()
		case op == 0x0e:
			n, has := c.count(512)
			if !has {
				return false
			}
			for j := uint32(0); j <= n; j++ {
				if _, ok = c.u32(); !ok {
					return false
				}
			}
		case op == 0x11 || op >= 0x28 && op <= 0x3e:
			_, ok = c.u32()
			if ok {
				_, ok = c.u32()
			}
		case op == 0x3f || op == 0x40:
			idx, found := c.byte()
			ok = found && idx == 0
		case op == 0x41:
			ok = c.signed(5)
		case op == 0x42:
			ok = c.signed(10)
		case op == 0x43:
			_, ok = c.take(4)
		case op == 0x44:
			_, ok = c.take(8)
		case op == 0xfc:
			_, ok = c.count(7)
		case op == 0x00 || op == 0x01 || op == 0x05 || op == 0x0f || op == 0x1a || op == 0x1b || op >= 0x45 && op <= 0xc4:
		default:
			return false
		}
		if !ok {
			return false
		}
	}
	return depth == 0
}

func runtimeFor(ctx context.Context) wazero.Runtime {
	// Interpreter: no executable memory mapped for an installed module; each call
	// gets independent memory, and no WASI or ambient host services.
	features := api.CoreFeaturesV1 | api.CoreFeatureSignExtensionOps | api.CoreFeatureNonTrappingFloatToIntConversion
	cfg := wazero.NewRuntimeConfigInterpreter().WithCoreFeatures(features).WithMemoryLimitPages(maxMemoryPages).WithCloseOnContextDone(true).WithDebugInfoEnabled(false)
	return wazero.NewRuntimeWithConfig(ctx, cfg)
}
func abiOK(c wazero.CompiledModule, hosted bool) bool {
	imports := c.ImportedFunctions()
	if len(imports) > 1 || (len(imports) == 1) != hosted {
		return false
	}
	if hosted {
		f := imports[0]
		mod, name, imported := f.Import()
		if !imported || mod != hostModule || name != hostImport ||
			!bytes.Equal(f.ParamTypes(), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32}) ||
			!bytes.Equal(f.ResultTypes(), []api.ValueType{api.ValueTypeI32}) {
			return false
		}
	}
	if len(c.ImportedMemories()) != 0 || c.ExportedMemories()["memory"] == nil {
		return false
	}
	if init := c.ExportedFunctions()["_initialize"]; init != nil && (len(init.ParamTypes()) != 0 || len(init.ResultTypes()) != 0) {
		return false
	}
	for _, s := range []struct {
		name            string
		params, results []api.ValueType
	}{
		{"alloc", []api.ValueType{api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}},
		{"invoke", []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI64}},
	} {
		f := c.ExportedFunctions()[s.name]
		if f == nil || !bytes.Equal(f.ParamTypes(), s.params) || !bytes.Equal(f.ResultTypes(), s.results) {
			return false
		}
	}
	return true
}
func validateWASM(ctx context.Context, mod []byte) error {
	return validateWASMPolicy(ctx, mod, false)
}
func validateWASMPolicy(ctx context.Context, mod []byte, hosted bool) error {
	r := runtimeFor(ctx)
	defer r.Close(ctx)
	c, e := r.CompileModule(ctx, mod)
	if e != nil {
		return ErrModule
	}
	defer c.Close(ctx)
	if !abiOK(c, hosted) {
		return ErrModule
	}
	return nil
}

var labelRE = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func hostname(s string) (string, bool) {
	for _, r := range s {
		if r > 127 {
			return "", false
		}
	}
	s = strings.ToLower(strings.TrimSuffix(s, "."))
	if len(s) < 3 || len(s) > 253 || !strings.Contains(s, ".") || net.ParseIP(s) != nil || strings.HasSuffix(s, ".localhost") {
		return "", false
	}
	for _, l := range strings.Split(s, ".") {
		if !labelRE.MatchString(l) {
			return "", false
		}
	}
	return s, true
}
func output(raw []byte) (json.RawMessage, error) {
	v, ok := readJSON(raw, maxResult)
	m, _ := v.(map[string]any)
	if !ok || !only(m, "nameservers") {
		return nil, ErrResult
	}
	ns, ok := m["nameservers"].([]any)
	if !ok || len(ns) < 2 || len(ns) > 8 {
		return nil, ErrResult
	}
	seen := map[string]bool{}
	names := make([]string, 0, len(ns))
	for _, x := range ns {
		s, ok := x.(string)
		n, valid := hostname(s)
		if !ok || !valid || seen[n] {
			return nil, ErrResult
		}
		seen[n] = true
		names = append(names, n)
	}
	return json.Marshal(map[string]any{"nameservers": names})
}

// InvokeScoped validates exactly the caller's configuration schema. The scope
// is chosen by the authenticated host, never by the guest or a user-supplied ID.
func InvokeScoped(ctx context.Context, p *Package, scope, action string, config, input json.RawMessage) (json.RawMessage, error) {
	return InvokeWithHost(ctx, p, scope, action, config, input, nil)
}

// InvokeWithHost executes a freshly instantiated package. Callers bind a broker
// to the exact approved digest, authenticated principal and domain, not guest input.
// Pure packages need no broker. A hosted package never silently executes as pure.
func InvokeWithHost(ctx context.Context, p *Package, scope, action string, config, input json.RawMessage, host HostCall) (json.RawMessage, error) {
	if ctx == nil || ctx.Err() != nil || p == nil || len(p.wasm) == 0 || (p.permissions.Any() && host == nil) {
		return nil, ErrRequest
	}
	dns := action == "resolve_nameservers" && p.HasCapability("dns.nameservers")
	if !dns && !(action == "run" && p.HasCapability("plugin.task")) {
		return nil, ErrRequest
	}
	if e := p.ValidateConfig(scope, config); e != nil {
		return nil, e
	}
	v, ok := readJSON(input, MaxConfigSize+1024)
	m, _ := v.(map[string]any)
	if !ok || !only(m, "domain", "domain_input") {
		return nil, ErrRequest
	}
	clean := map[string]any{}
	if value, present := m["domain"]; present || dns {
		d, ok := value.(string)
		domain, valid := hostname(d)
		if !ok || !valid {
			return nil, ErrRequest
		}
		clean["domain"] = domain
	}
	if values, present := m["domain_input"]; present || (dns && p.domainInput != nil) {
		if !dns || p.domainInput == nil || !present {
			return nil, ErrRequest
		}
		raw, err := json.Marshal(values)
		if err != nil {
			return nil, ErrConfig
		}
		normalized, err := p.NormalizeDomainInput(raw)
		if err != nil {
			return nil, err
		}
		clean["domain_input"] = normalized
	}
	// Secret fields never enter the ordinary invocation envelope, including
	// when both raw access and host-side Authorization are approved.
	cv, secrets := p.splitConfig(scope, config)
	req, e := json.Marshal(struct {
		Action string         `json:"action"`
		Config any            `json:"config"`
		Input  map[string]any `json:"input"`
	}{action, cv, clean})
	if e != nil || len(req) > 2*MaxConfigSize+1024 {
		return nil, ErrConfig
	}
	domain, _ := clean["domain"].(string)
	b, e := executeGuest(ctx, p, req, scope, action, domain, host, false, secrets)
	if e != nil {
		return nil, e
	}
	// Decode now and re-encode only the promised nameserver result; no wasm
	// stack trace, vendor text, other data, or reference to guest memory escapes.
	if dns {
		result, err := output(b)
		if err == nil && secrets.ContainsJSON(result) {
			return nil, ErrResult
		}
		return result, err
	}
	v, valid := readJSON(b, maxResult)
	obj, _ := v.(map[string]any)
	msg, _ := obj["message"].(string)
	if !valid || !only(obj, "message") || strings.TrimSpace(msg) == "" || !safeText(msg, 512) || secrets.contains(msg) {
		return nil, ErrResult
	}
	return json.Marshal(map[string]string{"message": msg})
}

func executeGuest(ctx context.Context, p *Package, req []byte, scope, action, domain string, host HostCall, backend bool, secrets SecretValues) ([]byte, error) {
	if !takeSlot() {
		return nil, ErrBusy
	}
	defer freeSlot()
	limit := executionTime
	if p.permissions.Any() || backend || (scope == "backend-notification" && p.backendType == BackendPayment) {
		limit = hostedTime
	}
	if backend {
		limit = 7 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	r := runtimeFor(ctx)
	defer r.Close(ctx)
	compiled, e := r.CompileModule(ctx, p.wasm)
	if e != nil {
		return nil, ErrExecution
	}
	var calls *hostBridge
	if p.permissions.Any() || backend || (scope == "backend-notification" && p.backendType == BackendPayment) {
		calls = &hostBridge{call: host, perms: p.permissions, secrets: secrets, scope: scope, action: action, domain: domain}
		_, e = r.NewHostModuleBuilder(hostModule).NewFunctionBuilder().WithFunc(calls.dispatch).Export(hostImport).Instantiate(ctx)
		if e != nil {
			return nil, ErrExecution
		}
	}
	// No start section, no implicit exported _start and no shared state.
	guest, e := r.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithStartFunctions())
	if e != nil {
		return nil, ErrExecution
	}
	// TinyGo reactors use a zero-argument initializer to set up internal globals.
	// Run it only during an explicitly authorized invocation inside the same budget.
	if init := guest.ExportedFunction("_initialize"); init != nil {
		if _, e = init.Call(ctx); e != nil {
			return nil, ErrExecution
		}
	}
	n := uint64(len(req))
	a, e := guest.ExportedFunction("alloc").Call(ctx, n)
	if e != nil || len(a) != 1 || a[0] == 0 || !guest.Memory().Write(uint32(a[0]), req) {
		return nil, ErrExecution
	}
	if calls != nil {
		if calls.failed {
			return nil, ErrExecution
		}
		calls.active = true
	}
	res, e := guest.ExportedFunction("invoke").Call(ctx, a[0], n)
	if calls != nil {
		calls.active = false
	}
	if e != nil || ctx.Err() != nil || len(res) != 1 || (calls != nil && calls.failed) || (backend && (calls == nil || calls.count != 1)) {
		return nil, ErrExecution
	}
	ptr, size := uint32(res[0]>>32), uint32(res[0])
	if size == 0 || size > maxResult {
		return nil, ErrResult
	}
	b, ok := guest.Memory().Read(ptr, size)
	if !ok {
		return nil, ErrResult
	}
	return append([]byte(nil), b...), nil
}
