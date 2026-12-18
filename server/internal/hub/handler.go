package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/time/rate"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/mw"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hub/gen"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
)

// Address and rate of the hub API.
const (
	// Host is the only Host the hub answers to: the loopback address, not a name a browser page
	// could be sent to.
	Host = "127.0.0.1:4300"
	// Prefix is the path of the hub API.
	Prefix = "/hub/v1/"

	rateLimit    = 10 // messages per second per app
	rateBurst    = 30
	defaultInbox = 50
)

// Problem codes of the hub API. The codes of the middleware are in package mw.
const (
	codeInvalidMessage = "hub_invalid_message"
	codeSameApp        = "hub_same_app"
	codeUnknownTo      = "hub_unknown_receiver"
	codeNotAccepted    = "hub_type_not_accepted"
	codeNotAllowed     = "hub_sender_not_allowed"
	codeNoReceivers    = "hub_no_receivers"
	codeInboxFull      = "hub_inbox_full"

	codeNotDesktopRun    = "hub_not_desktop_run"
	codeUpdateNotAllowed = "hub_update_not_approved"
	codeRunNotReady      = "hub_run_not_ready"
	codeUpdateRunning    = "hub_update_in_progress"
	codeUpdateTooSoon    = "hub_update_too_soon"
)

// maxUpdateBody is the largest body of POST /hub/v1/self/update: it holds one short version.
const maxUpdateBody = 1 << 10

const updatePath = Prefix + "self/update"

type appKey struct{}

// Handler returns the handler of /hub/v1/. It checks the Host, refuses browsers, requires the
// bearer token of a running app, limits each app's rate and validates requests against
// api/hub-openapi.yaml before they reach the service.
func (s *Service) Handler() (http.Handler, error) {
	spec, err := gen.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load embedded hub spec: %w", err)
	}
	validate, err := mw.ValidateWhere(spec, func(*http.Request) bool { return true })
	if err != nil {
		return nil, fmt.Errorf("build hub request validator: %w", err)
	}
	h := &handlers{s: s}
	strict := gen.NewStrictHandlerWithOptions(h, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			mw.WriteProblem(w, http.StatusBadRequest, mw.CodeInvalidBody, "")
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			status, code, detail, field := problemOf(err)
			if status == http.StatusInternalServerError {
				s.cfg.Log.ErrorContext(r.Context(), "hub handler failed", "err", err)
			}
			var soon *hubrules.UpdateTooSoonError
			if errors.As(err, &soon) {
				w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(soon.Wait.Seconds())))))
			}
			mw.WriteProblemField(w, status, code, detail, field)
		},
	})
	mux := http.NewServeMux()
	gen.HandlerFromMux(strict, mux)
	mux.HandleFunc("/hub/", func(w http.ResponseWriter, _ *http.Request) {
		mw.WriteProblem(w, http.StatusNotFound, mw.CodeNotFound, "")
	})
	return mw.Chain(mux,
		mw.HostAllowlist(Host),
		refuseBrowsers,
		s.authenticate,
		s.limitRate(),
		limitBody(updatePath, maxUpdateBody),
		validate,
	), nil
}

// refuseBrowsers rejects any request that carries Origin or Sec-Fetch-Site. Browsers add them
// to requests a page makes, and a page must never reach the hub; an app's own HTTP client sends
// neither.
func refuseBrowsers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Sec-Fetch-Site") != "":
			mw.WriteProblem(w, http.StatusForbidden, mw.CodeCrossSite, "")
		case r.Header.Get("Origin") != "":
			mw.WriteProblem(w, http.StatusForbidden, mw.CodeBadOrigin, "")
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func (s *Service) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		app, ok := "", false
		if strings.EqualFold(scheme, "Bearer") && token != "" {
			app, ok = s.cfg.Tokens.Lookup(token)
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			mw.WriteProblem(w, http.StatusUnauthorized, mw.CodeUnauthenticated, "")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), appKey{}, app)))
	})
}

// limitRate is a token bucket per app. There is one bucket for each app that ever held a token, so
// the map is as small as the app list.
func (s *Service) limitRate() func(http.Handler) http.Handler {
	var mu sync.Mutex
	buckets := map[string]*rate.Limiter{}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			app := callerOf(r.Context())
			now := s.cfg.Clock()
			mu.Lock()
			l, ok := buckets[app]
			if !ok {
				l = rate.NewLimiter(rateLimit, rateBurst)
				buckets[app] = l
			}
			res := l.ReserveN(now, 1)
			wait := res.DelayFrom(now)
			if wait > 0 {
				res.CancelAt(now)
			}
			mu.Unlock()
			if wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
				mw.WriteProblem(w, http.StatusTooManyRequests, mw.CodeRateLimited, "")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// limitBody gives the requests for path a smaller body limit than the 64 KiB of every other
// route. It runs before the validator reads the body, and answers the same 413 as the global
// limit.
func limitBody(path string, limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path {
				next.ServeHTTP(w, r)
				return
			}
			if r.ContentLength > limit {
				mw.WriteProblem(w, http.StatusRequestEntityTooLarge, mw.CodeBodyTooLarge, "")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

func callerOf(ctx context.Context) string {
	app, _ := ctx.Value(appKey{}).(string)
	return app
}

// problemOf maps the service's errors to a problem.
func problemOf(err error) (status int, code, detail, field string) {
	var fe *hubrules.FieldError
	var soon *hubrules.UpdateTooSoonError
	switch {
	case errors.Is(err, hubrules.ErrNotDesktopRun):
		return http.StatusConflict, codeNotDesktopRun, err.Error(), ""
	case errors.Is(err, hubrules.ErrUpdateNotApproved):
		return http.StatusForbidden, codeUpdateNotAllowed, err.Error(), ""
	case errors.Is(err, hubrules.ErrRunNotReady):
		return http.StatusConflict, codeRunNotReady, err.Error(), ""
	case errors.Is(err, hubrules.ErrUpdateInProgress):
		return http.StatusConflict, codeUpdateRunning, err.Error(), ""
	case errors.As(err, &soon):
		return http.StatusTooManyRequests, codeUpdateTooSoon, err.Error(), ""
	case errors.As(err, &fe):
		return http.StatusUnprocessableEntity, codeInvalidMessage, fe.Message, fe.Field
	case errors.Is(err, hubrules.ErrSameApp):
		return http.StatusUnprocessableEntity, codeSameApp, err.Error(), "to"
	case errors.Is(err, hubrules.ErrUnknownTo):
		return http.StatusNotFound, codeUnknownTo, err.Error(), "to"
	case errors.Is(err, hubrules.ErrNotAccepted):
		return http.StatusUnprocessableEntity, codeNotAccepted, err.Error(), "type"
	case errors.Is(err, hubrules.ErrNotAllowed):
		return http.StatusForbidden, codeNotAllowed, err.Error(), "to"
	case errors.Is(err, hubrules.ErrNoReceivers):
		return http.StatusUnprocessableEntity, codeNoReceivers, err.Error(), "to"
	case errors.Is(err, ErrInboxFull):
		return http.StatusTooManyRequests, codeInboxFull, err.Error(), "to"
	}
	return http.StatusInternalServerError, mw.CodeInternal, "", ""
}

type handlers struct{ s *Service }

var _ gen.StrictServerInterface = (*handlers)(nil)

func (h *handlers) ListReceivers(ctx context.Context, req gen.ListReceiversRequestObject) (gen.ListReceiversResponseObject, error) {
	typ := ""
	if req.Params.Type != nil {
		typ = *req.Params.Type
	}
	peers := h.s.Receivers(callerOf(ctx), typ)
	out := make([]gen.Receiver, len(peers))
	for i, p := range peers {
		out[i] = gen.Receiver{Id: p.ID, Name: p.Name, Accepts: p.Accepts, Running: p.Running()}
	}
	return gen.ListReceivers200JSONResponse{Receivers: out}, nil
}

func (h *handlers) SendMessage(ctx context.Context, req gen.SendMessageRequestObject) (gen.SendMessageResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, &hubrules.FieldError{Field: "body", Message: "is required"}
	}
	msg := hubrules.Message{To: b.To, Type: b.Type, Title: b.Title}
	if b.Priority != nil {
		msg.Priority = string(*b.Priority)
	}
	if b.Body != nil {
		msg.Body = *b.Body
	}
	if b.Data != nil {
		msg.Data = *b.Data
	}
	acc, err := h.s.Send(ctx, callerOf(ctx), msg)
	if err != nil {
		return nil, err
	}
	out := gen.SendMessage202JSONResponse{Id: acc.ID, CreatedAt: acc.CreatedAt, Deliveries: make([]gen.Delivery, len(acc.Deliveries))}
	for i, d := range acc.Deliveries {
		out.Deliveries[i] = gen.Delivery{To: d.To, Id: d.ID, Status: gen.DeliveryStatus(d.Status)}
	}
	return out, nil
}

func (h *handlers) GetInbox(ctx context.Context, req gen.GetInboxRequestObject) (gen.GetInboxResponseObject, error) {
	limit := defaultInbox
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	rows, err := h.s.Inbox(ctx, callerOf(ctx), limit)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Envelope, len(rows))
	for i, n := range rows {
		if err := json.Unmarshal(n.Envelope, &out[i]); err != nil {
			return nil, fmt.Errorf("read stored message %s: %w", n.ID, err)
		}
	}
	return gen.GetInbox200JSONResponse{Messages: out}, nil
}

func (h *handlers) AckInbox(ctx context.Context, req gen.AckInboxRequestObject) (gen.AckInboxResponseObject, error) {
	if req.Body == nil {
		return nil, &hubrules.FieldError{Field: "ids", Message: "is required"}
	}
	done, err := h.s.Ack(ctx, callerOf(ctx), req.Body.Ids)
	if err != nil {
		return nil, err
	}
	if done == nil {
		done = []string{}
	}
	return gen.AckInbox200JSONResponse{Acknowledged: done}, nil
}

func (h *handlers) UpdateSelf(ctx context.Context, req gen.UpdateSelfRequestObject) (gen.UpdateSelfResponseObject, error) {
	if req.Body == nil {
		return nil, &hubrules.FieldError{Field: "version", Message: "is required"}
	}
	if h.s.cfg.Updater == nil {
		return nil, hubrules.ErrNotDesktopRun
	}
	if err := h.s.cfg.Updater.RequestSelfUpdate(callerOf(ctx), req.Body.Version); err != nil {
		return nil, err
	}
	return gen.UpdateSelf202Response{}, nil
}
