package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/api/mw"
	"github.com/ATP-MiNTo/HomeBase/server/internal/auth"
	"github.com/ATP-MiNTo/HomeBase/server/internal/github"
)

// githubError maps the errors of sign-in, listing and cloning to problems.
func githubError(err error) error {
	switch {
	case errors.Is(err, auth.ErrNotConfigured):
		return problem(http.StatusConflict, codeNotConfigured, "Set up the GitHub App in Settings first.")
	case errors.Is(err, auth.ErrNotConnected):
		return problem(http.StatusConflict, codeNotConnected, "Sign in to GitHub in Settings to list your repositories.")
	case errors.Is(err, auth.ErrNeedsReconnect), errors.Is(err, github.ErrBadCredentials):
		return problem(http.StatusConflict, codeNotConnected, "GitHub no longer accepts the sign-in. Sign in again in Settings.")
	case errors.Is(err, auth.ErrInvalidState):
		return problem(http.StatusBadRequest, codeInvalidState, "The sign-in expired or was already used. Start it again.")
	case errors.Is(err, auth.ErrExchange):
		return problem(http.StatusBadGateway, codeExchangeFailed, "GitHub did not accept the sign-in.")
	case errors.Is(err, github.ErrBusy):
		return problem(http.StatusConflict, codeBusy, err.Error())
	case errors.Is(err, github.ErrFolderExists):
		return problem(http.StatusConflict, codeFolderExists, err.Error())
	case errors.Is(err, github.ErrInvalidName):
		return problem(http.StatusBadRequest, codeCloneFailed, err.Error())
	}
	var se *github.StatusError
	if errors.As(err, &se) {
		return problem(http.StatusBadGateway, codeUpstream, se.Error())
	}
	return err
}

func (h *handlers) GetSetup(_ context.Context, _ gen.GetSetupRequestObject) (gen.GetSetupResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	out := gen.Setup{CallbackUrl: h.cfg.GitHub.CallbackURL()}
	c, err := h.cfg.GitHub.Client()
	switch {
	case err == nil:
		out.Configured, out.ClientId = true, &c.ClientID
	case !errors.Is(err, auth.ErrNotConfigured):
		return nil, err
	}
	return gen.GetSetup200JSONResponse(out), nil
}

func (h *handlers) PutSetupGitHub(_ context.Context, req gen.PutSetupGitHubRequestObject) (gen.PutSetupGitHubResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.GitHub.SetClient(auth.Client{ClientID: req.Body.ClientId, ClientSecret: req.Body.ClientSecret}); err != nil {
		return nil, githubError(err)
	}
	return gen.PutSetupGitHub204Response{}, nil
}

func (h *handlers) CompleteOAuth(ctx context.Context, req gen.CompleteOAuthRequestObject) (gen.CompleteOAuthResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	sess, ok := mw.SessionFrom(ctx)
	if !ok {
		return nil, errors.New("session missing from context")
	}
	code := ""
	if req.Body.Code != nil {
		code = *req.Body.Code
	}
	if req.Body.Error != nil && *req.Body.Error != "" {
		code = "" // GitHub refused; still spend the state
	}
	err := h.cfg.GitHub.Complete(ctx, code, req.Body.State, sess.Key)
	if err != nil {
		if errors.Is(err, auth.ErrExchange) {
			h.cfg.Log.ErrorContext(ctx, "github sign-in failed", "err", err)
		}
		return nil, githubError(err)
	}
	h.cfg.GitHub.Forget()
	return gen.CompleteOAuth204Response{}, nil
}

func (h *handlers) GetAccounts(_ context.Context, _ gen.GetAccountsRequestObject) (gen.GetAccountsResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	a, err := h.cfg.GitHub.Account()
	if err != nil {
		return nil, err
	}
	var out gen.Accounts
	out.Github.Connected = a.Connected
	if a.Login != "" {
		m := gen.AccountsGithubMethod(a.Method)
		out.Github.Login, out.Github.Method = &a.Login, &m
		if a.AvatarURL != "" {
			out.Github.AvatarUrl = &a.AvatarURL
		}
	}
	return gen.GetAccounts200JSONResponse(out), nil
}

func (h *handlers) SignOutGitHub(_ context.Context, _ gen.SignOutGitHubRequestObject) (gen.SignOutGitHubResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.GitHub.SignOut(); err != nil {
		return nil, err
	}
	h.cfg.GitHub.Forget()
	return gen.SignOutGitHub204Response{}, nil
}

func (h *handlers) PutGitHubPAT(ctx context.Context, req gen.PutGitHubPATRequestObject) (gen.PutGitHubPATResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	err := h.cfg.GitHub.SetPAT(ctx, req.Body.Token)
	switch {
	case errors.Is(err, github.ErrBadCredentials):
		return nil, problem(http.StatusBadRequest, codeInvalidToken, "GitHub does not accept this token.")
	case errors.Is(err, auth.ErrInsufficientScope):
		return nil, problem(http.StatusBadRequest, codeInvalidToken, "A classic token needs the repo scope.")
	case err != nil:
		return nil, githubError(err)
	}
	h.cfg.GitHub.Forget()
	return gen.PutGitHubPAT204Response{}, nil
}

func (h *handlers) ListRepos(ctx context.Context, req gen.ListReposRequestObject) (gen.ListReposResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	q := ""
	if req.Params.Q != nil {
		q = *req.Params.Q
	}
	repos, err := h.cfg.GitHub.Repos(ctx, q, req.Params.Refresh != nil && *req.Params.Refresh)
	if err != nil {
		return nil, githubError(err)
	}
	out := gen.RepoList{Repos: make([]gen.Repo, len(repos))}
	for i, r := range repos {
		out.Repos[i] = gen.Repo{Owner: r.Owner, Name: r.Name, Private: r.Private}
		if r.Description != "" {
			out.Repos[i].Description = &repos[i].Description
		}
	}
	return gen.ListRepos200JSONResponse(out), nil
}

func (h *handlers) CloneRepo(_ context.Context, req gen.CloneRepoRequestObject) (gen.CloneRepoResponseObject, error) {
	if h.cfg.GitHub == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.GitHub.Clone(req.Body.Owner, req.Body.Repo); err != nil {
		return nil, githubError(err)
	}
	return gen.CloneRepo202Response{}, nil
}
