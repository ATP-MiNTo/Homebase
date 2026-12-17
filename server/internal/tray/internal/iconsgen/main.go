// Command iconsgen writes the tray icons: idle, running and failed, and the idle and running ones
// with a notification dot, as colour PNGs, macOS template PNGs (black with alpha) and ICOs for
// Windows. Run it with `go generate ./internal/tray`.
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
	sub     = 8  // samples per axis for anti-aliasing
)

// The icon is an "H tile" in the unit square. Shapes are signed distance functions: negative inside.
type design struct {
	name string
	fill color.NRGBA
	// shape returns the base and the cut-out distances at (x, y); cut is +Inf when there is none.
	shape func(x, y float64) (base, cut float64)
	dot   bool // a notification dot in the top right corner
}

var (
	grey    = color.NRGBA{R: 118, G: 126, B: 137, A: 255}
	green   = color.NRGBA{R: 30, G: 158, B: 88, A: 255}
	red     = color.NRGBA{R: 214, G: 48, B: 48, A: 255}
	dotFill = color.NRGBA{R: 232, G: 40, B: 40, A: 255}
)

// designs are the five icons. A failed app hides the dot, so there is no failed_dot.
var designs = []design{
	{name: "idle", fill: grey, shape: idle},
	{name: "idle_dot", fill: grey, shape: idle, dot: true},
	{name: "running", fill: green, shape: filled},
	{name: "running_dot", fill: green, shape: filled, dot: true},
	{name: "failed", fill: red, shape: failed},
}

// The dot sits in a gap that is cut out of the tile.
const (
	dotX, dotY = 0.80, 0.20
	dotR, gapR = 0.20, 0.29
)

func circle(x, y, cx, cy, r float64) float64 { return math.Hypot(x-cx, y-cy) - r }

func rrect(x, y, x0, y0, x1, y1, r float64) float64 {
	cx, cy := (x0+x1)/2, (y0+y1)/2
	hx, hy := (x1-x0)/2-r, (y1-y0)/2-r
	qx, qy := math.Abs(x-cx)-hx, math.Abs(y-cy)-hy
	return math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - r
}

func seg(x, y, ax, ay, bx, by, r float64) float64 {
	px, py := x-ax, y-ay
	dx, dy := bx-ax, by-ay
	h := min(max((px*dx+py*dy)/(dx*dx+dy*dy), 0), 1)
	return math.Hypot(px-h*dx, py-h*dy) - r
}

// ring is the outline of width w inside a shape.
func ring(d, w float64) float64 { return max(d, -d-w) }

// bang is an exclamation mark centred at cx, spanning h: a rounded bar and a dot.
func bang(x, y, cx, cy, h, w float64) float64 {
	top, dr := cy-h/2, w*0.62
	return min(rrect(x, y, cx-w/2, top, cx+w/2, top+h*0.62, w*0.3), circle(x, y, cx, top+h-dr, dr))
}

func tile(x, y float64) float64 { return rrect(x, y, 0.06, 0.06, 0.94, 0.94, 0.20) }

func letterH(x, y float64) float64 {
	return min(seg(x, y, 0.33, 0.28, 0.33, 0.72, 0.065), seg(x, y, 0.67, 0.28, 0.67, 0.72, 0.065),
		seg(x, y, 0.33, 0.5, 0.67, 0.5, 0.065))
}

// idle is the outline of the tile with the H drawn in the base colour.
func idle(x, y float64) (float64, float64) {
	return min(ring(tile(x, y), 0.11), letterH(x, y)), math.Inf(1)
}

// filled is the tile with the H cut out.
func filled(x, y float64) (float64, float64) { return tile(x, y), letterH(x, y) }

// failed is the tile with an exclamation mark cut out.
func failed(x, y float64) (float64, float64) { return tile(x, y), bang(x, y, 0.5, 0.5, 0.56, 0.13) }

// render draws one icon. In a template the cut-out is transparent and the colour is black.
func render(d design, size int, template bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	n := float64(size * sub)
	total := float64(sub * sub)
	for py := range size {
		for px := range size {
			var inBase, inCut, inDot int
			for sy := range sub {
				y := (float64(py*sub+sy) + 0.5) / n
				for sx := range sub {
					x := (float64(px*sub+sx) + 0.5) / n
					base, cut := d.shape(x, y)
					if d.dot {
						gap := -circle(x, y, dotX, dotY, gapR)
						base, cut = max(base, gap), max(cut, gap)
						if circle(x, y, dotX, dotY, dotR) <= 0 {
							inDot++
						}
					}
					if base <= 0 {
						inBase++
					}
					if max(cut, base) <= 0 {
						inCut++
					}
				}
			}
			b, c, dt := float64(inBase)/total, float64(inCut)/total, float64(inDot)/total
			if template {
				img.SetNRGBA(px, py, color.NRGBA{A: round(clamp(b-c+dt) * 255)})
				continue
			}
			alpha := clamp(b + dt)
			if alpha == 0 {
				continue
			}
			bw := clamp(b - c)
			ch := func(base, dot uint8) uint8 {
				return round((bw*float64(base) + c*255 + dt*float64(dot)) / alpha)
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: ch(d.fill.R, dotFill.R), G: ch(d.fill.G, dotFill.G), B: ch(d.fill.B, dotFill.B),
				A: round(alpha * 255),
			})
		}
	}
	return img
}

func clamp(v float64) float64 { return min(max(v, 0), 1) }

func round(v float64) uint8 { return uint8(math.RoundToEven(min(max(v, 0), 255))) }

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
	_ = binary.Write(&b, le, [3]uint16{0, 1, uint16(len(sizes))}) //nolint:gosec // four sizes
	offset := 6 + 16*len(sizes)
	for _, s := range sizes {
		data := pngs[s]
		b.Write([]byte{byte(s), byte(s), 0, 0}) //nolint:gosec // sizes are 16 to 32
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
	icoSizes := []int{16, 20, 24, 32}
	for _, s := range designs {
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
