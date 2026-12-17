package tray

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
)

// State is the icon shown: nothing runs, at least one app runs or starts, or an app failed.
type State int

// Icon states.
const (
	Idle State = iota
	Running
	Failed
)

// Item ids. An app's item is AppPrefix plus its id.
const (
	IDStatus        = "status"
	IDNotifications = "notifications"
	IDOpenHome      = "open-home"
	IDStopAll       = "stop-all"
	IDQuit          = "quit"
	AppPrefix       = "app:"
)

// Item is one line of the menu.
type Item struct {
	ID        string
	Label     string
	Disabled  bool
	Separator bool
}

// View is everything the tray shows: the icon, the tooltip and the menu.
type View struct {
	State State
	// Dot is the notification dot: shown on Idle and Running when something is new, never on Failed.
	Dot     bool
	Tooltip string
	Items   []Item
}

// Equal reports whether two views render the same.
func (v View) Equal(o View) bool {
	return v.State == o.State && v.Dot == o.Dot && v.Tooltip == o.Tooltip && slices.Equal(v.Items, o.Items)
}

// Build makes the view for an app list and the number of new notifications. An app counts as
// running while it builds, updates or runs. Once HomeBase is quitting every action is disabled.
func Build(list gen.AppList, news int, quitting bool) View {
	var active []gen.App
	failed := 0
	for _, a := range list.Apps {
		switch a.State {
		case gen.Building, gen.Updating, gen.Running:
			if a.Id != nil {
				active = append(active, a)
			}
		case gen.Failed:
			failed++
		}
	}

	state := Idle
	switch {
	case failed > 0:
		state = Failed
	case len(active) > 0:
		state = Running
	}

	status := statusLine(len(active), failed)
	tooltip := status
	if quitting {
		status, tooltip, news = "HomeBase is quitting", "HomeBase is quitting", 0
	}
	if news > 0 {
		tooltip = status + ", " + count(news, "new notification")
	}

	items := []Item{{ID: IDStatus, Label: status, Disabled: true}, {Separator: true}}
	if !quitting {
		if news > 0 {
			items = append(items, Item{ID: IDNotifications, Label: fmt.Sprintf("Notifications: %d new", news)})
		}
		for _, a := range active {
			items = append(items, Item{ID: AppPrefix + *a.Id, Label: "Open " + appName(a)})
		}
		if len(active) > 0 || news > 0 {
			items = append(items, Item{Separator: true})
		}
	}
	items = append(items,
		Item{ID: IDOpenHome, Label: "Open HomeBase", Disabled: quitting},
		Item{ID: IDStopAll, Label: "Stop all apps", Disabled: quitting || len(active) == 0},
		Item{Separator: true},
		Item{ID: IDQuit, Label: quitLabel(len(active)), Disabled: quitting},
	)
	return View{State: state, Dot: news > 0 && state != Failed, Tooltip: tooltip, Items: items}
}

func statusLine(active, failed int) string {
	var parts []string
	if active > 0 {
		parts = append(parts, count(active, "app"))
	}
	if failed > 0 {
		parts = append(parts, count(failed, "app")+" failed")
	}
	return strings.Join(append([]string{"HomeBase is running"}, parts...), ", ")
}

func quitLabel(active int) string {
	if active == 0 {
		return "Quit HomeBase"
	}
	return "Quit HomeBase and stop " + count(active, "app")
}

func count(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func appName(a gen.App) string {
	if a.Name != nil && *a.Name != "" {
		return *a.Name
	}
	return *a.Id
}

// AppID returns the app id of an item id made by Build.
func AppID(itemID string) (string, bool) {
	return strings.CutPrefix(itemID, AppPrefix)
}
