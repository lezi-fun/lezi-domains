package plugins

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"opendomain/internal/models"
	"opendomain/pkg/noxc"
)

// All remote calls terminate at this in-process server. A failed or ambiguous
// open release is not a signal to perform an unrelated reset.
func TestNoxcCleanupAcknowledgement(t *testing.T) {
	tests := []struct {
		name, mode, returnedNS             string
		scanner, wantErr                   bool
		wantReads, wantDeletes, wantResets int
	}{
		{"partner-release-fallback", "partner", `{"success":true}`, false, false, 1, 0, 1},
		{"rejected-reset", "partner", `{"success":false,"message":"sensitive-marker"}`, false, true, 1, 0, 1},
		{"incomplete-ack", "partner", `{"success":true,"ns":["a.ns.test"]}`, false, true, 1, 0, 1},
		{"invalid-ack", "partner", `{"success":true,"ns":42}`, false, true, 1, 0, 1},
		{"full-ack", "partner", `{"success":true,"ns":["B.NS.test.","A.ns.test"]}`, false, false, 1, 0, 1},
		{"open-release", "open", "", false, false, 2, 1, 0},
		{"open-release-unknown", "open-fail", "", false, true, 2, 1, 0},
		{"partner-list-missing-name", "not-in-partner-list", "", false, true, 1, 0, 0},
		{"lookup-fail", "read-fail", "", false, true, 1, 0, 0},
		{"scanner-only-resets", "partner", `{"success":false,"message":"sensitive-marker"}`, true, true, 0, 0, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var reads, releases, resets int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "GET" && r.URL.Path == "/api/partner/v1/domains":
					reads++
					if tc.mode == "read-fail" {
						http.Error(w, "sensitive-marker", 503)
						return
					}
					if tc.mode == "not-in-partner-list" {
						fmt.Fprint(w, `{"success":true,"items":[]}`)
						return
					}
					if strings.HasPrefix(tc.mode, "open") {
						w.WriteHeader(403)
						fmt.Fprint(w, `{"success":false,"partnerKeyMismatch":true}`)
						return
					}
					fmt.Fprint(w, `{"success":true,"items":[{"id":7,"fqdn":"demo.unit.test","status":"approved"}]}`)
				case r.Method == "GET" && r.URL.Path == "/api/open/v1/domains":
					reads++
					fmt.Fprint(w, `{"success":true,"items":[{"id":7,"fqdn":"demo.unit.test","status":"approved"}]}`)
				case r.Method == "DELETE" && r.URL.Path == "/api/open/v1/domains/7":
					releases++
					if tc.mode == "open-fail" {
						http.Error(w, "sensitive-marker", 503)
						return
					}
					fmt.Fprint(w, `{"success":true}`)
				case r.Method == "POST" && r.URL.Path == "/api/partner/v1/nameservers":
					resets++
					fmt.Fprint(w, tc.returnedNS)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			d := noxcDriver{noxc.New(srv.URL, "test-only")}
			err := upstreamError(d.remove(t.Context(), &models.Domain{FullDomain: "demo.unit.test"}, []string{"a.ns.test", "b.ns.test"}, tc.scanner))
			if (err != nil) != tc.wantErr || (err != nil && strings.Contains(err.Error(), "sensitive-marker")) {
				t.Fatalf("result=%v", err)
			}
			if reads != tc.wantReads || releases != tc.wantDeletes || resets != tc.wantResets {
				t.Errorf("got reads=%d release=%d reset=%d", reads, releases, resets)
			}
		})
	}
}
