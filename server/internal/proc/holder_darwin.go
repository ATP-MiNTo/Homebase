package proc

import (
	"os/exec"
	"strconv"
	"strings"
)

// PortHolder asks lsof for the process listening on TCP port. Best effort.
func PortHolder(port int) (Holder, bool) {
	out, err := exec.Command("lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fpc").Output() //nolint:gosec // fixed program, numeric port
	if err != nil {
		return Holder{}, false
	}
	return parseLsof(string(out))
}

func parseLsof(out string) (Holder, bool) {
	var h Holder
	for line := range strings.SplitSeq(out, "\n") {
		switch {
		case strings.HasPrefix(line, "p") && h.PID == 0:
			h.PID, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "c") && h.Name == "":
			h.Name = line[1:]
		}
	}
	return h, h.PID != 0
}
