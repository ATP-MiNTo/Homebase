//go:build darwin

package autostart

import "os"

func systemBackend() backend {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return newPlistBackend(home)
}
