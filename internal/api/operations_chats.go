package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// notificationOperations describes the routes of the notifications of the
// workbench: the list, the reads and the dismissals.
var notificationOperations = map[string]operation{
	"GET /api/v1/notifications": {
		id: "notifications", summary: "List the notifications, the newest first.",
		note:    "The read changes nothing. The answer also counts the notifications that are not read.",
		needs:   []string{notificationsFeature},
		answers: map[int]any{http.StatusOK: apitypes.NotificationList{}},
	},
	"POST /api/v1/notifications/read": {
		id: "notificationsRead", summary: "Mark every notification as read.",
		note:    "Nothing is removed from the list.",
		needs:   []string{notificationsFeature},
		answers: map[int]any{http.StatusOK: apitypes.NotificationList{}},
	},
	"POST /api/v1/notifications/{id}/read": {
		id: "notificationRead", summary: "Mark one notification as read.",
		note:    "Nothing is removed from the list.",
		needs:   []string{notificationsFeature},
		answers: map[int]any{http.StatusOK: apitypes.NotificationList{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeNotificationNotFound}},
	},
	"DELETE /api/v1/notifications": {
		id: "notificationsDismiss", summary: "Dismiss every notification.",
		note:    "Each notification leaves the list for good. The answer is the list after the removal.",
		needs:   []string{notificationsFeature},
		answers: map[int]any{http.StatusOK: apitypes.NotificationList{}},
	},
	"DELETE /api/v1/notifications/{id}": {
		id: "notificationDismiss", summary: "Dismiss one notification.",
		note: "The notification leaves the list for good. A notification that is gone already gets " +
			"404 notification_not_found.",
		needs:   []string{notificationsFeature},
		answers: map[int]any{http.StatusOK: apitypes.NotificationList{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeNotificationNotFound}},
	},
}

// chatOperations describes the routes of the saved conversations of the
// workbench Chat. A conversation is a file in the chats folder of Spork. The
// create and the save routes refuse while the chat history setting is off.
var chatOperations = map[string]operation{
	"GET /api/v1/chats": {
		id: "chats", summary: "List the saved conversations, the newest change first.",
		note: "The answer holds the summaries without the messages, and whether the chat history is kept. " +
			"The read changes nothing.",
		needs:   []string{chatsFeature},
		answers: map[int]any{http.StatusOK: apitypes.ConversationList{}},
	},
	"POST /api/v1/chats": {
		id: "chatCreate", summary: "Save a new conversation.",
		note: "The route writes a new conversation file to the chats folder of Spork. A missing model stores no " +
			"model name. The answer is the summary of the new conversation, with its ID and its revision 1. " +
			"With the chat history setting off, the answer is 409 chat_history_off, and nothing is written.",
		needs:   []string{chatsFeature},
		body:    apitypes.ConversationCreateRequest{},
		answers: map[int]any{http.StatusCreated: apitypes.ConversationSummary{}},
		errors: map[int][]string{
			http.StatusBadRequest:            {apitypes.CodeInvalidRequest, apitypes.CodeChatTitleTooLong},
			http.StatusConflict:              {apitypes.CodeChatHistoryOff, apitypes.CodeChatStoreFull},
			http.StatusRequestEntityTooLarge: {apitypes.CodeChatTooLarge},
		},
	},
	"DELETE /api/v1/chats": {
		id: "chatsDelete", summary: "Delete every saved conversation.",
		note:    "Each conversation file leaves the chats folder for good. The answer has no body.",
		needs:   []string{chatsFeature},
		answers: map[int]any{http.StatusNoContent: nil},
	},
	"GET /api/v1/chats/{id}": {
		id: "chat", summary: "Read one saved conversation with its messages.",
		note:    "The read changes nothing.",
		needs:   []string{chatsFeature},
		rawPath: true,
		answers: map[int]any{http.StatusOK: apitypes.Conversation{}},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeChatNotFound}},
	},
	"PUT /api/v1/chats/{id}": {
		id: "chatSave", summary: "Save the title and the messages of a conversation.",
		note: "The save replaces the title, the model, the settings and the messages, and it raises the revision " +
			"by one. The request names the revision that it read. Another revision gets 409 chat_revision_stale, " +
			"and nothing is saved. A missing model clears the saved model name, and a missing settings field keeps " +
			"the stored settings. An empty list of messages empties the conversation. With the chat history setting " +
			"off, the answer is 409 chat_history_off, and nothing is saved.",
		needs:   []string{chatsFeature},
		rawPath: true,
		body:    apitypes.ConversationSaveRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ConversationSummary{}},
		errors: map[int][]string{
			http.StatusBadRequest:            {apitypes.CodeInvalidRequest, apitypes.CodeChatTitleTooLong},
			http.StatusNotFound:              {apitypes.CodeChatNotFound},
			http.StatusConflict:              {apitypes.CodeChatRevisionStale, apitypes.CodeChatHistoryOff},
			http.StatusRequestEntityTooLarge: {apitypes.CodeChatTooLarge},
		},
	},
	"DELETE /api/v1/chats/{id}": {
		id: "chatDelete", summary: "Delete one saved conversation.",
		note:    "The conversation file leaves the chats folder for good. The answer has no body.",
		needs:   []string{chatsFeature},
		rawPath: true,
		answers: map[int]any{http.StatusNoContent: nil},
		errors:  map[int][]string{http.StatusNotFound: {apitypes.CodeChatNotFound}},
	},
}
