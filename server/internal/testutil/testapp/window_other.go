//go:build !windows

package main

import "errors"

// startWindow is only available on Windows.
func startWindow() error { return errors.New("--window is only supported on Windows") }
