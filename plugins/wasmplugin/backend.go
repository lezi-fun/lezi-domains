// Typed lifecycle capabilities use the same isolated guest ABI, but never the
// general-purpose task broker. A guest may request its one bound operation;
// the host supplies the resource, credentials and destination independently.
package wasmplugin

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

const BackendAPI = "3.0.0"
const BackendRegistrar = "backend.registrar"
const BackendOAuth = "backend.oauth"
const BackendPayment = "backend.payment"

const FreeDNSProtocol = "freedns-v1"

type BackendSpec struct {
	CallbackVerification string            `json:"callback_verification,omitempty"`
	Protocol             string            `json:"protocol,omitempty"`
	FieldAliases         map[string]string `json:"field_aliases,omitempty"`
	Endpoints            map[string]string `json:"endpoints"`
	Suffixes             []string          `json:"suffixes,omitempty"`
	OrderSchema          json.RawMessage   `json:"order_schema,omitempty"`
}

var wireAlias = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func (s *BackendSpec) Valid(kind string) bool {
	if s == nil || s.CallbackVerification != "" && (s.CallbackVerification != "guest" || kind != BackendPayment) {
		return false
	}
	keys := []string{"state", "create", "set_ns", "release"}
	if s.Protocol != "" {
		if kind != BackendRegistrar || s.Protocol != FreeDNSProtocol || len(s.FieldAliases) != 0 || len(s.OrderSchema) == 0 {
			return false
		}
		schema, e := parseSchema(s.OrderSchema)
		if e != nil {
			return false
		}
		if _, hasA := schema.fields["apex_ipv4"]; !hasA {
			if _, hasAAAA := schema.fields["apex_ipv6"]; !hasAAAA {
				return false
			}
		}
		for k, f := range schema.fields {
			if f.typ != "string" || (k != "apex_ipv4" && k != "apex_ipv6" && k != "apex_txt") {
				return false
			}
		}
		keys = []string{"api"}
	}
	if kind == BackendOAuth {
		keys = []string{"authorize", "token", "userinfo"}
		if len(s.Suffixes) > 0 || len(s.OrderSchema) > 0 {
			return false
		}
	} else if kind == BackendPayment {
		keys = []string{"create", "verify"}
		if len(s.Suffixes) > 0 || len(s.OrderSchema) > 0 {
			return false
		}
	} else if kind == BackendRegistrar {
		if len(s.Suffixes) == 0 || len(s.Suffixes) > 32 {
			return false
		}
		seen := map[string]bool{}
		for _, v := range s.Suffixes {
			if !exactPublicHost(v) || seen[v] || len(v) > 100 {
				return false
			}
			seen[v] = true
		}
		if len(s.OrderSchema) > 0 {
			if _, err := parseSchema(s.OrderSchema); err != nil {
				return false
			}
		}
	} else {
		return false
	}
	if len(s.FieldAliases) > 0 {
		if kind != BackendRegistrar {
			return false
		}
		wireKeys := []string{"domain", "state", "revision", "creation_intent", "owner_ref", "nameservers", "parameters", "protocol", "action", "if_revision", "idempotency_key"}
		seen := map[string]bool{}
		for k, alias := range s.FieldAliases {
			if !slices.Contains(wireKeys, k) || !wireAlias.MatchString(alias) || slices.Contains(wireKeys, alias) || seen[alias] {
				return false
			}
			seen[alias] = true
		}
	}
	if len(s.Endpoints) != len(keys) {
		return false
	}
	seen := map[string]bool{}
	host := ""
	for _, k := range keys {
		v := s.Endpoints[k]
		if !writeURL(v) || seen[v] {
			return false
		}
		seen[v] = true
		u, _ := url.Parse(v)
		if host == "" {
			host = u.Host
		}
		if kind != BackendOAuth && u.Host != host {
			return false
		}
	}
	return true
}
func (s *BackendSpec) ValidateOrder(raw json.RawMessage) bool {
	if s == nil || len(s.OrderSchema) == 0 {
		return len(raw) == 0 || strings.TrimSpace(string(raw)) == "{}"
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if s.Protocol == FreeDNSProtocol {
		if _, ok := FreeDNSRecords(raw); !ok {
			return false
		}
	}
	cs, e := parseSchema(s.OrderSchema)
	return e == nil && cs.valid(raw)
}
func (p *Package) BackendInvocation(ctx context.Context, action string, input json.RawMessage, forward HostCall) error {
	if p == nil || p.backendType == "" || ctx == nil || forward == nil {
		return ErrRequest
	}
	if p.backendType == BackendRegistrar {
		switch action {
		case "registrar.state", "registrar.create", "registrar.set_ns", "registrar.release":
		default:
			return ErrRequest
		}
	} else if p.backendType == BackendPayment {
		if action != "payment.create" && action != "payment.verify" {
			return ErrRequest
		}
	} else if p.backendType != BackendOAuth || action != "oauth.verify" {
		return ErrRequest
	}
	v, ok := readJSON(input, MaxConfigSize+2048)
	if !ok {
		return ErrRequest
	}
	req, e := json.Marshal(map[string]any{"action": action, "input": v, "config": map[string]any{}})
	if e != nil {
		return ErrRequest
	}
	b, e := executeGuest(ctx, p, req, "backend", action, "", forward, true, SecretValues{})
	if e != nil {
		return e
	}
	val, ok := readJSON(b, maxResult)
	obj, _ := val.(map[string]any)
	if !ok || !only(obj, "ok") || obj["ok"] != true {
		return ErrResult
	}
	return nil
}
