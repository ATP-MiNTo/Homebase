package tray

import (
	"slices"
	"testing"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
)

func app(id string, state gen.AppState) gen.App {
	name := "App " + id
	return gen.App{Id: &id, Name: &name, State: state, Folder: id}
}

func labels(items []Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it.Separator {
			out = append(out, "-")
			continue
		}
		l := it.Label
		if it.Disabled {
			l += " (off)"
		}
		out = append(out, l)
	}
	return out
}

func TestBuild(t *testing.T) {
	noName := app("bare", gen.Running)
	noName.Name = nil
	emptyName := app("blank", gen.Running)
	emptyName.Name = new(string)
	noID := app("x", gen.Running)
	noID.Id = nil

	tests := []struct {
		name     string
		apps     []gen.App
		quitting bool
		state    State
		want     []string
	}{
		{"no apps", nil, false, Idle, []string{
			"HomeBase is running (off)", "-", "Open HomeBase", "Stop all apps (off)", "-", "Quit HomeBase"}},
		{"stopped and unapproved apps do not count",
			[]gen.App{app("a", gen.Stopped), app("b", gen.NeedsApproval), app("c", gen.Stopping), app("d", gen.NotSetUp)},
			false, Idle, []string{
				"HomeBase is running (off)", "-", "Open HomeBase", "Stop all apps (off)", "-", "Quit HomeBase"}},
		{"one running", []gen.App{app("a", gen.Running)}, false, Running, []string{
			"HomeBase is running, 1 app (off)", "-", "Open App a", "-", "Open HomeBase", "Stop all apps", "-",
			"Quit HomeBase and stop 1 app"}},
		{"list order, starting counts", []gen.App{app("b", gen.Building), app("a", gen.Updating), app("c", gen.Running)},
			false, Running, []string{
				"HomeBase is running, 3 apps (off)", "-", "Open App b", "Open App a", "Open App c", "-",
				"Open HomeBase", "Stop all apps", "-", "Quit HomeBase and stop 3 apps"}},
		{"one failed", []gen.App{app("a", gen.Failed)}, false, Failed, []string{
			"HomeBase is running, 1 app failed (off)", "-", "Open HomeBase", "Stop all apps (off)", "-", "Quit HomeBase"}},
		{"two failed and one running", []gen.App{app("a", gen.Failed), app("b", gen.Failed), app("c", gen.Running)},
			false, Failed, []string{
				"HomeBase is running, 1 app, 2 apps failed (off)", "-", "Open App c", "-", "Open HomeBase",
				"Stop all apps", "-", "Quit HomeBase and stop 1 app"}},
		{"name falls back to the id", []gen.App{noName, emptyName, noID}, false, Running, []string{
			"HomeBase is running, 2 apps (off)", "-", "Open bare", "Open blank", "-", "Open HomeBase",
			"Stop all apps", "-", "Quit HomeBase and stop 2 apps"}},
		{"quitting", []gen.App{app("a", gen.Running)}, true, Running, []string{
			"HomeBase is quitting (off)", "-", "Open HomeBase (off)", "Stop all apps (off)", "-", "Quit HomeBase and stop 1 app (off)"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := Build(gen.AppList{Apps: tc.apps}, tc.quitting)
			if v.State != tc.state {
				t.Errorf("state %v, want %v", v.State, tc.state)
			}
			if got := labels(v.Items); !slices.Equal(got, tc.want) {
				t.Errorf("menu\n got %q\nwant %q", got, tc.want)
			}
			if v.Tooltip != v.Items[0].Label {
				t.Errorf("tooltip %q, status %q", v.Tooltip, v.Items[0].Label)
			}
		})
	}
}

func TestBuildItemIDs(t *testing.T) {
	v := Build(gen.AppList{Apps: []gen.App{app("a", gen.Running)}}, false)
	var ids []string
	for _, it := range v.Items {
		if !it.Separator {
			ids = append(ids, it.ID)
		}
	}
	want := []string{IDStatus, "app:a", IDOpenHome, IDStopAll, IDQuit}
	if !slices.Equal(ids, want) {
		t.Errorf("ids %v, want %v", ids, want)
	}
	if id, ok := AppID("app:a"); !ok || id != "a" {
		t.Errorf("AppID: %q %v", id, ok)
	}
	if _, ok := AppID(IDQuit); ok {
		t.Error("AppID accepted a fixed item")
	}
}

func TestViewEqual(t *testing.T) {
	a := Build(gen.AppList{Apps: []gen.App{app("a", gen.Running)}}, false)
	same := Build(gen.AppList{Apps: []gen.App{app("a", gen.Running)}}, false)
	if !a.Equal(same) {
		t.Error("equal views differ")
	}
	for name, other := range map[string]View{
		"state":   {State: Failed, Tooltip: a.Tooltip, Items: a.Items},
		"tooltip": {State: a.State, Tooltip: "x", Items: a.Items},
		"items":   Build(gen.AppList{}, false),
	} {
		if a.Equal(other) {
			t.Errorf("views differing in %s are equal", name)
		}
	}
}
