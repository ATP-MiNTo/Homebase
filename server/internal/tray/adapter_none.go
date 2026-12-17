//go:build notray || (darwin && !cgo)

package tray

// Available is false in this build: it has no tray, either because of the notray tag or because
// macOS needs cgo for the menu bar.
const Available = false

// NewHost returns nil: there is no tray to run.
func NewHost() Host { return nil }
