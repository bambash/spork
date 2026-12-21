// Package notify keeps the notifications of the workbench: facts that the
// owner should act on, such as a load that failed or a download that ended.
// A source raises a notification with a kind, a key and a few parameters.
// The workbench writes the title, the text and the button of each kind from
// the parameters, so the daemon never sends words.
//
// The key names the fact. A fact raises one notification: a raise with the
// key of a notification in the list changes nothing, and so does a raise
// with the key of a notification that the owner dismissed in the last
// DismissedFor. A source withdraws a notification whose fact is no longer
// true with Resolve.
//
// The list lives in one file of the state folder that only the owner can
// read. It holds at most MaxNotifications notifications and maxFileBytes
// bytes. A parameter is a name, never a path, a secret or a prompt: each
// kind takes a fixed set of parameters, and Raise refuses any other. A file
// that cannot be read starts the list empty.
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/store"
)

const (
	// FileName is the name of the file of the notifications in the state
	// folder.
	FileName = "notifications.json"
	// fileVersion is the version of the form of the file. A file with
	// another version is not read.
	fileVersion = 1
	// MaxNotifications is the most notifications that the list keeps. The
	// oldest read one leaves first, then the oldest.
	MaxNotifications = 200
	// maxFileBytes limits the file when it is read and when it is written.
	maxFileBytes = 256 << 10
	// MaxParamBytes is the longest value of a parameter, in bytes.
	MaxParamBytes = 200
	// MaxKeyBytes is the longest key, in bytes.
	MaxKeyBytes = 256
	// DismissedFor is how long the key of a dismissed notification keeps
	// the same fact from coming back.
	DismissedFor = 30 * 24 * time.Hour
	// maxDismissed is the most dismissed keys that the file keeps. The
	// oldest leaves first.
	maxDismissed = 1000
)

// ErrNotFound is the error for an ID that names no notification in the
// list.
var ErrNotFound = errors.New("no notification has this ID")

// ErrInvalid is the error of Raise for a notice that does not fit its kind.
var ErrInvalid = errors.New("the notice does not fit its kind")

// Notice is what a source raises.
type Notice struct {
	// Kind is one of the NotifyKind constants of package apitypes.
	Kind string
	// Key names the fact, such as "download_failed|d-1a2b3c4d": at most
	// MaxKeyBytes bytes of UTF-8.
	Key string
	// Params are the values of the words of the kind: exactly the
	// parameters that the kind takes, each at most MaxParamBytes bytes of
	// text with no control character. Clip makes a name fit.
	Params map[string]string
}

// rule is what a kind of notification is.
type rule struct {
	severity string
	target   string
	action   string
	params   []string
}

// ruleOf returns the rule of a kind, and false for a kind that this
// package does not know.
func ruleOf(kind string) (rule, bool) {
	switch kind {
	case apitypes.NotifyKindLoadFailed:
		return rule{
			severity: apitypes.NotifySeverityProblem,
			target:   apitypes.NotifyTargetServe,
			params:   []string{apitypes.NotifyParamModelName, apitypes.NotifyParamClass},
		}, true
	case apitypes.NotifyKindDownloadFinished:
		return rule{
			severity: apitypes.NotifySeverityInfo,
			target:   apitypes.NotifyTargetModels,
			params:   []string{apitypes.NotifyParamRepo, apitypes.NotifyParamLabel},
		}, true
	case apitypes.NotifyKindDownloadFailed:
		return rule{
			severity: apitypes.NotifySeverityProblem,
			target:   apitypes.NotifyTargetDiscover,
			params:   []string{apitypes.NotifyParamRepo, apitypes.NotifyParamLabel, apitypes.NotifyParamCode},
		}, true
	case apitypes.NotifyKindEngineUpdate:
		return rule{
			severity: apitypes.NotifySeverityInfo,
			target:   apitypes.NotifyTargetEngines,
			action:   apitypes.NotifyActionEngineInstall,
			params: []string{apitypes.NotifyParamEngine, apitypes.NotifyParamEngineName,
				apitypes.NotifyParamVersion, apitypes.NotifyParamCurrentVersion},
		}, true
	case apitypes.NotifyKindEngineUpdated:
		return rule{
			severity: apitypes.NotifySeverityInfo,
			target:   apitypes.NotifyTargetEngines,
			params: []string{apitypes.NotifyParamEngine, apitypes.NotifyParamEngineName, apitypes.NotifyParamVersion,
				apitypes.NotifyParamPreviousVersion, apitypes.NotifyParamRunningOnPrevious},
		}, true
	case apitypes.NotifyKindEngineUpdateFailed:
		return rule{
			severity: apitypes.NotifySeverityProblem,
			target:   apitypes.NotifyTargetEngines,
			action:   apitypes.NotifyActionEngineInstall,
			params: []string{apitypes.NotifyParamEngine, apitypes.NotifyParamEngineName, apitypes.NotifyParamVersion,
				apitypes.NotifyParamStep, apitypes.NotifyParamCode, apitypes.NotifyParamMessage},
		}, true
	case apitypes.NotifyKindSporkUpdate:
		return rule{
			severity: apitypes.NotifySeverityInfo,
			action:   apitypes.NotifyActionSporkRelease,
			params: []string{apitypes.NotifyParamVersion, apitypes.NotifyParamCurrentVersion,
				apitypes.NotifyParamURL},
		}, true
	case apitypes.NotifyKindHTTPSFailed:
		return rule{severity: apitypes.NotifySeverityProblem}, true
	case apitypes.NotifyKindWorkbenchHTTPS, apitypes.NotifyKindWorkbenchHTTPSReplaced:
		return rule{
			severity: apitypes.NotifySeverityInfo,
			params:   []string{apitypes.NotifyParamFingerprint},
		}, true
	}
	return rule{}, false
}

// check reports why a notice does not fit its kind, or nil. The error
// wraps ErrInvalid.
func check(n Notice) error {
	r, ok := ruleOf(n.Kind)
	if !ok {
		return fmt.Errorf("%w: the kind %q is not known", ErrInvalid, n.Kind)
	}
	if n.Key == "" || len(n.Key) > MaxKeyBytes || !utf8.ValidString(n.Key) {
		return fmt.Errorf("%w: the key is empty, longer than %d bytes or not UTF-8", ErrInvalid, MaxKeyBytes)
	}
	if len(n.Params) != len(r.params) {
		return fmt.Errorf("%w: the kind %s takes exactly the parameters %v", ErrInvalid, n.Kind, r.params)
	}
	for _, name := range r.params {
		value, ok := n.Params[name]
		if !ok {
			return fmt.Errorf("%w: the parameter %s is missing", ErrInvalid, name)
		}
		if len(value) > MaxParamBytes || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return fmt.Errorf("%w: the parameter %s is longer than %d bytes, not UTF-8, or holds a control character",
				ErrInvalid, name, MaxParamBytes)
		}
	}
	return nil
}

// Clip returns s as a parameter value: invalid UTF-8 and control characters
// become blanks, and the text is cut to MaxParamBytes bytes at the end of a
// character. A source passes every name it does not control through Clip.
func Clip(s string) string {
	s = strings.ToValidUTF8(s, " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	for len(s) > MaxParamBytes {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// record is one notification in the list and in the file.
type record struct {
	ID      string            `json:"id"`
	Key     string            `json:"key"`
	Kind    string            `json:"kind"`
	Params  map[string]string `json:"params"`
	Created time.Time         `json:"created"`
	Read    bool              `json:"read"`
}

// fileForm is the content of the file.
type fileForm struct {
	Version       int                  `json:"version"`
	Notifications []record             `json:"notifications"`
	Dismissed     map[string]time.Time `json:"dismissed"`
}

// Options is what Open needs.
type Options struct {
	// Path is the file of the notifications: FileName in the state folder.
	Path string
	// Events takes one event on apitypes.TopicNotification for each change.
	// Nil sends none.
	Events events.Publisher
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Rand gives the random bytes of the IDs. Nil means crypto/rand.Reader.
	Rand io.Reader
	// Logger takes the warnings. Nil means slog.Default.
	Logger *slog.Logger
}

// Center keeps the notifications. It is safe for use by several
// goroutines.
type Center struct {
	path   string
	events events.Publisher
	now    func() time.Time
	rand   io.Reader
	log    *slog.Logger

	mu sync.Mutex
	// items are the notifications, the oldest first.
	items []record
	// dismissed holds the key of each dismissed notification with the time
	// of the dismissal.
	dismissed map[string]time.Time
}

// Open reads the file at opts.Path. A missing file gives an empty list. A
// file that cannot be read, is larger than maxFileBytes, is not JSON or has
// another version is logged, the list starts empty, and the next change
// replaces the file. A record that does not fit its kind, or repeats an ID
// or a key, is dropped, and the log gives the number.
func Open(opts Options) *Center {
	c := &Center{
		path:      opts.Path,
		events:    opts.Events,
		now:       opts.Now,
		rand:      opts.Rand,
		log:       opts.Logger,
		dismissed: make(map[string]time.Time),
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.rand == nil {
		c.rand = rand.Reader
	}
	if c.log == nil {
		c.log = slog.Default()
	}
	var f fileForm
	if err := readFile(c.path, &f); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			c.log.Warn("the notifications cannot be read, so Spork starts with none; the next change replaces the file",
				"file", c.path, "error", err.Error())
		}
		return c
	}
	ids, keys := map[string]bool{}, map[string]bool{}
	dropped := 0
	for _, r := range f.Notifications {
		if r.ID == "" || ids[r.ID] || keys[r.Key] || check(Notice{Kind: r.Kind, Key: r.Key, Params: r.Params}) != nil {
			dropped++
			continue
		}
		ids[r.ID], keys[r.Key] = true, true
		c.items = append(c.items, r)
	}
	slices.SortStableFunc(c.items, func(a, b record) int { return a.Created.Compare(b.Created) })
	now := c.now()
	for key, at := range f.Dismissed {
		if key != "" && len(key) <= MaxKeyBytes {
			// A time after now would keep the key away for longer than
			// DismissedFor, so it counts from now.
			if at.After(now) {
				at = now
			}
			c.dismissed[key] = at
		}
	}
	c.trimLocked()
	if dropped > 0 {
		c.log.Warn("the notifications hold entries that Spork does not use", "file", c.path, "dropped", dropped)
	}
	return c
}

// Raise adds a notification for the notice and sends its event. It returns
// the notification and true. When the list holds a notification with the
// key, it returns that one and false. When the owner dismissed a
// notification with the key in the last DismissedFor, it returns false and
// no notification. A notice that does not fit its kind is an error that
// wraps ErrInvalid, and nothing changes.
func (c *Center) Raise(ctx context.Context, n Notice) (apitypes.NotificationEntry, bool, error) {
	if err := check(n); err != nil {
		return apitypes.NotificationEntry{}, false, err
	}
	c.mu.Lock()
	if i := c.indexOfKey(n.Key); i >= 0 {
		entry := entryOf(c.items[i])
		c.mu.Unlock()
		return entry, false, nil
	}
	now := c.now()
	if at, ok := c.dismissed[n.Key]; ok && now.Sub(at) < DismissedFor {
		c.mu.Unlock()
		return apitypes.NotificationEntry{}, false, nil
	}
	delete(c.dismissed, n.Key)
	id, err := c.newIDLocked()
	if err != nil {
		c.mu.Unlock()
		return apitypes.NotificationEntry{}, false, fmt.Errorf("make the ID of a notification: %w", err)
	}
	r := record{ID: id, Key: n.Key, Kind: n.Kind, Params: cloneParams(n.Params), Created: now.UTC()}
	c.items = append(c.items, r)
	c.saveLocked(ctx)
	entry := entryOf(r)
	c.mu.Unlock()
	published := entryOf(r)
	c.publish(apitypes.NotifyChangeRaised, id, &published)
	return entry, true, nil
}

// Resolve removes the notification with the key, because its fact is no
// longer true. It also forgets that the owner dismissed the key, so the same
// failure shows again when it happens again. A key that is neither in the
// list nor dismissed changes nothing.
func (c *Center) Resolve(ctx context.Context, key string) {
	c.resolve(ctx, func(k string) bool { return k == key })
}

// ResolvePrefix removes every notification whose key starts with prefix, and
// forgets every dismissed key with the prefix, as Resolve does. An empty
// prefix changes nothing.
func (c *Center) ResolvePrefix(ctx context.Context, prefix string) {
	if prefix == "" {
		return
	}
	c.resolve(ctx, func(k string) bool { return strings.HasPrefix(k, prefix) })
}

// resolve removes the notifications whose key matches and forgets the
// dismissed keys that match. It writes the file when either changed, and
// sends one resolved event for each removed notification.
func (c *Center) resolve(ctx context.Context, match func(key string) bool) {
	c.mu.Lock()
	var gone []string
	kept := make([]record, 0, len(c.items))
	for _, r := range c.items {
		if match(r.Key) {
			gone = append(gone, r.ID)
			continue
		}
		kept = append(kept, r)
	}
	forgot := false
	for key := range c.dismissed {
		if match(key) {
			delete(c.dismissed, key)
			forgot = true
		}
	}
	if len(gone) > 0 || forgot {
		c.items = kept
		c.saveLocked(ctx)
	}
	c.mu.Unlock()
	for _, id := range gone {
		c.publish(apitypes.NotifyChangeResolved, id, nil)
	}
}

// List returns the notifications, the newest first, with the number of
// unread ones.
func (c *Center) List(ctx context.Context) apitypes.NotificationList {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listLocked()
}

// MarkRead marks the notification with the ID as read and returns the
// list. An ID that names no notification is ErrNotFound.
func (c *Center) MarkRead(ctx context.Context, id string) (apitypes.NotificationList, error) {
	c.mu.Lock()
	i := c.indexOfID(id)
	if i < 0 {
		c.mu.Unlock()
		return apitypes.NotificationList{}, ErrNotFound
	}
	changed := !c.items[i].Read
	if changed {
		c.items[i].Read = true
		c.saveLocked(ctx)
	}
	list := c.listLocked()
	c.mu.Unlock()
	if changed {
		c.publish(apitypes.NotifyChangeRead, id, nil)
	}
	return list, nil
}

// MarkAllRead marks every notification as read and returns the list.
func (c *Center) MarkAllRead(ctx context.Context) (apitypes.NotificationList, error) {
	c.mu.Lock()
	changed := false
	for i := range c.items {
		if !c.items[i].Read {
			c.items[i].Read = true
			changed = true
		}
	}
	if changed {
		c.saveLocked(ctx)
	}
	list := c.listLocked()
	c.mu.Unlock()
	if changed {
		c.publish(apitypes.NotifyChangeRead, "", nil)
	}
	return list, nil
}

// Dismiss removes the notification with the ID, remembers its key for
// DismissedFor, and returns the list. An ID that names no notification is
// ErrNotFound.
func (c *Center) Dismiss(ctx context.Context, id string) (apitypes.NotificationList, error) {
	c.mu.Lock()
	i := c.indexOfID(id)
	if i < 0 {
		c.mu.Unlock()
		return apitypes.NotificationList{}, ErrNotFound
	}
	c.dismissed[c.items[i].Key] = c.now().UTC()
	c.items = slices.Delete(c.items, i, i+1)
	c.saveLocked(ctx)
	list := c.listLocked()
	c.mu.Unlock()
	c.publish(apitypes.NotifyChangeDismissed, id, nil)
	return list, nil
}

// DismissAll removes every notification, remembers their keys for
// DismissedFor, and returns the empty list.
func (c *Center) DismissAll(ctx context.Context) (apitypes.NotificationList, error) {
	c.mu.Lock()
	changed := len(c.items) > 0
	now := c.now().UTC()
	for _, r := range c.items {
		c.dismissed[r.Key] = now
	}
	c.items = nil
	if changed {
		c.saveLocked(ctx)
	}
	list := c.listLocked()
	c.mu.Unlock()
	if changed {
		c.publish(apitypes.NotifyChangeDismissed, "", nil)
	}
	return list, nil
}

// listLocked returns the list, the newest first. The caller holds c.mu.
func (c *Center) listLocked() apitypes.NotificationList {
	out := apitypes.NotificationList{Notifications: make([]apitypes.NotificationEntry, 0, len(c.items))}
	for i := len(c.items) - 1; i >= 0; i-- {
		r := c.items[i]
		out.Notifications = append(out.Notifications, entryOf(r))
		if !r.Read {
			out.Unread++
		}
	}
	return out
}

// indexOfID returns the index of the notification with the ID, or -1.
func (c *Center) indexOfID(id string) int {
	return slices.IndexFunc(c.items, func(r record) bool { return r.ID == id })
}

// indexOfKey returns the index of the notification with the key, or -1.
func (c *Center) indexOfKey(key string) int {
	return slices.IndexFunc(c.items, func(r record) bool { return r.Key == key })
}

// newIDLocked returns a new ID such as "n-1a2b3c4d" that no notification
// in the list has. The caller holds c.mu.
func (c *Center) newIDLocked() (string, error) {
	for range 8 {
		var b [4]byte
		if _, err := io.ReadFull(c.rand, b[:]); err != nil {
			return "", err
		}
		id := "n-" + hex.EncodeToString(b[:])
		if c.indexOfID(id) < 0 {
			return id, nil
		}
	}
	return "", errors.New("eight random IDs were all taken")
}

// trimLocked applies the bounds of the list: dismissed keys older than
// DismissedFor leave, then the oldest dismissed keys beyond maxDismissed,
// then the notifications beyond MaxNotifications as evictLocked chooses.
// The caller holds c.mu.
func (c *Center) trimLocked() {
	now := c.now()
	for key, at := range c.dismissed {
		if now.Sub(at) >= DismissedFor {
			delete(c.dismissed, key)
		}
	}
	for len(c.dismissed) > maxDismissed {
		delete(c.dismissed, oldestKey(c.dismissed))
	}
	for len(c.items) > MaxNotifications {
		c.evictLocked()
	}
}

// evictLocked removes one notification: the oldest read one, or the
// oldest when none is read. The caller holds c.mu and the list is not
// empty.
func (c *Center) evictLocked() {
	i := slices.IndexFunc(c.items, func(r record) bool { return r.Read })
	if i < 0 {
		i = 0
	}
	c.items = slices.Delete(c.items, i, i+1)
}

// oldestKey returns the key that was dismissed first. Two keys of the same
// time go by key, so the choice does not depend on the order of a map.
func oldestKey(dismissed map[string]time.Time) string {
	oldest := ""
	for key, at := range dismissed {
		if oldest == "" || at.Before(dismissed[oldest]) || (at.Equal(dismissed[oldest]) && key < oldest) {
			oldest = key
		}
	}
	return oldest
}

// saveLocked applies the bounds and writes the file. While the file would
// be larger than maxFileBytes, notifications leave as evictLocked chooses,
// then dismissed keys, the oldest first. A write that fails is logged: the
// list in memory stays, and the next change writes it again. The caller
// holds c.mu.
func (c *Center) saveLocked(ctx context.Context) {
	c.trimLocked()
	data, err := c.encodeLocked()
	for err == nil && len(data) > maxFileBytes && (len(c.items) > 0 || len(c.dismissed) > 0) {
		if len(c.items) > 0 {
			c.evictLocked()
		} else {
			delete(c.dismissed, oldestKey(c.dismissed))
		}
		data, err = c.encodeLocked()
	}
	if err == nil {
		err = store.WriteFileAtomic(c.path, data, 0o600)
	}
	if err != nil {
		c.log.WarnContext(ctx, "the notifications were not saved; Spork keeps them until the next change",
			"file", c.path, "error", err.Error())
	}
}

// encodeLocked returns the file for the list, as store.WriteJSON writes a
// file: indented, with a final newline, and with no HTML escapes.
func (c *Center) encodeLocked() ([]byte, error) {
	items := c.items
	if items == nil {
		items = []record{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fileForm{Version: fileVersion, Notifications: items, Dismissed: c.dismissed}); err != nil {
		return nil, fmt.Errorf("encode the notifications: %w", err)
	}
	return buf.Bytes(), nil
}

// publish sends the event of a change. The caller does not hold c.mu.
// Events of two callers for the same key can arrive in either order, so a
// reader of the stream reads the list again when it connects.
func (c *Center) publish(change, id string, entry *apitypes.NotificationEntry) {
	if c.events == nil {
		return
	}
	c.events.Publish(apitypes.TopicNotification, apitypes.NotificationChange{Change: change, ID: id, Entry: entry})
}

// entryOf returns the wire form of a record. The severity, the target and
// the action come from the kind.
func entryOf(r record) apitypes.NotificationEntry {
	kind, _ := ruleOf(r.Kind)
	return apitypes.NotificationEntry{
		ID:        r.ID,
		Kind:      r.Kind,
		Severity:  kind.severity,
		Params:    cloneParams(r.Params),
		CreatedAt: r.Created,
		Read:      r.Read,
		Target:    kind.target,
		Action:    kind.action,
	}
}

// cloneParams returns a copy of the parameters that is never nil, so the
// wire form holds an object.
func cloneParams(params map[string]string) map[string]string {
	out := make(map[string]string, len(params))
	for k, v := range params {
		out[k] = v
	}
	return out
}

// readFile reads the file into f. A file larger than maxFileBytes or with
// another version is an error. A missing file gives an error that
// satisfies errors.Is(err, fs.ErrNotExist).
func readFile(path string, f *fileForm) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return fmt.Errorf("read the notifications: %w", err)
	}
	if len(data) > maxFileBytes {
		return fmt.Errorf("read the notifications: the file is larger than %d bytes", maxFileBytes)
	}
	if err := json.Unmarshal(data, f); err != nil {
		return fmt.Errorf("read the notifications: %w", err)
	}
	if f.Version != fileVersion {
		return fmt.Errorf("read the notifications: the file has the version %d, and this Spork reads the version %d",
			f.Version, fileVersion)
	}
	return nil
}
