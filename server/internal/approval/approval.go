// Package approval computes the fingerprint the owner approves before an app may run. It is pure.
package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// Notifications is the notifications block of homebase.json: the message types an app takes, its
// webhook path and who may notify it.
type Notifications struct {
	Accepts []string `json:"accepts"`
	Webhook string   `json:"webhook"`
	From    []string `json:"from"`
}

// Input is what an approval covers: the app's id, the absolute cleaned path of its folder, its
// origin, the start command for this OS, its direct port (0 when proxied) and, when it receives
// messages from other apps, who may send them. A change to any of them needs a new approval, so a
// different folder with the same id and command is not approved. Desktop is the unexpanded path
// of the installed desktop build for this OS (for example %LOCALAPPDATA%\A\a.exe or /opt/A/a), so
// the program HomeBase would run is what the owner approved. DesktopUpdate is set only when the app
// has a desktop path for this OS and opts in to installing its own updates through HomeBase, so the
// owner approves that power too. Desktop, DesktopUpdate and Notifications are last and
// omitted when empty, so an app without them keeps the fingerprint it had before the fields existed.
// The health and open paths are not part of it: they only choose a path on the app's own port.
type Input struct {
	ID            string         `json:"id"`
	Folder        string         `json:"folder"`
	Origin        string         `json:"origin"`
	Command       []string       `json:"command"`
	Port          int            `json:"port"`
	Desktop       string         `json:"desktop,omitempty"`
	DesktopUpdate bool           `json:"desktop_update,omitempty"`
	Notifications *Notifications `json:"notifications,omitempty"`
}

// Fingerprint is the hex SHA-256 of the canonical JSON of in. Struct field order fixes the key
// order, and encoding/json escapes the same input the same way every time.
func Fingerprint(in Input) string {
	if in.Command == nil {
		in.Command = []string{}
	}
	b, _ := json.Marshal(in) //nolint:errchkjson // a struct of strings and ints always encodes
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Approved reports whether the stored fingerprint covers the current one.
func Approved(stored, current string) bool {
	return stored != "" && stored == current
}
