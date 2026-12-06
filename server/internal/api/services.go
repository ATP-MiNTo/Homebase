package api

import (
	"context"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
)

// Apps is the app list and lifecycle (registry and supervisor). Errors are the sentinels of
// package supervisor.
type Apps interface {
	List() gen.AppList
	Version() int64
	Approve(ctx context.Context, id, fingerprint string) error
	ForgetApproval(ctx context.Context, id string) error
	Reveal(ctx context.Context, id string) error
	Start(ctx context.Context, id string) error
	StartLastGood(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	Logs(ctx context.Context, id string) ([]string, error)
	ClearLogs(ctx context.Context, id string) error
	Runs(ctx context.Context, id string) ([]gen.Run, error)
	Tools(ctx context.Context) []gen.Tool
	Orphans() []gen.Orphan
	StopOrphans(ctx context.Context) error
}

// SettingsService reads and changes the settings. Invalid values are settings.InvalidError.
type SettingsService interface {
	Get(ctx context.Context) (gen.Settings, error)
	Put(ctx context.Context, in gen.Settings) (gen.Settings, error)
}

// GitHubService is GitHub sign-in, the repository list and cloning.
type GitHubService interface{}
