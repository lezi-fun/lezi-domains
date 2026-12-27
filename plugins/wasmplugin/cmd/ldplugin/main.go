// Command ldplugin packages, checks and locally exercises a plugin without ambient host access.
// It never installs or enables a plugin, contacts a provider, or changes DNS.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"opendomain/plugins/wasmplugin"
)

var usage = errors.New("usage: ldplugin pack -dir DIR -wasm FILE -out NEWFILE | verify PACKAGE | run PACKAGE admin|user CONFIG.json DOMAIN | demo-task PACKAGE admin|user CONFIG.json [DOMAIN]")

func limited(path string, max int) ([]byte, error) {
	s, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !s.Mode().IsRegular() || s.Size() > int64(max) {
		return nil, errors.New("not a bounded regular file")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if len(b) > max {
		return nil, errors.New("file exceeds size limit")
	}
	return b, e
}
func digest(b []byte) string { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }
func pack(args []string) (string, error) {
	flags := flag.NewFlagSet("pack", flag.ContinueOnError)
	dir := flags.String("dir", "", "manifest + schema directory")
	wasm := flags.String("wasm", "", "independently compiled module")
	out := flags.String("out", "", "new .ldplugin (existing files are never overwritten)")
	if e := flags.Parse(args); e != nil {
		return "", e
	}
	if *dir == "" || *wasm == "" || *out == "" || flags.NArg() != 0 {
		return "", usage
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range []string{"manifest.json", "config.schema.json", "user-config.schema.json", "plugin.wasm", "README.md", "LICENSE", "locales/en-US.json", "locales/zh-CN.json"} {
		path := filepath.Join(*dir, filepath.FromSlash(name))
		max := wasmplugin.MaxConfigSize
		if name == "plugin.wasm" {
			path = *wasm
			max = wasmplugin.MaxWASMSize
		}
		b, e := limited(path, max)
		if e != nil {
			if os.IsNotExist(e) && name != "manifest.json" && name != "config.schema.json" && name != "plugin.wasm" {
				continue
			}
			return "", e
		}
		// Store with deterministic timestamp and mode so identical source inputs
		// yield identical bytes regardless of local clock or compressor version.
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		h.SetMode(0644)
		h.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		w, e := z.CreateHeader(h)
		if e != nil {
			return "", e
		}
		if _, e = w.Write(b); e != nil {
			return "", e
		}
	}
	if e := z.Close(); e != nil {
		return "", e
	}
	if _, e := wasmplugin.ParsePackage(buf.Bytes()); e != nil {
		return "", e
	}
	f, e := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
	if e != nil {
		return "", e
	}
	_, e = f.Write(buf.Bytes())
	ce := f.Close()
	if e != nil || ce != nil {
		os.Remove(*out)
		return "", errors.New("could not write package")
	}
	return digest(buf.Bytes()), nil
}
func run(a []string) (string, error) {
	if len(a) < 2 {
		return "", usage
	}
	if a[0] == "pack" {
		return pack(a[1:])
	}
	switch a[0] {
	case "verify":
		if len(a) != 2 {
			return "", usage
		}
	case "run":
		if len(a) != 5 {
			return "", usage
		}
	case "demo-task":
		if len(a) != 4 && len(a) != 5 {
			return "", usage
		}
	default:
		return "", usage
	}
	b, e := limited(a[1], wasmplugin.MaxPackageSize)
	if e != nil {
		return "", e
	}
	p, e := wasmplugin.ParsePackage(b)
	if e != nil {
		return "", e
	}
	if a[0] == "verify" {
		return fmt.Sprintf("%s %s sha256:%s", p.Manifest.ID, p.Manifest.Version, digest(b)), nil
	}
	cfg, e := limited(a[3], wasmplugin.MaxConfigSize)
	if e != nil {
		return "", e
	}
	if a[0] == "demo-task" {
		domain := ""
		if len(a) == 5 {
			domain = a[4]
		}
		return offlineTask(p, a[2], cfg, domain)
	}
	input, _ := json.Marshal(map[string]string{"domain": a[4]})
	r, e := wasmplugin.InvokeScoped(context.Background(), p, a[2], "resolve_nameservers", cfg, input)
	return string(r), e
}
func main() {
	s, e := run(os.Args[1:])
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	fmt.Println(s)
}
