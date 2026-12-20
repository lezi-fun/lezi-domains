package noxc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegisterApprovedDelegates(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/partner/v1/domains" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"success":true,"items":[]}`))
		case r.URL.Path == "/api/partner/v1/check":
			_, _ = w.Write([]byte(`{"success":true,"available":true,"enough":true,"cost":60,"pay":60,"points":1000}`))
		case r.URL.Path == "/api/partner/v1/domains":
			_, _ = w.Write([]byte(`{"success":true,"fqdn":"hello.noxc.uk","status":"approved","pay":60,"points":940}`))
		case r.URL.Path == "/api/partner/v1/nameservers":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["fqdn"] != "hello.noxc.uk" {
				t.Errorf("ns fqdn=%v", body["fqdn"])
			}
			_, _ = w.Write([]byte(`{"success":true,"delegated":true}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "nk_test")
	if err := c.Register(context.Background(), "hello", "noxc.uk", []string{"alpha.feok.uk", "bravo.feok.uk"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(paths, ","), "POST /api/partner/v1/nameservers") {
		t.Fatalf("paths=%v", paths)
	}
}

func TestRegisterPendingAndPoints(t *testing.T) {
	mk := func(check string) *Client {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Path == "/api/partner/v1/domains" {
				_, _ = w.Write([]byte(`{"success":true,"items":[{"fqdn":"hello.noxc.uk","status":"pending"}]}`))
				return
			}
			_, _ = w.Write([]byte(check))
		}))
		t.Cleanup(srv.Close)
		return New(srv.URL, "nk_test")
	}
	err := mk("").Register(context.Background(), "hello", "noxc.uk", nil)
	if !errors.Is(err, ErrPending) {
		t.Fatalf("pending err=%v", err)
	}
	// 积分不足：域名不存在 + check enough=false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/partner/v1/domains" {
			_, _ = w.Write([]byte(`{"success":true,"items":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"available":true,"enough":false,"pay":60,"points":40}`))
	}))
	defer srv.Close()
	err = New(srv.URL, "nk_test").Register(context.Background(), "hello", "noxc.uk", nil)
	if !errors.Is(err, ErrInsufficientPoints) {
		t.Fatalf("points err=%v", err)
	}
	if err := New(srv.URL, "").Register(context.Background(), "x", "noxc.uk", nil); err == nil {
		t.Fatal("missing key should error")
	}
}
