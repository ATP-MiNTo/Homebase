// Package tray shows HomeBase in the system tray (Windows and Linux) or the menu bar (macOS).
//
// The menu is built by a pure model (Build) from the app list, rendered through the small UI
// interface, and driven by a Controller that follows the events hub. Only the adapter files touch
// the tray library, so it can be swapped for another one later.
package tray

//go:generate go run ./internal/iconsgen -out icons
