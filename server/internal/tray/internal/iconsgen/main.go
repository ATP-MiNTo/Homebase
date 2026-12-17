// Command iconsgen writes the tray icons: idle, running and failed, as colour PNGs, macOS template
// PNGs (black with alpha) and ICOs for Windows. Run it with `go generate ./internal/tray`.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const (
	pngSize = 44 // 22 points at 2x, the size of a macOS menu bar icon
	sub     = 4  // samples per axis for anti-aliasing
)

type state struct {
	name string
	fill color.NRGBA
	ring bool // outline only
	mark bool // exclamation mark cut into the disc
}

var states = []state{
	{name: "idle", fill: color.NRGBA{R: 110, G: 118, B: 128, A: 255}, ring: true},
	{name: "running", fill: color.NRGBA{R: 34, G: 160, B: 90, A: 255}},
	{name: "failed", fill: color.NRGBA{R: 210, G: 50, B: 50, A: 255}, mark: true},
}

const (
	none = iota
	base
	mark
)

// classify says what the point (x, y) of the unit square belongs to.
func classify(s state, x, y float64) int {
	d := math.Hypot(x-0.5, y-0.5)
	if d > 0.42 {
		return none
	}
	if s.ring {
		if d < 0.28 {
			return none
		}
		return base
	}
	if s.mark {
		if x >= 0.45 && x <= 0.55 && y >= 0.22 && y <= 0.60 {
			return mark
		}
		if math.Hypot(x-0.5, y-0.71) <= 0.065 {
			return mark
		}
	}
	return base
}

// render draws one icon. In a template the mark is transparent and the colour is black.
func render(s state, size int, template bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	n := float64(size * sub)
	for py := range size {
		for px := range size {
			var counts [3]int
			for sy := range sub {
				for sx := range sub {
					x := (float64(px*sub+sx) + 0.5) / n
					y := (float64(py*sub+sy) + 0.5) / n
					counts[classify(s, x, y)]++
				}
			}
			total := float64(sub * sub)
			baseW, markW := float64(counts[base])/total, float64(counts[mark])/total
			if template {
				img.SetNRGBA(px, py, color.NRGBA{A: uint8(math.Round(baseW * 255))})
				continue
			}
			alpha := baseW + markW
			if alpha == 0 {
				continue
			}
			ch := func(b, m float64) uint8 { return uint8(math.Round((b*baseW + m*markW) / alpha)) }
			img.SetNRGBA(px, py, color.NRGBA{
				R: ch(float64(s.fill.R), 255), G: ch(float64(s.fill.G), 255), B: ch(float64(s.fill.B), 255),
				A: uint8(math.Round(alpha * 255)),
			})
		}
	}
	return img
}

func encodePNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// encodeICO packs PNG images of the given sizes into one ICO file.
func encodeICO(pngs map[int][]byte, sizes []int) []byte {
	var b bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&b, le, [3]uint16{0, 1, uint16(len(sizes))}) //nolint:gosec // two sizes
	offset := 6 + 16*len(sizes)
	for _, s := range sizes {
		data := pngs[s]
		b.Write([]byte{byte(s), byte(s), 0, 0}) //nolint:gosec // sizes are 16 and 32
		_ = binary.Write(&b, le, [2]uint16{1, 32})
		_ = binary.Write(&b, le, [2]uint32{uint32(len(data)), uint32(offset)}) //nolint:gosec // a few hundred bytes
		offset += len(data)
	}
	for _, s := range sizes {
		b.Write(pngs[s])
	}
	return b.Bytes()
}

func generate(out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil { //nolint:gosec // committed assets, world-readable
		return err
	}
	write := func(name string, data []byte) error {
		return os.WriteFile(filepath.Join(out, name), data, 0o644) //nolint:gosec // committed assets, world-readable
	}
	icoSizes := []int{16, 32}
	for _, s := range states {
		colour, err := encodePNG(render(s, pngSize, false))
		if err != nil {
			return err
		}
		tmpl, err := encodePNG(render(s, pngSize, true))
		if err != nil {
			return err
		}
		pngs := map[int][]byte{}
		for _, sz := range icoSizes {
			if pngs[sz], err = encodePNG(render(s, sz, false)); err != nil {
				return err
			}
		}
		for name, data := range map[string][]byte{
			s.name + ".png":          colour,
			s.name + "_template.png": tmpl,
			s.name + ".ico":          encodeICO(pngs, icoSizes),
		} {
			if err := write(name, data); err != nil {
				return err
			}
		}
	}
	return nil
}

func main() {
	out := flag.String("out", "icons", "directory to write the icons to")
	flag.Parse()
	if err := generate(*out); err != nil {
		fmt.Fprintln(os.Stderr, "iconsgen:", err)
		os.Exit(1)
	}
}
