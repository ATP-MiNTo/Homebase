package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/autostart"
	"github.com/ATP-MiNTo/HomeBase/server/internal/notices"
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
	case errors.Is(err, supervisor.ErrInstalling):
		return problem(http.StatusConflict, codeInstalling, "Installing an update. It stops by itself when the install ends.")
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
	item, err := h.loginItem()
	if err != nil {
		return nil, err
	}
	window := notices.DefaultWindow
	if h.cfg.Notices != nil {
		window = h.cfg.Notices.Window()
	}
	return gen.GetSettings200JSONResponse{AppsDir: s.AppsDir, LoginItem: item, NotifyWindowMinutes: window}, nil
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

// loginItem reads the login item once. Without a service the setting is not supported.
func (h *handlers) loginItem() (gen.LoginItem, error) {
	if h.cfg.LoginItem == nil {
		return gen.LoginItem{}, nil
	}
	st, err := h.cfg.LoginItem.Status()
	if err != nil {
		return gen.LoginItem{}, err
	}
	return gen.LoginItem{Supported: st.Supported, Enabled: st.Enabled, Current: st.Current}, nil
}

func (h *handlers) PutStartAtLogin(ctx context.Context, req gen.PutStartAtLoginRequestObject) (gen.PutStartAtLoginResponseObject, error) {
	if h.cfg.LoginItem == nil {
		return nil, problem(http.StatusConflict, codeLoginUnsupported, loginUnsupported)
	}
	var err error
	if req.Body.Enabled {
		err = h.cfg.LoginItem.Enable()
	} else {
		err = h.cfg.LoginItem.Disable()
	}
	if err == nil {
		var item gen.LoginItem
		if item, err = h.loginItem(); err == nil {
			return gen.PutStartAtLogin200JSONResponse(item), nil
		}
	}
	if errors.Is(err, autostart.ErrUnsupported) {
		return nil, problem(http.StatusConflict, codeLoginUnsupported, loginUnsupported)
	}
	h.cfg.Log.ErrorContext(ctx, "start at login", "enabled", req.Body.Enabled, "err", err)
	return nil, problem(http.StatusInternalServerError, codeLoginFailed, "The login item could not be changed.")
}

func (h *handlers) PutNotifyWindow(ctx context.Context, req gen.PutNotifyWindowRequestObject) (gen.PutNotifyWindowResponseObject, error) {
	if h.cfg.Notices == nil {
		return nil, notImplemented()
	}
	err := h.cfg.Notices.SetWindow(ctx, req.Body.Minutes)
	var inv *settings.InvalidError
	if errors.As(err, &inv) {
		return nil, problemField(http.StatusBadRequest, codeInvalidSetting, inv.Reason, inv.Field)
	}
	if err != nil {
		return nil, err
	}
	return gen.PutNotifyWindow200JSONResponse{Minutes: req.Body.Minutes}, nil
}
