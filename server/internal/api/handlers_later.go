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

func (h *handlers) StartLastGood(_ context.Context, _ gen.StartLastGoodRequestObject) (gen.StartLastGoodResponseObject, error) {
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

func (h *handlers) GetSetup(_ context.Context, _ gen.GetSetupRequestObject) (gen.GetSetupResponseObject, error) {
	return nil, notImplemented()
}

func (h *handlers) PutSetupGitHub(_ context.Context, _ gen.PutSetupGitHubRequestObject) (gen.PutSetupGitHubResponseObject, error) {
	return nil, notImplemented()
}
