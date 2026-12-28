// Raw modules still need the developer's explicit manifest and configuration
// contracts. Package them in the SDK's canonical order and format, never infer
// imports/permissions, and let the ordinary installer validate every byte.
package wasmplugin

import (
	"archive/zip"
	"bytes"
	"time"
)

func PackRaw(module, manifest, admin, user []byte) ([]byte, error) {
	if len(module) < 8 || len(module) > MaxWASMSize || len(manifest) == 0 || len(manifest) > MaxManifestSize || len(admin) == 0 || len(admin) > MaxConfigSize || len(user) > MaxConfigSize {
		return nil, ErrPackage
	}
	var b bytes.Buffer
	b.Grow(len(module) + len(manifest) + len(admin) + len(user) + 1024)
	z := zip.NewWriter(&b)
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"manifest.json", manifest}, {"config.schema.json", admin}, {"user-config.schema.json", user}, {"plugin.wasm", module},
	} {
		if f.name == "user-config.schema.json" && f.data == nil {
			continue
		}
		h := &zip.FileHeader{Name: f.name, Method: zip.Store}
		h.SetMode(0644)
		h.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		w, err := z.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err = w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
