package powerdns

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeleteZoneAbsentRequiresAuthoritativeStatus(t *testing.T) {
	for _, tc := range []struct {
		status int
		text   string
		absent bool
	}{
		{404, "not found", true}, {422, `{"error":"Could not find domain 'demo.test.'"}`, true},
		{422, "missing API key", false}, {403, "not found", false}, {502, "could not find domain on upstream; status 404", false},
	} {
		t.Run(fmt.Sprint(tc.status, tc.absent), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.text) }))
			defer srv.Close()
			err := NewClient(srv.URL, "test").DeleteZone("demo.test")
			if err == nil || IsNotFound(err) != tc.absent {
				t.Fatalf("unexpected error classification %v", err)
			}
		})
	}
}
