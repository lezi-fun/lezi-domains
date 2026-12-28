package wasmstore

import (
	"errors"
	"testing"
)

func TestGuestNameserverEnvelope(t *testing.T) {
	valid, err := nameservers([]byte(`{"nameservers":["Ns1.example.net.","ns2.example.net"]}`))
	if err != nil || len(valid) != 2 || valid[0] != "ns1.example.net" {
		t.Fatal(valid, err)
	}
	for _, s := range []string{
		`{}`, `{"nameservers":["ns.example.net"]}`,
		`{"nameservers":["ns.example.net","NS.example.net."]}`,
		`{"nameservers":["127.0.0.1","ns.example.net"]}`,
		`{"nameservers":["first.localhost","ns.example.net"]}`,
		`{"nameservers":["https://ns.example.net","dns.example.net"]}`,
		`{"nameservers":["one.example.net","two.example.net"],"extra":1}`,
		`{"nameservers":["one.example.net","two.example.net"]} {"other": 1}`,
	} {
		if _, err := nameservers([]byte(s)); !errors.Is(err, ErrGuest) {
			t.Fatalf("expected a generic guest error: %v", err)
		}
	}
}
func TestExecutionAdmissionIsBounded(t *testing.T) {
	var release []func()
	for i := 0; i < cap(slots); i++ {
		done, err := Acquire()
		if err != nil {
			t.Fatal(err)
		}
		release = append(release, done)
	}
	if _, err := Acquire(); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	for _, done := range release {
		done()
	}
	done, err := Acquire()
	if err != nil {
		t.Fatal(err)
	}
	done()
}
