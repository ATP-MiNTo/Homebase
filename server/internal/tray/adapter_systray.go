//go:build !notray && (cgo || !darwin)

package tray

import (
	"embed"
	"log/slog"
	"runtime"
	"sync"

	"fyne.io/systray"
)

// Available is true when this build can show a tray. macOS needs cgo for the menu bar; without it,
// and with the notray tag, NewHost returns nil.
const Available = true

//go:embed icons/*.png icons/*.ico
var iconFiles embed.FS

// NewHost returns the host for fyne.io/systray. Run must be called on the main goroutine, with the
// main OS thread locked, because the macOS menu bar needs it.
func NewHost() Host { return &systrayHost{} }

type systrayHost struct{}

func (*systrayHost) Run(ready func(UI), onExit func()) {
	// The library's Linux shutdown closes a D-Bus connection that is nil when the session bus was
	// never reachable. The tray is optional, so that must not take HomeBase down.
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("tray ended with an error", "err", r)
		}
	}()
	systray.Run(func() { ready(newSystrayUI()) }, onExit)
}

func (*systrayHost) Quit() {
	defer func() { _ = recover() }()
	systray.Quit()
}

var states = map[State]string{Idle: "idle", Running: "running", Failed: "failed"}

type systrayUI struct {
	mu      sync.Mutex
	onClick func(id string)
}

func newSystrayUI() *systrayUI { return &systrayUI{} }

func icon(name string) []byte {
	b, err := iconFiles.ReadFile("icons/" + name)
	if err != nil {
		return nil
	}
	return b
}

// iconName is the file stem of an icon. Failed has no dot variant: red hides the dot.
func iconName(s State, dot bool) string {
	if dot && s != Failed {
		return states[s] + "_dot"
	}
	return states[s]
}

func (*systrayUI) SetIcon(s State, dot bool) {
	name := iconName(s, dot)
	switch runtime.GOOS {
	case "windows":
		systray.SetIcon(icon(name + ".ico"))
	case "darwin":
		systray.SetTemplateIcon(icon(name+"_template.png"), icon(name+".png"))
	default:
		systray.SetIcon(icon(name + ".png"))
	}
}

func (*systrayUI) SetTooltip(t string) {
	systray.SetTooltip(t)
	if runtime.GOOS == "darwin" {
		return
	}
	systray.SetTitle("HomeBase")
}

func (u *systrayUI) SetOnClick(f func(id string)) {
	u.mu.Lock()
	u.onClick = f
	u.mu.Unlock()
}

// SetMenu rebuilds the menu. Removing an item closes its click channel, which ends its goroutine.
func (u *systrayUI) SetMenu(items []Item) {
	systray.ResetMenu()
	for _, it := range items {
		if it.Separator {
			systray.AddSeparator()
			continue
		}
		mi := systray.AddMenuItem(it.Label, "")
		if it.Disabled {
			mi.Disable()
		}
		go func(id string, clicked <-chan struct{}) {
			for range clicked {
				u.mu.Lock()
				f := u.onClick
				u.mu.Unlock()
				if f != nil {
					f(id)
				}
			}
		}(it.ID, mi.ClickedCh)
	}
}
