package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/api/mw"
)

func (h *handlers) CreateSession(ctx context.Context, req gen.CreateSessionRequestObject) (gen.CreateSessionResponseObject, error) {
	if req.Body == nil || !h.cfg.Launcher.Consume(req.Body.LaunchToken) {
		mw.ChargeLaunchFailure(ctx)
		return nil, problem(http.StatusUnauthorized, codeInvalidLaunch, "open HomeBase from its start script again")
	}
	s, err := h.cfg.Sessions.Create(ctx)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return gen.CreateSession204Response{
		Headers: gen.CreateSession204ResponseHeaders{SetCookie: s.Cookie().String()},
	}, nil
}

func (h *handlers) GetSession(ctx context.Context, _ gen.GetSessionRequestObject) (gen.GetSessionResponseObject, error) {
	s, ok := mw.SessionFrom(ctx)
	if !ok {
		return nil, errors.New("session missing from context")
	}
	return gen.GetSession200JSONResponse{Csrf: s.CSRF, Version: h.cfg.Version}, nil
}

func (h *handlers) RevokeAllSessions(ctx context.Context, _ gen.RevokeAllSessionsRequestObject) (gen.RevokeAllSessionsResponseObject, error) {
	if err := h.cfg.Sessions.RevokeAll(ctx); err != nil {
		return nil, err
	}
	return gen.RevokeAllSessions204Response{}, nil
}

func (h *handlers) Quit(_ context.Context, _ gen.QuitRequestObject) (gen.QuitResponseObject, error) {
	if h.cfg.Quit == nil {
		return nil, notImplemented()
	}
	// The response goes out first; Quit stops the apps and then the server.
	go h.cfg.Quit()
	return gen.Quit202Response{}, nil
}
