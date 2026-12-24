package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
)

// notificationsRoute is the path of the notifications.
const notificationsRoute = "/api/v1/notifications"

// Notifications returns the notifications, the newest first, and the number
// that is not read. The read changes nothing.
func (c *Client) Notifications(ctx context.Context) (apitypes.NotificationList, error) {
	return c.notifications(ctx, http.MethodGet, notificationsRoute)
}

// ReadNotification marks one notification as read and returns the list after
// the change.
func (c *Client) ReadNotification(ctx context.Context, id string) (apitypes.NotificationList, error) {
	if id == "" {
		return apitypes.NotificationList{}, errors.New("mark a notification as read: the ID is empty")
	}
	return c.notifications(ctx, http.MethodPost, notificationsRoute+"/"+url.PathEscape(id)+"/read")
}

// ReadAllNotifications marks every notification as read and returns the list
// after the change.
func (c *Client) ReadAllNotifications(ctx context.Context) (apitypes.NotificationList, error) {
	return c.notifications(ctx, http.MethodPost, notificationsRoute+"/read")
}

// DismissNotification removes one notification and returns the list after the
// change. An empty ID is refused here, because the path without an ID is the
// route that removes every notification.
func (c *Client) DismissNotification(ctx context.Context, id string) (apitypes.NotificationList, error) {
	if id == "" {
		return apitypes.NotificationList{}, errors.New("dismiss a notification: the ID is empty")
	}
	return c.notifications(ctx, http.MethodDelete, notificationsRoute+"/"+url.PathEscape(id))
}

// notifications sends one request that answers the list. A nil list in the
// answer is an empty list here.
func (c *Client) notifications(ctx context.Context, method, path string) (apitypes.NotificationList, error) {
	var list apitypes.NotificationList
	if err := c.Do(ctx, method, path, nil, &list); err != nil {
		return apitypes.NotificationList{}, err
	}
	if list.Notifications == nil {
		list.Notifications = []apitypes.NotificationEntry{}
	}
	return list, nil
}
