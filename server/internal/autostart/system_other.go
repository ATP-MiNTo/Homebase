//go:build !darwin && !linux && !windows

package autostart

func systemBackend() backend { return nil }
