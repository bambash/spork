package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/notify"
)

// notificationsFeature is the name of the notifications in Meta.Features.
const notificationsFeature = "notifications"

// Notifications is what the API asks of the notifications of the workbench.
// *notify.Center has these methods. An ID that names no notification is an
// error that satisfies errors.Is(err, notify.ErrNotFound).
type Notifications interface {
	// List returns the notifications, the newest first.
	List(ctx context.Context) apitypes.NotificationList
	// MarkRead marks one notification as read and returns the list.
	MarkRead(ctx context.Context, id string) (apitypes.NotificationList, error)
	// MarkAllRead marks every notification as read and returns the list.
	MarkAllRead(ctx context.Context) (apitypes.NotificationList, error)
	// Dismiss removes one notification and returns the list.
	Dismiss(ctx context.Context, id string) (apitypes.NotificationList, error)
	// DismissAll removes every notification and returns the list.
	DismissAll(ctx context.Context) (apitypes.NotificationList, error)
}

// SporkUpdates is what the meta route asks of the notifications: the newest
// release of Spork that they know of, newer than the running version. It
// sends no request. *notify.Center has this method.
type SporkUpdates interface {
	SporkUpdate(ctx context.Context, running string) (apitypes.SporkUpdate, bool)
}

// handleNotifications answers GET /api/v1/notifications.
func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	service := s.services.Notifications
	if service == nil {
		writeNotAvailable(w, notificationsFeature)
		return
	}
	WriteJSON(w, http.StatusOK, service.List(r.Context()))
}

// handleNotificationRead marks one notification as read. A session of the
// network may: reading changes nothing on the machine.
func (s *Server) handleNotificationRead(w http.ResponseWriter, r *http.Request) {
	s.changeNotification(w, r, Notifications.MarkRead)
}

// handleNotificationDismiss dismisses one notification.
func (s *Server) handleNotificationDismiss(w http.ResponseWriter, r *http.Request) {
	s.changeNotification(w, r, Notifications.Dismiss)
}

// handleNotificationsRead marks every notification as read.
func (s *Server) handleNotificationsRead(w http.ResponseWriter, r *http.Request) {
	s.changeNotifications(w, r, Notifications.MarkAllRead)
}

// handleNotificationsDismiss dismisses every notification.
func (s *Server) handleNotificationsDismiss(w http.ResponseWriter, r *http.Request) {
	s.changeNotifications(w, r, Notifications.DismissAll)
}

// changeNotification runs a change of the notification that the path
// names, and answers the list after it.
func (s *Server) changeNotification(w http.ResponseWriter, r *http.Request,
	change func(Notifications, context.Context, string) (apitypes.NotificationList, error)) {
	service := s.services.Notifications
	if service == nil {
		writeNotAvailable(w, notificationsFeature)
		return
	}
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	list, err := change(service, r.Context(), id)
	if err != nil {
		writeNotificationError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, list)
}

// changeNotifications runs a change of every notification, and answers
// the list after it.
func (s *Server) changeNotifications(w http.ResponseWriter, r *http.Request,
	change func(Notifications, context.Context) (apitypes.NotificationList, error)) {
	service := s.services.Notifications
	if service == nil {
		writeNotAvailable(w, notificationsFeature)
		return
	}
	list, err := change(service, r.Context())
	if err != nil {
		writeNotificationError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, list)
}

// writeNotificationError answers 404 for an ID that names no notification,
// and 500 otherwise.
func writeNotificationError(w http.ResponseWriter, err error) {
	if errors.Is(err, notify.ErrNotFound) {
		WriteError(w, http.StatusNotFound, apitypes.CodeNotificationNotFound,
			"Spork has no notification with this ID. It may have been dismissed.")
		return
	}
	writeFailure(w, err, "Spork could not change the notifications.")
}
