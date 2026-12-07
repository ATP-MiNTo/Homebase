//go:build !windows && !linux && !darwin

package proc

import "errors"

// StartTime is not available on this OS; leftover apps are then never recognised (and never killed).
func StartTime(int) (int64, error) { return 0, errors.New("process start time not supported") }
