package powerdns

import "testing"

func TestAliasResolverAddress(t *testing.T) {
	for _, s := range []string{"127.0.0.1:5353", "9.9.9.9", "::1", "[2001:db8::1]:53"} {
		if !usableAliasResolver(s) {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", "***", "no", "0.0.0.0", "::", "224.0.0.1:53", "10.1.1.1:0", "255.255.255.255", "https://x.invalid"} {
		if usableAliasResolver(s) {
			t.Errorf("accepted %q", s)
		}
	}
}
