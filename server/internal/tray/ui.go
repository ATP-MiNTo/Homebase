package tray

// UI is what the controller needs from a tray. The adapter for fyne.io/systray implements it; a
// different tray library needs only another implementation.
type UI interface {
	// SetIcon shows the icon of a state, with the notification dot when dot is true.
	SetIcon(state State, dot bool)
	SetTooltip(string)
	// SetMenu replaces the whole menu.
	SetMenu([]Item)
	// SetOnClick sets the function called with the id of the clicked item. It may run on any
	// goroutine and must not block.
	SetOnClick(func(id string))
}

// Host owns the tray's event loop. Run blocks until Quit is called or the tray ends, calls ready
// once the tray is shown and onExit once it has gone.
type Host interface {
	Run(ready func(UI), onExit func())
	Quit()
}
