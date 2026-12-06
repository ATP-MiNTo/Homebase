package proc

// Alive reports whether pid runs and is the same process that started at startTime. A zero
// startTime (never recorded) is never ours: a reused pid must not be taken for an app, or stopped.
func Alive(pid int, startTime int64) bool {
	if pid <= 0 || startTime == 0 {
		return false
	}
	got, err := StartTime(pid)
	if err != nil {
		return false
	}
	return got == startTime
}
