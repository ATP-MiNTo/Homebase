// Package autostart registers HomeBase as a login item: a LaunchAgent on macOS, an XDG autostart
// entry on Linux and a Run key value on Windows. It is the only package that writes login items.
// The login item is the only record: nothing is stored in the database, so what HomeBase reports
// is what the system will run.
package autostart

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrUnsupported is returned when this system has no login item support.
var ErrUnsupported = errors.New("start at login is not supported on this system")

// Item is the command a login runs.
type Item struct {
	// Program is the absolute path of the HomeBase binary.
	Program string
	Args    []string
	// Path is the PATH the login item runs with. Only the macOS LaunchAgent uses it, because
	// launchd starts agents with a minimal PATH; a Linux session and a Windows Run value inherit
	// the user's own. Empty means the item sets none.
	Path string
}

// Validate refuses what no login item format can carry: a relative program, an empty argument
// list entry is fine, control characters are not.
func (i Item) Validate() error {
	if !filepath.IsAbs(i.Program) {
		return fmt.Errorf("program %q is not an absolute path", i.Program)
	}
	for _, s := range append([]string{i.Program, i.Path}, i.Args...) {
		if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return errors.New("the command contains a control character")
		}
	}
	return nil
}

// Status is the state of the login item.
type Status struct {
	// Supported is false on a system with no login item support.
	Supported bool
	// Enabled is true when a login item exists.
	Enabled bool
	// Current is true when the login item is the one this process would write, so it still runs
	// this binary with these options.
	Current bool
}

// backend stores one login item.
type backend interface {
	render(Item) string
	// read returns the stored item, and false when there is none.
	read() (string, bool, error)
	write(string) error
	remove() error
}

// Manager reads and writes the login item for one Item.
type Manager struct {
	item Item
	b    backend
}

// New returns a manager for this system's login item. Its Status says Supported false when the
// system has none.
func New(item Item) *Manager {
	return &Manager{item: item, b: systemBackend()}
}

func newManager(item Item, b backend) *Manager { return &Manager{item: item, b: b} }

// Supported reports whether this system has login items.
func (m *Manager) Supported() bool { return m.b != nil }

// Status reads the login item once.
func (m *Manager) Status() (Status, error) {
	if m.b == nil {
		return Status{}, nil
	}
	got, ok, err := m.b.read()
	if err != nil {
		return Status{}, err
	}
	return Status{Supported: true, Enabled: ok, Current: ok && got == m.b.render(m.item)}, nil
}

// Enable writes the login item, replacing an older one.
func (m *Manager) Enable() error {
	if m.b == nil {
		return ErrUnsupported
	}
	if err := m.item.Validate(); err != nil {
		return err
	}
	return m.b.write(m.b.render(m.item))
}

// Disable removes the login item. Removing one that does not exist is not an error.
func (m *Manager) Disable() error {
	if m.b == nil {
		return ErrUnsupported
	}
	return m.b.remove()
}
