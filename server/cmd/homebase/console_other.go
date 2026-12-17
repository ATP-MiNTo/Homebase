//go:build !windows

package main

// detachConsole does nothing off Windows.
func detachConsole() {}
