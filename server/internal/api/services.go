package api

import (
	"context"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/autostart"
	"github.com/ATP-MiNTo/HomeBase/server/internal/github"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
	"github.com/ATP-MiNTo/HomeBase/server/internal/supervisor"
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

// NoticeService is the tracker of new notifications (package notices). Package api answers 400
// invalid_setting for a settings.InvalidError from SetWindow.
type NoticeService interface {
	Window() int
	SetWindow(ctx context.Context, minutes int) error
	MarkSeen(ctx context.Context, at time.Time) error
}

// LoginItemService is the start-at-login item (package autostart). Enable and Disable return
// autostart.ErrUnsupported on a system without login items.
type LoginItemService interface {
	Status() (autostart.Status, error)
	Enable() error
	Disable() error
}

// GitHubService is GitHub sign-in (package auth), the repository list and cloning (package
// github).
type GitHubService interface {
	Client() (auth.Client, error)
	SetClient(c auth.Client) error
	CallbackURL() string
	Start(ctx context.Context, sessionKey string) (string, error)
	Complete(ctx context.Context, code, state, sessionKey string) error
	SetPAT(ctx context.Context, token string) error
	Account() (auth.Account, error)
	SignOut() error
	Repos(ctx context.Context, q string, refresh bool) ([]github.Repo, error)
	// Forget drops the cached repository list after the account changed.
	Forget()
	Clone(owner, repo string) error
}

// NotificationLog is the delivery log of the messages between apps, newest first.
type NotificationLog interface {
	ListNotifications(ctx context.Context, limit int) ([]store.Notification, error)
}

// OpenService sends the owner to an app, signed in when the app has its own sign-in link
// (docs/features/open-sign-in.md). Route is the supervisor's, from memory; OpenPath is the hub's
// call to the app's open path.
type OpenService interface {
	Route(id string) supervisor.Route
	// OpenPath returns the sign-in path the app answers. It is a secret: it is used for the
	// redirect and nothing else. It logs its own failures.
	OpenPath(ctx context.Context, id string) (string, error)
}
