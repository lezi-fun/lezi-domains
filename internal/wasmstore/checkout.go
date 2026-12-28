package wasmstore

import (
	"context"
	"encoding/json"
	"gorm.io/gorm"
	"opendomain/internal/config"
	"opendomain/plugins/wasmplugin"
)

// PreviewCheckout performs deterministic local computation only: no guest
// broker, no domain context, and only the buyer's own configuration. The name
// is a candidate supplied by the root-domain-aware registration handler.
func PreviewCheckout(ctx context.Context, tx *gorm.DB, cfg *config.Config, id, hash string, actor uint, domain string, values json.RawMessage) ([]string, error) {
	if actor == 0 || !ValidHost(domain) || len(hash) != 64 {
		return nil, ErrInvalid
	}
	r, err := locked(tx, id, "SHARE")
	if err != nil {
		return nil, err
	}
	if hash != r.Digest {
		return nil, ErrConflict
	}
	p, err := verified(r)
	if err != nil {
		return nil, err
	}
	if !p.HasCapability("dns.nameservers") || p.HasCapability("plugin.task") || p.HostPermissions().Any() {
		return nil, ErrDenied
	}
	data, err := invocationConfig(tx, cfg, r, p, "user", actor, false)
	if err != nil {
		return nil, err
	}
	input := map[string]any{"domain": domain}
	if len(p.Manifest.DomainInput) > 0 {
		if len(values) == 0 {
			return nil, ErrInvalid
		}
		input["domain_input"] = values
	} else if len(values) != 0 {
		return nil, ErrInvalid
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, ErrInvalid
	}
	out, err := wasmplugin.InvokeScoped(ctx, p, "user", "resolve_nameservers", data, raw)
	if err != nil {
		return nil, ErrInvalid
	}
	return nameservers(out)
}
