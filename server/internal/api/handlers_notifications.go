package api

import (
	"context"

	"github.com/ATP-MiNTo/HomeBase/server/internal/api/gen"
)

const defaultNotificationLimit = 100

func (h *handlers) ListNotifications(ctx context.Context, req gen.ListNotificationsRequestObject) (gen.ListNotificationsResponseObject, error) {
	if h.cfg.Notifications == nil {
		return nil, notImplemented()
	}
	limit := defaultNotificationLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	rows, err := h.cfg.Notifications.ListNotifications(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Notification, 0, len(rows))
	for _, n := range rows {
		v := gen.Notification{Id: n.ID, From: n.From, To: n.To, Type: n.Type, Title: n.Title,
			Status: gen.NotificationStatus(n.Status), Attempts: n.Attempts, CreatedAt: n.CreatedAt}
		if n.LastError != "" {
			v.LastError = &n.LastError
		}
		if !n.DeliveredAt.IsZero() {
			v.DeliveredAt = &n.DeliveredAt
		}
		out = append(out, v)
	}
	return gen.ListNotifications200JSONResponse{Notifications: out}, nil
}
