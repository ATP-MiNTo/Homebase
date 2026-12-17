//go:build !notray && (cgo || !darwin)

package tray

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

func TestEmbeddedIcons(t *testing.T) {
	for state := range states {
		for _, dot := range []bool{false, true} {
			name := iconName(state, dot)
			for _, f := range []string{name + ".png", name + "_template.png"} {
				img, err := png.Decode(bytes.NewReader(icon(f)))
				if err != nil || img.Bounds().Dx() != 44 {
					t.Errorf("state %d: %s is not a 44 px PNG: %v", state, f, err)
				}
			}
			ico := icon(name + ".ico")
			if len(ico) < 22 || !bytes.Equal(ico[:4], []byte{0, 0, 1, 0}) || binary.LittleEndian.Uint16(ico[4:6]) != 4 {
				t.Errorf("state %d: %s.ico is not an ICO of four sizes", state, name)
			}
		}
	}
	if len(states) != 3 || icon("missing.png") != nil {
		t.Error("icon names")
	}
}

func TestIconName(t *testing.T) {
	for _, tc := range []struct {
		s    State
		dot  bool
		want string
	}{
		{Idle, false, "idle"}, {Idle, true, "idle_dot"}, {Running, false, "running"},
		{Running, true, "running_dot"}, {Failed, false, "failed"}, {Failed, true, "failed"},
	} {
		if got := iconName(tc.s, tc.dot); got != tc.want {
			t.Errorf("iconName(%d, %v) = %s, want %s", tc.s, tc.dot, got, tc.want)
		}
	}
}
