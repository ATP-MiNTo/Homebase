package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/settings"
	"github.com/ATP-MiNTo/HomeBase/server/internal/supervisor"
)

// appError maps the supervisor's errors to problems.
func appError(err error) error {
	switch {
	case errors.Is(err, supervisor.ErrUnknownApp):
		return problem(http.StatusNotFound, codeUnknownApp, err.Error())
	case errors.Is(err, supervisor.ErrDuplicateID):
		return problem(http.StatusConflict, codeDuplicateID, err.Error())
	case errors.Is(err, supervisor.ErrManifestInvalid):
		return problem(http.StatusConflict, codeManifestInvalid, err.Error())
	case errors.Is(err, supervisor.ErrFingerprint):
		return problem(http.StatusConflict, codeFingerprintStale, err.Error())
	case errors.Is(err, supervisor.ErrApprovalRequired):
		return problem(http.StatusConflict, codeApprovalRequired, err.Error())
	case errors.Is(err, supervisor.ErrBusy):
		return problem(http.StatusConflict, codeBusy, err.Error())
	case errors.Is(err, supervisor.ErrNotRunning):
		return problem(http.StatusConflict, codeNotRunning, err.Error())
	case errors.Is(err, supervisor.ErrNoLastGood):
		return problem(http.StatusConflict, codeNoLastGood, err.Error())
	case errors.Is(err, supervisor.ErrLocalChanges):
		return problem(http.StatusConflict, codeLocalChanges, err.Error())
	}
	return err
}

// etagMatches reports whether an If-None-Match header names the current ETag.
func etagMatches(header *string, etag string) bool {
	if header == nil {
		return false
	}
	for part := range strings.SplitSeq(*header, ",") {
		part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "W/"))
		if part == etag || part == "*" {
			return true
		}
	}
	return false
}

func (h *handlers) ListApps(_ context.Context, req gen.ListAppsRequestObject) (gen.ListAppsResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if etagMatches(req.Params.IfNoneMatch, supervisor.ETag(h.cfg.Apps.Version())) {
		return gen.ListApps304Response{}, nil
	}
	list := h.cfg.Apps.List()
	etag := supervisor.ETag(list.Version)
	return gen.ListApps200JSONResponse{Body: list, Headers: gen.ListApps200ResponseHeaders{ETag: &etag}}, nil
}

func (h *handlers) ApproveApp(ctx context.Context, req gen.ApproveAppRequestObject) (gen.ApproveAppResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.Approve(ctx, req.Id, req.Body.Fingerprint); err != nil {
		return nil, appError(err)
	}
	return gen.ApproveApp204Response{}, nil
}

func (h *handlers) ForgetApproval(ctx context.Context, req gen.ForgetApprovalRequestObject) (gen.ForgetApprovalResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.ForgetApproval(ctx, req.Id); err != nil {
		return nil, appError(err)
	}
	return gen.ForgetApproval204Response{}, nil
}

func (h *handlers) RevealApp(ctx context.Context, req gen.RevealAppRequestObject) (gen.RevealAppResponseObject, error) {
	if h.cfg.Apps == nil {
		return nil, notImplemented()
	}
	if err := h.cfg.Apps.Reveal(ctx, req.Id); err != nil {
		if mapped := appError(err); mapped != err { //nolint:errorlint // identity says it was not mapped
			return nil, mapped
		}
		h.cfg.Log.WarnContext(ctx, "reveal folder", "err", err)
		return nil, problem(http.StatusInternalServerError, codeRevealUnsupported, "the folder could not be opened")
	}
	return gen.RevealApp204Response{}, nil
}

func (h *handlers) GetSettings(ctx context.Context, _ gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	if h.cfg.Settings == nil {
		return nil, notImplemented()
	}
	s, err := h.cfg.Settings.Get(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetSettings200JSONResponse(s), nil
}

func (h *handlers) PutSettings(ctx context.Context, req gen.PutSettingsRequestObject) (gen.PutSettingsResponseObject, error) {
	if h.cfg.Settings == nil {
		return nil, notImplemented()
	}
	s, err := h.cfg.Settings.Put(ctx, *req.Body)
	var inv *settings.InvalidError
	if errors.As(err, &inv) {
		return nil, problemField(http.StatusBadRequest, codeInvalidSetting, inv.Reason, inv.Field)
	}
	if err != nil {
		return nil, err
	}
	return gen.PutSettings200JSONResponse(s), nil
}
