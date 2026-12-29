package plugins

import "encoding/json"

// A guest can opt into its digest-reviewed alternate wire vocabulary. Only
// key names change. No guest can replace an account, amount, owner, selected
// form value, nameserver, request ID or revision, or choose a URL.
type providerWire map[string]string

func (w providerWire) key(k string) string {
	if x := w[k]; x != "" {
		return x
	}
	return k
}
func (w providerWire) encode(m map[string]any) map[string]any {
	if len(w) == 0 {
		return m
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[w.key(k)] = v
	}
	return out
}
func (w providerWire) state(b []byte, s *registrarState) bool {
	if len(w) == 0 {
		return json.Unmarshal(b, s) == nil
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return false
	}
	norm := map[string]json.RawMessage{}
	for _, k := range []string{"domain", "state", "owner_ref", "nameservers", "revision", "creation_intent"} {
		if v, ok := raw[w.key(k)]; ok {
			norm[k] = v
		}
	}
	r, _ := json.Marshal(norm)
	return json.Unmarshal(r, s) == nil
}
func (d *backendRegistrar) wire(args json.RawMessage) (providerWire, bool) {
	if string(args) == "{}" {
		return nil, true
	}
	if string(args) != `{"use_field_aliases":true}` || len(d.pkg.Manifest.Backend.FieldAliases) == 0 {
		return nil, false
	}
	return providerWire(d.pkg.Manifest.Backend.FieldAliases), true
}
