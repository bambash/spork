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
	// NotifyKindEngineFault: the engine of a loaded model failed inside a
	// request. The model stays loaded, and the next request starts the engine
	// again. Parameters: model_name.
	NotifyKindEngineFault = "engine_fault"
	// NotifyKindDownloadFinished: a download of the Hub has every file, and
	// the library lists its model. Parameters: repo, label.
	NotifyKindDownloadFinished = "download_finished"
	// NotifyKindWorkbenchHTTPS: the workbench serves other devices over HTTPS,
	// with a new certificate authority of Spork. Parameters: fingerprint.
	NotifyKindWorkbenchHTTPS = "workbench_https"
	// NotifyKindHTTPSFailed: the workbench could not start HTTPS for the
	// network at this start, so other devices cannot connect. It has no
	// parameters, and the log of the daemon has the reason.
	NotifyKindHTTPSFailed = "https_failed"
	// NotifyKindWorkbenchHTTPSReplaced: the certificate authority of Spork was
	// made again, so devices that trusted the old one must trust the new one.
	// Parameters: fingerprint.
	NotifyKindWorkbenchHTTPSReplaced = "workbench_https_replaced"
	// NotifyKindDownloadFailed: a download of the Hub failed. Parameters:
	// repo, label, code.
	NotifyKindDownloadFailed = "download_failed"
	// NotifyKindPrepFinished: a conversion ended, and its pack is in the
	// models folder. Parameters: output.
	NotifyKindPrepFinished = "prep_finished"
	// NotifyKindPrepFailed: a conversion failed. Parameters: source, code,
	// message.
	NotifyKindPrepFailed = "prep_failed"
	// NotifyKindPrepInterrupted: Spork stopped during a conversion without
	// ending it, for example after a power loss. Parameters: source.
	NotifyKindPrepInterrupted = "prep_interrupted"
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
	// NotifyParamModelName is the name of a model as the Models page shows
	// it.
	NotifyParamModelName = "model_name"
	// NotifyParamClass is why an engine ended: InstanceFailure.Class.
	NotifyParamClass = "class"
	// NotifyParamRepo is the repo ID of a download: owner/name.
	NotifyParamRepo = "repo"
	// NotifyParamFingerprint is the SHA-256 fingerprint of the certificate
	// authority of Spork, as upper-case hex pairs joined by colons.
	NotifyParamFingerprint = "fingerprint"
	// NotifyParamLabel is the label of the choice of a download. It is
	// empty for a checkpoint.
	NotifyParamLabel = "label"
	// NotifyParamCode is the code of a failure.
	NotifyParamCode = "code"
	// NotifyParamSource is the name of the model that a conversion reads. It
	// is the name of the pack when the name of the model holds a slash or a
	// backslash, or is blank.
	NotifyParamSource = "source"
	// NotifyParamOutput is the name of the pack that a conversion makes.
	NotifyParamOutput = "output"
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
	// NotifyChangeReloaded: the file of the notifications was read after a time
	// when it could not be read, so the list can differ in any entry. ID is
	// empty and Entry is null. Read the list again.
	NotifyChangeReloaded = "reloaded"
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

// The kinds of the engine updates.
const (
	// NotifyKindEngineUpdate: an engine has a newer release than its
	// default copy. Parameters: engine, engine_name, version,
	// current_version. Action: NotifyActionEngineInstall.
	NotifyKindEngineUpdate = "engine_update"
	// NotifyKindEngineUpdated: an install made a new version the default.
	// Parameters: engine, engine_name, version, previous_version,
	// running_on_previous ("true" while a model still runs on the copy
	// before).
	NotifyKindEngineUpdated = "engine_updated"
	// NotifyKindEngineUpdateFailed: an install of a new version failed.
	// Parameters: engine, engine_name, version, step, code, message. Action:
	// NotifyActionEngineInstall.
	NotifyKindEngineUpdateFailed = "engine_update_failed"
	// NotifyKindSporkUpdate: a release of Spork is newer than the running
	// daemon. Parameters: version, current_version, url. Action:
	// NotifyActionSporkRelease. It has no target page.
	NotifyKindSporkUpdate = "spork_update"
)

// The parameters of the engine updates.
const (
	// NotifyParamEngine is the ID of an engine, such as "basalt".
	NotifyParamEngine = "engine"
	// NotifyParamEngineName is the name of an engine that people read.
	NotifyParamEngineName = "engine_name"
	// NotifyParamVersion is the version of a release.
	NotifyParamVersion = "version"
	// NotifyParamCurrentVersion is the version of the default copy of an
	// engine, or the version of the running daemon for spork_update.
	NotifyParamCurrentVersion = "current_version"
	// NotifyParamPreviousVersion is the version of the default copy before
	// an install changed it.
	NotifyParamPreviousVersion = "previous_version"
	// NotifyParamRunningOnPrevious is "true" while a model runs on the copy
	// before, and "false" otherwise.
	NotifyParamRunningOnPrevious = "running_on_previous"
	// NotifyParamStep is the step of an install that failed.
	NotifyParamStep = "step"
	// NotifyParamMessage is what went wrong in an install or a conversion that
	// failed. For a conversion it holds no path of a folder. For an install it
	// is the text of the installer. It is empty when there is no text to show.
	NotifyParamMessage = "message"
	// NotifyParamURL is the address of the release page of Spork on GitHub.
	// The daemon builds it from its release repository and the tag, never
	// from the text of the release feed.
	NotifyParamURL = "url"
)

// NotifyActionEngineInstall is the action that installs the version of the
// parameters of the engine and makes it the default, in one click.
const NotifyActionEngineInstall = "engine_install"

// NotifyActionSporkRelease is the action that links to the release page of
// Spork and to the install steps of the guide. Spork installs nothing.
const NotifyActionSporkRelease = "spork_release"

// SporkUpdate is a release of Spork that is newer than the running daemon.
type SporkUpdate struct {
	// Version is the version of the release, without a leading "v".
	Version string `json:"version"`
	// URL is the address of its release page on GitHub.
	URL string `json:"url"`
}

// UpdateSettings is the answer of GET and PUT /api/v1/settings/updates.
type UpdateSettings struct {
	// Check is updates.check: whether Spork reads the release feeds of the
	// engines and the release list of Spork once a day.
	Check bool `json:"check"`
	// CheckedAt is when the last check ended, or null before the first
	// check since the start of the daemon.
	CheckedAt *time.Time `json:"checked_at" tstype:"string /* RFC 3339 */ | null,required"`
	// CheckFailed is true when the last check could not read a feed.
	CheckFailed bool `json:"check_failed"`
}

// UpdateSettingsRequest is the body of PUT /api/v1/settings/updates.
type UpdateSettingsRequest struct {
	// Check turns the daily check on or off. It takes effect at the next
	// check, without a restart.
	Check bool `json:"check" openapi:"optional"`
}
