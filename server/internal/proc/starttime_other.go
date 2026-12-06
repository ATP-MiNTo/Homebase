//go:build !windows && !linux && !darwin

package proc

import "errors"

// StartTime is not available on this OS; orphan detection then trusts the pid alone.
func StartTime(int) (int64, error) { return 0, errors.New("process start time not supported") }
