package apitypes

import "time"

// TopicNotification is the topic of the event that the daemon sends when
// the list of the notifications changes. Its data is a NotificationChange.
const TopicNotification = "notification"

// The kinds of a notification. The workbench writes the title, the text
// and the button of each kind from its parameters. A workbench that does
// not know a kind shows a general card and no parameter.
const (
	// NotifyKindLoadFailed: a model did not load. The engine ended before
	// the model was ready. Parameters: model_name, class.
	NotifyKindLoadFailed = "load_failed"
	// NotifyKindDownloadFinished: a download of the Hub has every file, and
	// the library lists its model. Parameters: repo, label.
	NotifyKindDownloadFinished = "download_finished"
	// NotifyKindDownloadFailed: a download of the Hub failed. Parameters:
	// repo, label, code.
	NotifyKindDownloadFailed = "download_failed"
)

// The severities of a notification.
const (
	// NotifySeverityInfo: something ended well. Its popup leaves by itself.
	NotifySeverityInfo = "info"
	// NotifySeverityWarning: something needs a look. Its popup stays until
	// it is closed.
	NotifySeverityWarning = "warning"
	// NotifySeverityProblem: something failed. Its popup stays until it is
	// closed.
	NotifySeverityProblem = "problem"
)

// The pages that a notification leads to: the IDs of the routes of the
// workbench.
const (
	NotifyTargetServe    = "serve"
	NotifyTargetModels   = "models"
	NotifyTargetDiscover = "discover"
	NotifyTargetEngines  = "engines"
)

// The names of the parameters of the notifications.
const (
	// NotifyParamModelName is the name of a model as the Serve page shows
	// it.
	NotifyParamModelName = "model_name"
	// NotifyParamClass is why an engine ended: InstanceFailure.Class.
	NotifyParamClass = "class"
	// NotifyParamRepo is the repo ID of a download: owner/name.
	NotifyParamRepo = "repo"
	// NotifyParamLabel is the label of the choice of a download. It is
	// empty for a checkpoint.
	NotifyParamLabel = "label"
	// NotifyParamCode is the code of a failure.
	NotifyParamCode = "code"
)

// The changes of the list that NotificationChange.Change names.
const (
	// NotifyChangeRaised: a new notification. Entry holds it.
	NotifyChangeRaised = "raised"
	// NotifyChangeRead: a notification was read. An empty ID means all of
	// them.
	NotifyChangeRead = "read"
	// NotifyChangeDismissed: a notification was dismissed. An empty ID
	// means all of them.
	NotifyChangeDismissed = "dismissed"
	// NotifyChangeResolved: a notification left the list because its fact
	// is no longer true.
	NotifyChangeResolved = "resolved"
)

// CodeNotificationNotFound is the code of the error for an ID that names no
// notification. The list holds no such notification: it may have been
// dismissed. The status is 404.
const CodeNotificationNotFound = "notification_not_found"

// NotificationEntry is one notification. The daemon sends no words: the
// workbench writes them from Kind and Params.
type NotificationEntry struct {
	// ID names the notification in the routes, such as "n-1a2b3c4d".
	ID string `json:"id"`
	// Kind is one of the NotifyKind constants. A newer daemon can send a
	// kind that a workbench does not know.
	Kind string `json:"kind"`
	// Severity is one of the NotifySeverity constants.
	Severity string `json:"severity"`
	// Params are the values of the words of the kind, by NotifyParam name.
	// Each value is a text of at most 200 bytes.
	Params map[string]string `json:"params"`
	// CreatedAt is when the notification was raised.
	CreatedAt time.Time `json:"created_at"`
	// Read is true after the owner saw it.
	Read bool `json:"read"`
	// Target is the page that the notification leads to: one of the
	// NotifyTarget constants.
	Target string `json:"target"`
	// Action is the action that the workbench offers on the notification,
	// or empty for none.
	Action string `json:"action"`
}

// NotificationList is the answer of GET /api/v1/notifications and of the
// routes that read or dismiss notifications.
type NotificationList struct {
	// Notifications are the notifications, the newest first.
	Notifications []NotificationEntry `json:"notifications"`
	// Unread is the number of notifications that are not read.
	Unread int `json:"unread"`
}

// NotificationChange is the data of the event TopicNotification.
type NotificationChange struct {
	// Change is one of the NotifyChange constants.
	Change string `json:"change"`
	// ID names the notification. It is empty for a change of all of them.
	ID string `json:"id"`
	// Entry is the new notification for NotifyChangeRaised, and null
	// otherwise.
	Entry *NotificationEntry `json:"entry" tstype:"NotificationEntry | null,required"`
}
