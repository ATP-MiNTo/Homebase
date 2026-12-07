package api

import (
	"context"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
)

func (h *handlers) StartApp(ctx context.Context, req gen.StartAppRequestObject) (gen.StartAppResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.Start(ctx, req.Id); err != nil {
		return nil, appError(err)
	}
	return gen.StartApp202Response{}, nil
}

func (h *handlers) StartLastGood(ctx context.Context, req gen.StartLastGoodRequestObject) (gen.StartLastGoodResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.StartLastGood(ctx, req.Id); err != nil {
		return nil, appError(err)
	}
	return gen.StartLastGood202Response{}, nil
}

func (h *handlers) StopApp(ctx context.Context, req gen.StopAppRequestObject) (gen.StopAppResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.Stop(ctx, req.Id); err != nil {
		return nil, appError(err)
	}
	return gen.StopApp202Response{}, nil
}

func (h *handlers) RestartApp(ctx context.Context, req gen.RestartAppRequestObject) (gen.RestartAppResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.Restart(ctx, req.Id); err != nil {
		return nil, appError(err)
	}
	return gen.RestartApp202Response{}, nil
}

func (h *handlers) GetLogs(ctx context.Context, req gen.GetLogsRequestObject) (gen.GetLogsResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	lines, err := h.cfg.Apps.Logs(ctx, req.Id)
	if err != nil {
		return nil, appError(err)
	}
	return gen.GetLogs200JSONResponse{Lines: lines}, nil
}

func (h *handlers) ClearLogs(ctx context.Context, req gen.ClearLogsRequestObject) (gen.ClearLogsResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.ClearLogs(ctx, req.Id); err != nil {
		return nil, appError(err)
	}
	return gen.ClearLogs204Response{}, nil
}

func (h *handlers) ListRuns(ctx context.Context, req gen.ListRunsRequestObject) (gen.ListRunsResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	runs, err := h.cfg.Apps.Runs(ctx, req.Id)
	if err != nil {
		return nil, appError(err)
	}
	return gen.ListRuns200JSONResponse{Runs: runs}, nil
}

func (h *handlers) GetTools(ctx context.Context, _ gen.GetToolsRequestObject) (gen.GetToolsResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	return gen.GetTools200JSONResponse{Tools: h.cfg.Apps.Tools(ctx)}, nil
}

func (h *handlers) ListOrphans(_ context.Context, _ gen.ListOrphansRequestObject) (gen.ListOrphansResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	return gen.ListOrphans200JSONResponse{Orphans: h.cfg.Apps.Orphans()}, nil
}

func (h *handlers) StopOrphans(ctx context.Context, _ gen.StopOrphansRequestObject) (gen.StopOrphansResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.StopOrphans(ctx); err != nil {
		return nil, err
	}
	return gen.StopOrphans204Response{}, nil
}
