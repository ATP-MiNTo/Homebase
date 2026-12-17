//go:build windows

package autostart

func systemBackend() backend { return newRegistryBackend(runKeyPath) }
