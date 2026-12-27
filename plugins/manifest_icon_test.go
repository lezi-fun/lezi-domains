package plugins

import (
	"encoding/json"
	"testing"
)

func TestOptionalBundledIcon(t *testing.T) {
	base := map[string]any{"schema_version": 1, "id": "team", "name": "Team", "version": "1.0.0", "driver": OAuthV1, "description": "Team login"}
	raw, _ := json.Marshal(base)
	if m, err := Parse(raw); err != nil || m.Icon != "" {
		t.Fatalf("v1 without icon: %v", err)
	}
	for _, id := range []string{"globe", "network", "server", "cloud", "shield", "key", "layers", "orbit", "puzzle", "code", "fingerprint", "workflow"} {
		base["icon"] = id
		raw, _ = json.Marshal(base)
		if m, err := Parse(raw); err != nil || m.Icon != id {
			t.Fatalf("%s: %v", id, err)
		}
	}
	for _, id := range []any{"", "https://example.test/picture.svg", "<svg/>", "unknown", nil, 42} {
		base["icon"] = id
		raw, _ = json.Marshal(base)
		if _, err := Parse(raw); err == nil {
			t.Fatalf("invalid icon accepted: %v", id)
		}
	}
}
