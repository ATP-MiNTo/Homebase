package main

import "testing"

func TestHideConsole(t *testing.T) {
	for n, want := range map[uint32]bool{0: false, 1: true, 2: false, 3: false} {
		if got := hideConsole(n); got != want {
			t.Errorf("hideConsole(%d) = %v, want %v", n, got, want)
		}
	}
}
