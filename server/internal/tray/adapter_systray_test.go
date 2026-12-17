//go:build !notray && (cgo || !darwin)

package tray

import (
	"bytes"
	"image/png"
	"testing"
)

func TestEmbeddedIcons(t *testing.T) {
	for state, name := range states {
		for _, f := range []string{name + ".png", name + "_template.png"} {
			img, err := png.Decode(bytes.NewReader(icon(f)))
			if err != nil || img.Bounds().Dx() != 44 {
				t.Errorf("state %d: %s is not a 44 px PNG: %v", state, f, err)
			}
		}
		ico := icon(name + ".ico")
		if len(ico) < 22 || !bytes.Equal(ico[:4], []byte{0, 0, 1, 0}) {
			t.Errorf("state %d: %s.ico is not an ICO", state, name)
		}
	}
	if len(states) != 3 || icon("missing.png") != nil {
		t.Error("icon names")
	}
}
