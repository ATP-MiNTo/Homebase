package api

import (
	"context"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
)

// The endpoints below belong to later milestones and answer 501 until they are built.

func (h *handlers) GetAccounts(_ context.Context, _ gen.GetAccountsRequestObject) (gen.GetAccountsResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) SignOutGitHub(_ context.Context, _ gen.SignOutGitHubRequestObject) (gen.SignOutGitHubResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) ListApps(_ context.Context, _ gen.ListAppsRequestObject) (gen.ListAppsResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) ForgetApproval(_ context.Context, _ gen.ForgetApprovalRequestObject) (gen.ForgetApprovalResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) ApproveApp(_ context.Context, _ gen.ApproveAppRequestObject) (gen.ApproveAppResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) ClearLogs(_ context.Context, _ gen.ClearLogsRequestObject) (gen.ClearLogsResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) GetLogs(_ context.Context, _ gen.GetLogsRequestObject) (gen.GetLogsResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) RestartApp(_ context.Context, _ gen.RestartAppRequestObject) (gen.RestartAppResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) RevealApp(_ context.Context, _ gen.RevealAppRequestObject) (gen.RevealAppResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) ListRuns(_ context.Context, _ gen.ListRunsRequestObject) (gen.ListRunsResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) StartApp(_ context.Context, _ gen.StartAppRequestObject) (gen.StartAppResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) StartLastGood(_ context.Context, _ gen.StartLastGoodRequestObject) (gen.StartLastGoodResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) StopApp(_ context.Context, _ gen.StopAppRequestObject) (gen.StopAppResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) CloneRepo(_ context.Context, _ gen.CloneRepoRequestObject) (gen.CloneRepoResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) PutGitHubPAT(_ context.Context, _ gen.PutGitHubPATRequestObject) (gen.PutGitHubPATResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) ListRepos(_ context.Context, _ gen.ListReposRequestObject) (gen.ListReposResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) CompleteOAuth(_ context.Context, _ gen.CompleteOAuthRequestObject) (gen.CompleteOAuthResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) ListOrphans(_ context.Context, _ gen.ListOrphansRequestObject) (gen.ListOrphansResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) StopOrphans(_ context.Context, _ gen.StopOrphansRequestObject) (gen.StopOrphansResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) GetSettings(_ context.Context, _ gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) PutSettings(_ context.Context, _ gen.PutSettingsRequestObject) (gen.PutSettingsResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) GetSetup(_ context.Context, _ gen.GetSetupRequestObject) (gen.GetSetupResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) PutSetupGitHub(_ context.Context, _ gen.PutSetupGitHubRequestObject) (gen.PutSetupGitHubResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) GetTools(_ context.Context, _ gen.GetToolsRequestObject) (gen.GetToolsResponseObject, error) {
	return nil, notImplemented()
}
