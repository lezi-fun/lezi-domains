package plugins

import (
	"fmt"
	"net/http"
	"testing"

	"opendomain/internal/models"
)

func TestDNSSECDeclarationAndProviderCapability(t *testing.T) {
	db, cfg := providerFixture(t, func(r *http.Request) string { t.Fatal("capability discovery must not contact provider"); return "" })
	base := `{"schema_version":1,"id":"edge-signer","name":"Edge signer","version":"1.0.0","driver":"%s","description":"Fixture"%s}`
	signed, err := Parse([]byte(fmt.Sprintf(base, PowerDNSV1, `,"dnssec":true`)))
	if err != nil || !signed.DNSSEC {
		t.Fatalf("explicit declaration rejected: %v %+v", err, signed)
	}
	for _, field := range []string{`,"dnssec":false`, ""} {
		m, e := Parse([]byte(fmt.Sprintf(base, PowerDNSV1, field)))
		if e != nil || m.DNSSEC {
			t.Fatalf("undeclared DNSSEC accepted: %+v %v", m, e)
		}
	}
	for _, field := range []string{`,"dnssec":null`, `,"dnssec":"true"`, `,"dnssec":true,"dnssec":false`} {
		if _, e := Parse([]byte(fmt.Sprintf(base, PowerDNSV1, field))); e == nil {
			t.Fatal("invalid declaration", field)
		}
	}
	for _, driver := range []string{ZerexaV1, NoxcV2, CloudflareV4, DNSPodV3, NameserversV1, OAuthV1} {
		extra := `,"dnssec":true`
		if driver == ZerexaV1 || driver == NoxcV2 {
			extra += `,"suffixes":["example.test"]`
		}
		if _, e := Parse([]byte(fmt.Sprintf(base, driver, extra))); e == nil {
			t.Fatal("unsupported driver claims DNSSEC", driver)
		}
	}
	if err := Install(db, signed); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"edge-dns", "edge-signer"} {
		if err := Configure(db, cfg, id, Settings{BaseURL: "https://dns.site.test", APIKey: "fixture-only", Options: Options{ServerID: "edge", Nameservers: []string{"a.ns.test", "b.ns.test"}}}); err != nil {
			t.Fatal(err)
		}
	}
	root := models.RootDomain{Domain: "example.test", Provider: "local", UseDefaultNameservers: true, Nameservers: `["a.ns.test","b.ns.test"]`}
	for _, tc := range []struct {
		dns, provider, parent string
		managed, want         bool
	}{
		{"", "local", "", true, true},
		{"edge-dns", "local", "", true, false},
		{"edge-signer", "local", "", true, true},
		{"edge-signer", "local", "cloudflare", true, false},
		{"edge-signer", "local", "dnspod", true, false},
		{"", "noxc", "", true, false},
		{"edge-signer", "freedns", "", true, false},
		{"edge-signer", "local", "", false, false},
		{"missing", "local", "", true, false},
	} {
		root.DNSPluginID, root.Provider, root.ParentPluginID, root.UseDefaultNameservers = tc.dns, tc.provider, tc.parent, tc.managed
		if got := DNSSECSupported(db, cfg, &root); got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
	root.DNSPluginID, root.Provider, root.ParentPluginID, root.UseDefaultNameservers = "edge-signer", "local", "", true
	root.Nameservers = "[]"
	if DNSSECSupported(db, cfg, &root) {
		t.Fatal("missing provider NS")
	}
}
