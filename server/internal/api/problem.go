package api

import (
	"fmt"
	"net/http"
)

// Problem codes raised by handlers. The codes of the middleware are in package mw.
const (
	codeNotImplemented    = "not_implemented"
	codeInvalidLaunch     = "invalid_launch_token"
	codeUnknownApp        = "unknown_app"
	codeApprovalRequired  = "approval_required"
	codeFingerprintStale  = "fingerprint_changed"
	codeManifestInvalid   = "manifest_invalid"
	codeDuplicateID       = "duplicate_id"
	codeBusy              = "busy"
	codeInstalling        = "installing"
	codeNotRunning        = "not_running"
	codeNoLastGood        = "no_last_good"
	codeLocalChanges      = "local_changes"
	codeInvalidSetting    = "invalid_setting"
	codeFolderExists      = "folder_exists"
	codeNotConnected      = "not_connected"
	codeNotConfigured     = "provider_not_configured"
	codeInvalidState      = "invalid_oauth_state"
	codeExchangeFailed    = "oauth_exchange_failed"
	codeInvalidToken      = "invalid_token"
	codeUpstream          = "upstream_error"
	codeCloneFailed       = "clone_failed"
	codeRevealUnsupported = "reveal_failed"
	codeLoginUnsupported  = "login_item_unsupported"
	codeLoginFailed       = "login_item_failed"
)

const loginUnsupported = "Start at sign-in is not available on this system."

// problemError is returned by a handler to answer with an application/problem+json response.
type problemError struct {
	status int
	code   string
	detail string
	field  string
}

func (e *problemError) Error() string { return fmt.Sprintf("%d %s %s", e.status, e.code, e.detail) }

func problem(status int, code, detail string) error {
	return &problemError{status: status, code: code, detail: detail}
}

func problemField(status int, code, detail, field string) error {
	return &problemError{status: status, code: code, detail: detail, field: field}
}

func notImplemented() error {
	return problem(http.StatusNotImplemented, codeNotImplemented, "not available in this build")
}
