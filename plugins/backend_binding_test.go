package plugins

import (
	"testing"

	"opendomain/plugins/wasmplugin"
)

func TestFreeDNSSettingsAcceptEndpointOrOrigin(t *testing.T) {
	m := Manifest{Driver: wasmRegistrar, Backend: &wasmplugin.BackendSpec{
		Protocol:  wasmplugin.FreeDNSProtocol,
		Endpoints: map[string]string{"api": "https://dash.freedns.my/api.php"},
		Suffixes:  []string{"us.ci"},
	}}
	for _, base := range []string{"https://dash.freedns.my/api.php", "https://dash.freedns.my", ""} {
		s := Settings{BaseURL: base, APIKey: "test"}
		if _, err := s.validate(m); err != nil {
			t.Fatalf("base %q: %v", base, err)
		}
		if s.BaseURL != "https://dash.freedns.my" {
			t.Fatalf("base %q normalized to %q", base, s.BaseURL)
		}
	}
	s := Settings{BaseURL: "https://evil.example/api.php", APIKey: "test"}
	if _, err := s.validate(m); err == nil {
		t.Fatal("foreign endpoint accepted")
	}
}
