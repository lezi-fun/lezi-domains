package plugins

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"

	"gorm.io/gorm"
)

// The override is separate from the immutable manifest and credential binding.
// Only constructors below can produce a non-empty DisplayIcon.
const MaxIconInput = 64 << 10

type DisplayIcon struct{ value string }

func (i DisplayIcon) Value() string { return i.value }
func SymbolIcon(s string) (DisplayIcon, error) {
	if s == "" || validPluginIcon(s) || s == "github" || s == "nodeloc" || s == "cloudflare" || s == "dnspod" {
		return DisplayIcon{s}, nil
	}
	return DisplayIcon{}, ErrSettings
}
func RasterIcon(b []byte) (DisplayIcon, error) {
	if len(b) == 0 || len(b) > MaxIconInput {
		return DisplayIcon{}, ErrSettings
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 256 || cfg.Height > 256 {
		return DisplayIcon{}, ErrSettings
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return DisplayIcon{}, ErrSettings
	}
	// Area average in premultiplied space, preserving transparency and aspect.
	// No metadata, ancillary chunks, trailing bytes or animation survive.
	side := max(cfg.Width, cfg.Height, 64)
	w, h := max(1, 64*cfg.Width/side), max(1, 64*cfg.Height/side)
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, bb, a, n uint64
			for j := y * cfg.Height / h; j < (y+1)*cfg.Height/h; j++ {
				for i := x * cfg.Width / w; i < (x+1)*cfg.Width/w; i++ {
					rr, gg, bv, aa := src.At(i, j).RGBA()
					r += uint64(rr)
					g += uint64(gg)
					bb += uint64(bv)
					a += uint64(aa)
					n++
				}
			}
			dst.Set(x, y, color.RGBA64{R: uint16(r / n), G: uint16(g / n), B: uint16(bb / n), A: uint16(a / n)})
		}
	}
	var buf bytes.Buffer
	if png.Encode(&buf, dst) != nil || buf.Len() > (18<<10)-32 {
		return DisplayIcon{}, ErrSettings
	}
	return DisplayIcon{"data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

func SetIcon(db *gorm.DB, id string, icon DisplayIcon) error {
	return edit(db, id, func(tx *gorm.DB, r *Record) error {
		m, e := Parse([]byte(r.Manifest))
		if e != nil || m.ID != r.ID || (m.Kind() != Login && m.Kind() != Nameservers && m.Kind() != Delegation && m.Kind() != DNS) {
			return ErrSettings
		}
		// Do not advance the operational revision (OAuth pending state is bound
		// to it), toggle a switch or rewrite a credential.
		return tx.Model(r).UpdateColumn("icon_override", icon.Value()).Error
	})
}
