package proc

// Alive reports whether pid runs and is the same process that started at startTime. A zero
// startTime matches any process with that pid.
func Alive(pid int, startTime int64) bool {
	if pid <= 0 {
		return false
	}
	got, err := StartTime(pid)
	if err != nil {
		return false
	}
	return startTime == 0 || got == startTime
}
