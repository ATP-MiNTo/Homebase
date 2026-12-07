package proc

import "strconv"

// Holder is the process listening on a port, for messages only.
type Holder struct {
	PID  int
	Name string
}

// String is "name (pid N)", or "" when unknown.
func (h Holder) String() string {
	switch {
	case h.PID == 0:
		return ""
	case h.Name == "":
		return "pid " + strconv.Itoa(h.PID)
	}
	return h.Name + " (pid " + strconv.Itoa(h.PID) + ")"
}

// HolderText is " (held by name (pid N))" for messages, or "" when the holder is unknown.
func HolderText(port int) string {
	h, ok := PortHolder(port)
	if !ok || h.String() == "" {
		return ""
	}
	return " (held by " + h.String() + ")"
}
