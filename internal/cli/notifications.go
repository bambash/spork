package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// notificationsAPI is what the notifications commands ask of the daemon.
// *client.Client has these methods. None removes more than one notification.
type notificationsAPI interface {
	Notifications(ctx context.Context) (apitypes.NotificationList, error)
	ReadNotification(ctx context.Context, id string) (apitypes.NotificationList, error)
	ReadAllNotifications(ctx context.Context) (apitypes.NotificationList, error)
	DismissNotification(ctx context.Context, id string) (apitypes.NotificationList, error)
	Close()
}

// notificationsDeps are the parts of the notifications commands that tests
// replace. The serve dependencies give the layout and the completion limit.
type notificationsDeps struct {
	*serveDeps
	notifications func(config.Layout) (notificationsAPI, error)
}

// defaultNotificationsDeps returns the real dependencies of the notifications
// commands.
func defaultNotificationsDeps() *notificationsDeps {
	return &notificationsDeps{
		serveDeps: defaultServeDeps(),
		notifications: func(layout config.Layout) (notificationsAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	}
}

// notifyTitles holds the title of each kind of notification, word for word as
// the workbench shows it. The daemon sends no words (D43), and a test compares
// each text with the string table of the workbench (D1611). A {name} mark is a
// parameter of the kind.
var notifyTitles = map[string]string{
	apitypes.NotifyKindLoadFailed:             "{model_name} did not load",
	apitypes.NotifyKindEngineFault:            "The engine of {model_name} failed during a request",
	apitypes.NotifyKindDownloadFinished:       "Download finished: {repo}",
	apitypes.NotifyKindDownloadFailed:         "Download failed: {repo}",
	apitypes.NotifyKindPrepFinished:           "Prep finished: {output}",
	apitypes.NotifyKindPrepFailed:             "The prep of {source} failed",
	apitypes.NotifyKindPrepInterrupted:        "The prep of {source} stopped when Spork stopped",
	apitypes.NotifyKindEngineUpdate:           "Update {engine_name} to {version}",
	apitypes.NotifyKindEngineUpdated:          "{engine_name} {version} is the default now",
	apitypes.NotifyKindEngineUpdateFailed:     "{engine_name} {version} was not installed",
	apitypes.NotifyKindSporkUpdate:            "Spork {version} is available",
	apitypes.NotifyKindWorkbenchHTTPS:         "The workbench uses HTTPS on the network",
	apitypes.NotifyKindWorkbenchHTTPSReplaced: "The certificate authority of Spork is new",
	apitypes.NotifyKindHTTPSFailed:            "The workbench cannot use HTTPS on the network",
}

// notifyUnknownTitle is the title of a kind that this command does not know,
// as from a newer daemon. It shows no parameter.
const notifyUnknownTitle = "Spork has a notice"

// notifyMark matches one mark of a title, such as {model_name}.
var notifyMark = regexp.MustCompile(`\{(\w+)\}`)

// notifyTitle returns the title of a notification. It makes one pass over the
// text of the kind, so a mark inside a value is not filled in again. A mark
// whose parameter is missing gives the general title, because the title would
// otherwise show the mark.
func notifyTitle(n apitypes.NotificationEntry) string {
	text, ok := notifyTitles[n.Kind]
	if !ok {
		return notifyUnknownTitle
	}
	missing := false
	title := notifyMark.ReplaceAllStringFunc(text, func(mark string) string {
		value, ok := n.Params[mark[1:len(mark)-1]]
		if !ok {
			missing = true
			return mark
		}
		return value
	})
	if missing {
		return notifyUnknownTitle
	}
	return title
}

// notificationEntry is one notification in the JSON. It leaves out the
// parameters: the message of a failed install can hold a path (D1611).
type notificationEntry struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Kind      string    `json:"kind"`
	Severity  string    `json:"severity"`
	Title     string    `json:"title"`
	Read      bool      `json:"read"`
}

// notificationsDoc is the JSON of spork notifications. Unread counts every
// unread notification.
type notificationsDoc struct {
	Unread        int                 `json:"unread"`
	Notifications []notificationEntry `json:"notifications"`
}

// notificationEntryOf is the JSON entry of a notification.
func notificationEntryOf(n apitypes.NotificationEntry) notificationEntry {
	return notificationEntry{
		ID: n.ID, CreatedAt: n.CreatedAt, Kind: n.Kind, Severity: n.Severity,
		Title: notifyTitle(n), Read: n.Read,
	}
}

// newNotificationsCmd builds spork notifications and its actions. A nil deps
// means the real dependencies, and tests pass their own.
func newNotificationsCmd(deps *notificationsDeps) *cobra.Command {
	if deps == nil {
		deps = defaultNotificationsDeps()
	}
	var all, asJSON bool
	cmd := &cobra.Command{
		Use:   "notifications",
		Short: "List the notifications, and mark one as read or dismiss it",
		Long: "List the unread notifications of Spork, the newest first. --all adds the read\n" +
			"ones. The list marks nothing as read. The read and dismiss subcommands act on a\n" +
			"notification, by its ID.",
		Args: usageArgs(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runNotifications(commandContext(cmd), deps, all, asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "also list the read notifications")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the notifications as JSON")
	cmd.AddCommand(newNotificationsReadCmd(deps), newNotificationsDismissCmd(deps))
	return cmd
}

// runNotifications prints the unread notifications, or all of them with all,
// in the order of the daemon. It marks nothing.
func runNotifications(ctx context.Context, deps *notificationsDeps, all, asJSON bool, stdout io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.notifications(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	list, err := bounded(ctx, api.Notifications)
	if err != nil {
		return apiError(err)
	}
	rows := make([]apitypes.NotificationEntry, 0, len(list.Notifications))
	for _, n := range list.Notifications {
		if all || !n.Read {
			rows = append(rows, n)
		}
	}
	if asJSON {
		entries := make([]notificationEntry, 0, len(rows))
		for _, n := range rows {
			entries = append(entries, notificationEntryOf(n))
		}
		return writeJSON(stdout, notificationsDoc{Unread: list.Unread, Notifications: entries})
	}
	if len(rows) == 0 {
		msg := "No unread notifications."
		if all {
			msg = "No notifications."
		}
		_, err := fmt.Fprintln(stdout, msg)
		return err
	}
	tw := newTable(stdout)
	if all {
		fmt.Fprintln(tw, "ID\tTIME\tKIND\tREAD\tTITLE")
	} else {
		fmt.Fprintln(tw, "ID\tTIME\tKIND\tTITLE")
	}
	for _, n := range rows {
		when := n.CreatedAt.Local().Format(time.DateTime)
		if all {
			read := "no"
			if n.Read {
				read = "yes"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", plain(n.ID), when, plain(n.Kind), read, plain(notifyTitle(n)))
		} else {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", plain(n.ID), when, plain(n.Kind), plain(notifyTitle(n)))
		}
	}
	return tw.Flush()
}

// newNotificationsReadCmd builds spork notifications read. It takes one ID, or
// --all, and not both.
func newNotificationsReadCmd(deps *notificationsDeps) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "read [ID] [--all]",
		Short: "Mark a notification as read, or all of them",
		Long:  "Mark a notification as read. It stays in the list. Pass --all to mark every notification as read.",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 || (len(args) == 1 && strings.TrimSpace(args[0]) == "") {
				return usageError{errors.New("notifications read takes one ID. See spork notifications")}
			}
			return nil
		},
		ValidArgsFunction: completeNotifications(deps, true),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) == 1) {
				return usageError{errors.New("notifications read takes an ID or --all, and not both")}
			}
			ctx := commandContext(cmd)
			if all {
				return runNotificationChange(ctx, deps, func(c context.Context, api notificationsAPI) (apitypes.NotificationList, error) {
					return api.ReadAllNotifications(c)
				}, "Marked every notification as read.", cmd.OutOrStdout())
			}
			id := args[0]
			return runNotificationChange(ctx, deps, func(c context.Context, api notificationsAPI) (apitypes.NotificationList, error) {
				return api.ReadNotification(c, id)
			}, fmt.Sprintf("Marked %s as read.", plain(id)), cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "mark every notification as read")
	return cmd
}

// newNotificationsDismissCmd builds spork notifications dismiss. It takes one
// ID and asks nothing: a dismiss deletes no file and no setting.
func newNotificationsDismissCmd(deps *notificationsDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "dismiss ID",
		Short: "Dismiss a notification",
		Long:  "Dismiss a notification. It leaves the list for good, here and in the workbench. The command asks nothing.",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return usageError{errors.New("notifications dismiss takes one ID. See spork notifications --all")}
			}
			return nil
		},
		ValidArgsFunction: completeNotifications(deps, false),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			return runNotificationChange(commandContext(cmd), deps, func(c context.Context, api notificationsAPI) (apitypes.NotificationList, error) {
				return api.DismissNotification(c, id)
			}, fmt.Sprintf("Dismissed %s.", plain(id)), cmd.OutOrStdout())
		},
	}
}

// runNotificationChange makes one change of the list and prints its sentence.
func runNotificationChange(ctx context.Context, deps *notificationsDeps,
	change func(context.Context, notificationsAPI) (apitypes.NotificationList, error), say string, stdout io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.notifications(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	if _, err := bounded(ctx, func(c context.Context) (apitypes.NotificationList, error) {
		return change(c, api)
	}); err != nil {
		return notificationError(err)
	}
	_, err = fmt.Fprintln(stdout, say)
	return err
}

// notificationError turns an error of a change into the error of the command.
// An ID that names no notification exits with 5, the code of a name that fits
// nothing.
func notificationError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return lateAction("The change may still happen. See spork notifications --all.")
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code == apitypes.CodeNotificationNotFound {
		return serveError{exit: exitNotFound, code: ce.Code, message: plain(ce.Message)}
	}
	return apiError(err)
}

// completeNotifications returns the ValidArgsFunction of a notifications
// command. It offers the IDs of the notifications for the first argument only:
// the unread ones with unreadOnly, and all of them otherwise.
func completeNotifications(deps *notificationsDeps, unreadOnly bool) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) > 0 {
			return nil, directive
		}
		return notificationEntries(commandContext(cmd), deps, unreadOnly), directive
	}
}

// notificationEntries returns the completion entries of the notifications. It
// returns none when anything fails, as completeEntries does: a completion never
// starts the daemon and prints nothing.
func notificationEntries(ctx context.Context, deps *notificationsDeps, unreadOnly bool) []string {
	layout, err := deps.layout()
	if err != nil {
		return nil
	}
	api, err := deps.notifications(layout)
	if err != nil {
		return nil
	}
	defer api.Close()

	limit := deps.completeWait
	if limit <= 0 {
		limit = completeLimit
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	list, err := api.Notifications(cctx)
	if err != nil {
		return nil
	}
	entries := []string{}
	for _, n := range list.Notifications {
		if unreadOnly && n.Read {
			continue
		}
		if e, ok := completionEntry(modelRef{ID: n.ID, Name: notifyTitle(n)}); ok {
			entries = append(entries, e)
		}
	}
	return entries
}
