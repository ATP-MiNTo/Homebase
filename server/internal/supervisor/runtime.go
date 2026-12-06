package supervisor

import "github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"

// viewRuntime adds the run state of an app to its view. Running apps arrive with the supervisor.
func (m *Manager) viewRuntime(_ *app, _ *gen.App) {}
