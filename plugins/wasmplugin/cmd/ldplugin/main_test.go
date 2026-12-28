package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Actual distribution package as built from the separate Go/TinyGo module.
func TestDistributionCLI(t *testing.T) {
	dir := "../../examples/zone-policy"
	packaged := filepath.Join(dir, "dist/zone-policy.ldplugin")
	v, e := run([]string{"verify", packaged})
	if e != nil || !strings.HasPrefix(v, "zone-policy 1.0.0 sha256:") {
		t.Fatal(v, e)
	}
	d := t.TempDir()
	config := filepath.Join(d, "config.json")
	if e = os.WriteFile(config, []byte(`{"pool":"green"}`), 0600); e != nil {
		t.Fatal(e)
	}
	v, e = run([]string{"run", packaged, "user", config, "test.example.net"})
	if e != nil || v != `{"nameservers":["green1.example.net","green2.example.net"]}` {
		t.Fatal(v, e)
	}
	original, e := os.ReadFile(packaged)
	if e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(original), int64(len(original)))
	if e != nil {
		t.Fatal(e)
	}
	module := filepath.Join(d, "compiled.wasm")
	for _, f := range z.File {
		if f.Name == "plugin.wasm" {
			r, e := f.Open()
			if e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(r)
			r.Close()
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(module, b, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	out := filepath.Join(d, "fresh.ldplugin")
	a := []string{"pack", "-dir", dir, "-wasm", module, "-out", out}
	if _, e = run(a); e != nil {
		t.Fatal(e)
	}
	actual, e := os.ReadFile(out)
	if e != nil || !bytes.Equal(actual, original) {
		t.Fatal("expected deterministic archive", e)
	}
	if _, e = run(a); e == nil {
		t.Fatal("overwrote existing package")
	}
}

func TestOfflineHostedDistribution(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.json")
	if e := os.WriteFile(config, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	pkg := "../../examples/workspace-check/dist/workspace-check.ldplugin"
	if msg, e := run([]string{"verify", pkg}); e != nil || !strings.HasPrefix(msg, "workspace-check 1.0.0 sha256:") {
		t.Fatal(msg, e)
	}
	res, e := run([]string{"demo-task", pkg, "user", config})
	if e != nil || !strings.Contains(res, "offline-demo") || !strings.Contains(res, "First check completed") || !strings.Contains(res, "previous private marker") {
		t.Fatal(res, e)
	}
	res, e = run([]string{"demo-task", pkg, "admin", config, "demo.example.net"})
	if e != nil || strings.Count(res, "Selected domain verified") != 2 {
		t.Fatal(res, e)
	}
}
