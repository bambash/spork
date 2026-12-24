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
// that cannot be read keeps the changes in memory. They join the file when a
// read succeeds, and the file is written then. A damaged file is moved aside.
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
	"log/slog"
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
	case apitypes.NotifyKindEngineFault:
		return rule{
			severity: apitypes.NotifySeverityProblem,
			target:   apitypes.NotifyTargetServe,
			params:   []string{apitypes.NotifyParamModelName},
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
	case apitypes.NotifyKindPrepFinished:
		return rule{
			severity: apitypes.NotifySeverityInfo,
			target:   apitypes.NotifyTargetModels,
			params:   []string{apitypes.NotifyParamOutput},
		}, true
	case apitypes.NotifyKindPrepFailed:
		return rule{
			severity: apitypes.NotifySeverityProblem,
			target:   apitypes.NotifyTargetModels,
			params:   []string{apitypes.NotifyParamSource, apitypes.NotifyParamCode, apitypes.NotifyParamMessage},
		}, true
	case apitypes.NotifyKindPrepInterrupted:
		return rule{
			severity: apitypes.NotifySeverityWarning,
			target:   apitypes.NotifyTargetModels,
			params:   []string{apitypes.NotifyParamSource},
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
//
// Two locks guard it. writeMu serializes the changes: a change holds it for
// its read of the file, its change of the list, and its write. mu guards the
// list and is held for memory only, never while the file is read or written.
// The order is writeMu, then the lock of the file, then mu, which the read
// takes inside the decode function. A reader takes mu only, so a list never
// waits for a write. A List that settles the file writes the merged list
// itself, so a List can write, but it never waits for a change.
type Center struct {
	file   *store.File
	events events.Publisher
	now    func() time.Time
	rand   io.Reader
	log    *slog.Logger

	writeMu sync.Mutex
	// reloaded says that a read of the file settled with its content during the
	// change, so the list may differ in any entry. unlockWrite sends the event.
	reloaded bool

	mu sync.Mutex
	// items are the notifications, the oldest first.
	items []record
	// dismissed holds the key of each dismissed notification with the time
	// of the dismissal.
	dismissed map[string]time.Time

	// The resolves that were made while the file was not read, for the join.
	// The join drops the file's notices and dismissals that they name. A notice
	// raised after the resolve is in memory, and it stays. Each set holds a
	// name once, so a repeated resolve adds nothing. Past a bound, a new name
	// is not kept and its flag is set: heldNamesFull for the keys and the
	// prefixes, heldPredsFull for the predicates. The other bound still keeps
	// its names. A notice that such a resolve withdrew may then show again
	// after the read. A dismissal in the file that such a resolve should have
	// dropped also stays, so it still hides a notice of that key for the rest
	// of its period.
	heldKeys      map[string]struct{}
	heldPrefixes  map[string]struct{}
	heldPreds     []func(key string) bool
	heldNamesFull bool
	heldPredsFull bool
}

// heldKind says what a resolve names: one key, a prefix, or a predicate of a
// source.
type heldKind int

const (
	heldKey heldKind = iota
	heldPrefix
	heldPredicate
)

// heldName is a resolve, as the join needs it. match is set for a predicate.
type heldName struct {
	kind  heldKind
	name  string
	match func(key string) bool
}

const (
	// maxHeldNames is the most distinct keys and prefixes that a file that was
	// not read keeps for its join.
	maxHeldNames = maxDismissed
	// maxHeldPredicates is the most predicates of the sources that a file that
	// was not read keeps for its join.
	maxHeldPredicates = 100
)

// Open reads the file at opts.Path. A missing file gives an empty list. A
// damaged file is moved aside, and the list starts empty. A file that cannot
// be read keeps the list in memory until a later read succeeds, and nothing
// is written before that. A record that does not fit its kind, or repeats an
// ID or a key, is dropped, and the log gives the number.
func Open(opts Options) *Center {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	file := store.NewFile(opts.Path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: maxFileBytes, Now: now})
	opts.Now = now
	return openWith(file, opts)
}

// openWith reads the file once. Open calls it with the file of the list, and a
// test calls it with a file that fails its read.
func openWith(file *store.File, opts Options) *Center {
	c := &Center{
		file:      file,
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
	err := file.Read(c.adopt)
	logRead(c.log, file, err, false)
	return c
}

// adopt joins the content of the file with the list. It runs under the lock
// of the file, so the list holds the content before the file counts as read.
// A file that does not decode returns its error, and the list is not changed.
func (c *Center) adopt(data []byte) error {
	f, err := decodeFile(data)
	if err != nil {
		return err
	}
	c.mu.Lock()
	dropped := c.joinLocked(f)
	c.mu.Unlock()
	if dropped > 0 {
		c.log.Warn("the notifications hold entries that Spork does not use", "file", c.file.Name(), "dropped", dropped)
	}
	return nil
}

// decodeFile decodes the file. A file that is not JSON, or has another
// version, is an error, and its content is not returned.
func decodeFile(data []byte) (fileForm, error) {
	var f fileForm
	if err := json.Unmarshal(data, &f); err != nil {
		return fileForm{}, fmt.Errorf("read the notifications: %w", err)
	}
	if f.Version != fileVersion {
		return fileForm{}, fmt.Errorf("read the notifications: the file has the version %d, and this Spork reads the version %d",
			f.Version, fileVersion)
	}
	return f, nil
}

// joinLocked joins what the file holds with the list. A key that a resolve named
// while the file was not read leaves the file's content. A dismissed key joins
// with the later of its two times. A notification of the file joins unless its
// ID or its key is in the list, or its key was dismissed at or after the time
// that the notification was made. A notification in the list leaves when the
// file dismissed its key, unless it was made DismissedFor or more after the
// dismissal. A notice in memory is newer than the file, so a time before the
// dismissal means that the clock moved back. It returns how many records of
// the file are not used. The caller holds mu.
func (c *Center) joinLocked(f fileForm) int {
	items, dropped := validRecords(f.Notifications)
	now := c.now()
	for key, at := range f.Dismissed {
		if key == "" || len(key) > MaxKeyBytes || c.heldMatchLocked(key) {
			continue
		}
		// A time after now would keep the key away for longer than
		// DismissedFor, so it counts from now.
		if at.After(now) {
			at = now
		}
		if old, ok := c.dismissed[key]; !ok || at.After(old) {
			c.dismissed[key] = at
		}
	}
	for _, r := range items {
		if c.heldMatchLocked(r.Key) || c.indexOfID(r.ID) >= 0 || c.indexOfKey(r.Key) >= 0 {
			continue
		}
		if at, ok := c.dismissed[r.Key]; ok && !r.Created.After(at) {
			continue
		}
		c.items = append(c.items, r)
	}
	c.items = slices.DeleteFunc(c.items, func(r record) bool {
		at, ok := c.dismissed[r.Key]
		return ok && r.Created.Sub(at) < DismissedFor
	})
	c.clearHeldLocked()
	slices.SortStableFunc(c.items, func(a, b record) int { return a.Created.Compare(b.Created) })
	c.trimLocked()
	return dropped
}

// heldMatchLocked reports whether a resolve made while the file was not read
// names the key. The caller holds mu.
func (c *Center) heldMatchLocked(key string) bool {
	if _, ok := c.heldKeys[key]; ok {
		return true
	}
	for prefix := range c.heldPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	for _, match := range c.heldPreds {
		if match(key) {
			return true
		}
	}
	return false
}

// holdLocked keeps a resolve made while the file was not read, for the join. A
// name that is kept already adds nothing. Past a bound, the name is not kept
// and the flag of that bound is set, with one warning for each bound. The
// caller holds mu.
func (c *Center) holdLocked(h heldName) {
	switch h.kind {
	case heldKey:
		if _, ok := c.heldKeys[h.name]; ok {
			return
		}
		if len(c.heldKeys)+len(c.heldPrefixes) >= maxHeldNames {
			c.fullLocked(&c.heldNamesFull, "names")
			return
		}
		if c.heldKeys == nil {
			c.heldKeys = map[string]struct{}{}
		}
		c.heldKeys[h.name] = struct{}{}
	case heldPrefix:
		if _, ok := c.heldPrefixes[h.name]; ok {
			return
		}
		if len(c.heldKeys)+len(c.heldPrefixes) >= maxHeldNames {
			c.fullLocked(&c.heldNamesFull, "names")
			return
		}
		if c.heldPrefixes == nil {
			c.heldPrefixes = map[string]struct{}{}
		}
		c.heldPrefixes[h.name] = struct{}{}
	case heldPredicate:
		if len(c.heldPreds) >= maxHeldPredicates {
			c.fullLocked(&c.heldPredsFull, "predicates")
			return
		}
		c.heldPreds = append(c.heldPreds, h.match)
	}
}

// fullLocked sets the flag of a bound and writes its one warning. It returns
// when the flag is set already. The warning holds no key text: the count is
// the only detail, and bound names the bound that is full. The caller holds mu.
func (c *Center) fullLocked(flag *bool, bound string) {
	if *flag {
		return
	}
	*flag = true
	c.log.Warn("the resolves of a notification file that cannot be read outgrew their bound; a withdrawn notice may show again after the read",
		"file", c.file.Name(), "held", len(c.heldKeys)+len(c.heldPrefixes)+len(c.heldPreds), "bound", bound)
}

// clearHeldLocked forgets the resolves that were kept for the join, and the
// flags of both bounds. The caller holds mu.
func (c *Center) clearHeldLocked() {
	c.heldKeys, c.heldPrefixes, c.heldPreds = nil, nil, nil
	c.heldNamesFull, c.heldPredsFull = false, false
}

// validRecords keeps the records that fit their kind and repeat neither an
// ID nor a key. It returns them and how many it dropped.
func validRecords(list []record) ([]record, int) {
	ids, keys := map[string]bool{}, map[string]bool{}
	var out []record
	dropped := 0
	for _, r := range list {
		if r.ID == "" || ids[r.ID] || keys[r.Key] || check(Notice{Kind: r.Kind, Key: r.Key, Params: r.Params}) != nil {
			dropped++
			continue
		}
		ids[r.ID], keys[r.Key] = true, true
		out = append(out, r)
	}
	return out, dropped
}

// settleLocked tries to read the file again while it is not read. When the
// read settles, the list is written with what the file held. It returns at
// once when the file is read, and when the last try was less than a second
// ago. The caller holds writeMu.
func (c *Center) settleLocked(ctx context.Context) {
	if c.file.Unread() == nil {
		return
	}
	settled, err := c.file.Retry(c.adopt)
	if !settled {
		return
	}
	// The join has run inside the read when the file had content. A missing or
	// damaged file has nothing to drop, so the kept resolves end here.
	c.mu.Lock()
	c.clearHeldLocked()
	c.mu.Unlock()
	if err == nil {
		c.reloaded = true
	}
	logRead(c.log, c.file, err, true)
	c.saveLocked(ctx)
}

// unlockWrite ends a change. When the change joined the file with the list, it
// sends one event after the lock is free, and before the event of the change.
// The caller does not hold mu.
func (c *Center) unlockWrite() {
	reloaded := c.reloaded
	c.reloaded = false
	c.writeMu.Unlock()
	if reloaded {
		c.publish(apitypes.NotifyChangeReloaded, "", nil)
	}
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
	entry, added, id, err := c.raise(ctx, n)
	if err != nil || added == nil {
		return entry, false, err
	}
	c.publish(apitypes.NotifyChangeRaised, id, added)
	return entry, true, nil
}

// raise makes the change of Raise. It returns the notification, the record
// that was added (nil when there is none), and the ID.
func (c *Center) raise(ctx context.Context, n Notice) (apitypes.NotificationEntry, *apitypes.NotificationEntry, string, error) {
	c.writeMu.Lock()
	defer c.unlockWrite()
	c.settleLocked(ctx)
	c.mu.Lock()
	if i := c.indexOfKey(n.Key); i >= 0 {
		entry := entryOf(c.items[i])
		c.mu.Unlock()
		return entry, nil, "", nil
	}
	now := c.now()
	if at, ok := c.dismissed[n.Key]; ok && now.Sub(at) < DismissedFor {
		c.mu.Unlock()
		return apitypes.NotificationEntry{}, nil, "", nil
	}
	delete(c.dismissed, n.Key)
	id, err := c.newIDLocked()
	if err != nil {
		c.mu.Unlock()
		return apitypes.NotificationEntry{}, nil, "", fmt.Errorf("make the ID of a notification: %w", err)
	}
	r := record{ID: id, Key: n.Key, Kind: n.Kind, Params: cloneParams(n.Params), Created: now.UTC()}
	c.items = append(c.items, r)
	c.mu.Unlock()
	c.saveLocked(ctx)
	entry := entryOf(r)
	published := entryOf(r)
	return entry, &published, id, nil
}

// Resolve removes the notification with the key, because its fact is no
// longer true. It also forgets that the owner dismissed the key, so the same
// failure shows again when it happens again. A key that is neither in the
// list nor dismissed changes nothing.
func (c *Center) Resolve(ctx context.Context, key string) {
	c.resolveHeld(ctx, func(k string) bool { return k == key }, heldName{kind: heldKey, name: key})
}

// ResolvePrefix removes every notification whose key starts with prefix, and
// forgets every dismissed key with the prefix, as Resolve does. An empty
// prefix changes nothing.
func (c *Center) ResolvePrefix(ctx context.Context, prefix string) {
	if prefix == "" {
		return
	}
	c.resolveHeld(ctx, func(k string) bool { return strings.HasPrefix(k, prefix) }, heldName{kind: heldPrefix, name: prefix})
}

// resolve is resolveHeld for a predicate of a source.
func (c *Center) resolve(ctx context.Context, match func(key string) bool) {
	c.resolveHeld(ctx, match, heldName{kind: heldPredicate, match: match})
}

// resolveHeld removes the notifications whose key matches and forgets the
// dismissed keys that match. While the file is not read, h is kept for the join,
// so the file's notices and dismissals for it do not come back. It writes the
// file when either changed, and sends one resolved event for each removed
// notification.
func (c *Center) resolveHeld(ctx context.Context, match func(key string) bool, h heldName) {
	gone, _ := c.resolveLocked(ctx, match, h)
	for _, id := range gone {
		c.publish(apitypes.NotifyChangeResolved, id, nil)
	}
}

// resolveLocked makes the change of resolve. It returns the IDs that it
// removed and whether it changed anything.
func (c *Center) resolveLocked(ctx context.Context, match func(key string) bool, h heldName) ([]string, bool) {
	c.writeMu.Lock()
	defer c.unlockWrite()
	c.settleLocked(ctx)
	unread := c.file.Unread() != nil
	c.mu.Lock()
	if unread {
		c.holdLocked(h)
	}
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
	changed := len(gone) > 0 || forgot
	if changed {
		c.items = kept
	}
	c.mu.Unlock()
	if changed {
		c.saveLocked(ctx)
	}
	return gone, changed
}

// List returns the notifications, the newest first, with the number of
// unread ones. When no change is in progress, it tries to read a file that is
// not read. A read that settles writes the merged list, so List can write the
// file. It never waits: when a change holds the lock, List shows the list in
// memory.
func (c *Center) List(ctx context.Context) apitypes.NotificationList {
	if c.writeMu.TryLock() {
		c.settleLocked(ctx)
		c.unlockWrite()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listLocked()
}

// MarkRead marks the notification with the ID as read and returns the
// list. An ID that names no notification is ErrNotFound.
func (c *Center) MarkRead(ctx context.Context, id string) (apitypes.NotificationList, error) {
	list, changed, err := c.markRead(ctx, id)
	if err != nil {
		return apitypes.NotificationList{}, err
	}
	if changed {
		c.publish(apitypes.NotifyChangeRead, id, nil)
	}
	return list, nil
}

// markRead makes the change of MarkRead.
func (c *Center) markRead(ctx context.Context, id string) (apitypes.NotificationList, bool, error) {
	c.writeMu.Lock()
	defer c.unlockWrite()
	c.settleLocked(ctx)
	c.mu.Lock()
	i := c.indexOfID(id)
	if i < 0 {
		c.mu.Unlock()
		return apitypes.NotificationList{}, false, ErrNotFound
	}
	changed := !c.items[i].Read
	if changed {
		c.items[i].Read = true
	}
	list := c.listLocked()
	c.mu.Unlock()
	if changed {
		c.saveLocked(ctx)
	}
	return list, changed, nil
}

// MarkAllRead marks every notification as read and returns the list.
func (c *Center) MarkAllRead(ctx context.Context) (apitypes.NotificationList, error) {
	list, changed := c.markAllRead(ctx)
	if changed {
		c.publish(apitypes.NotifyChangeRead, "", nil)
	}
	return list, nil
}

// markAllRead makes the change of MarkAllRead.
func (c *Center) markAllRead(ctx context.Context) (apitypes.NotificationList, bool) {
	c.writeMu.Lock()
	defer c.unlockWrite()
	c.settleLocked(ctx)
	c.mu.Lock()
	changed := false
	for i := range c.items {
		if !c.items[i].Read {
			c.items[i].Read = true
			changed = true
		}
	}
	list := c.listLocked()
	c.mu.Unlock()
	if changed {
		c.saveLocked(ctx)
	}
	return list, changed
}

// Dismiss removes the notification with the ID, remembers its key for
// DismissedFor, and returns the list. An ID that names no notification is
// ErrNotFound.
func (c *Center) Dismiss(ctx context.Context, id string) (apitypes.NotificationList, error) {
	list, err := c.dismiss(ctx, id)
	if err != nil {
		return apitypes.NotificationList{}, err
	}
	c.publish(apitypes.NotifyChangeDismissed, id, nil)
	return list, nil
}

// dismiss makes the change of Dismiss.
func (c *Center) dismiss(ctx context.Context, id string) (apitypes.NotificationList, error) {
	c.writeMu.Lock()
	defer c.unlockWrite()
	c.settleLocked(ctx)
	c.mu.Lock()
	i := c.indexOfID(id)
	if i < 0 {
		c.mu.Unlock()
		return apitypes.NotificationList{}, ErrNotFound
	}
	c.dismissed[c.items[i].Key] = c.now().UTC()
	c.items = slices.Delete(c.items, i, i+1)
	list := c.listLocked()
	c.mu.Unlock()
	c.saveLocked(ctx)
	return list, nil
}

// DismissAll removes every notification, remembers their keys for
// DismissedFor, and returns the empty list.
func (c *Center) DismissAll(ctx context.Context) (apitypes.NotificationList, error) {
	list, changed := c.dismissAll(ctx)
	if changed {
		c.publish(apitypes.NotifyChangeDismissed, "", nil)
	}
	return list, nil
}

// dismissAll makes the change of DismissAll.
func (c *Center) dismissAll(ctx context.Context) (apitypes.NotificationList, bool) {
	c.writeMu.Lock()
	defer c.unlockWrite()
	c.settleLocked(ctx)
	c.mu.Lock()
	changed := len(c.items) > 0
	now := c.now().UTC()
	for _, r := range c.items {
		c.dismissed[r.Key] = now
	}
	c.items = nil
	list := c.listLocked()
	c.mu.Unlock()
	if changed {
		c.saveLocked(ctx)
	}
	return list, changed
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

// indexOfID returns the index of the notification with the ID, or -1. The
// caller holds c.mu.
func (c *Center) indexOfID(id string) int {
	return slices.IndexFunc(c.items, func(r record) bool { return r.ID == id })
}

// indexOfKey returns the index of the notification with the key, or -1. The
// caller holds c.mu.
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

// saveLocked applies the bounds and writes the file. While the file would be
// larger than maxFileBytes, notifications leave as evictLocked chooses, then
// dismissed keys, the oldest first. A file that is not read is not written:
// the list stays in memory, and it joins the file when a read succeeds. A
// write that fails is logged: the list in memory stays, and the next change
// writes it again. The caller holds writeMu, and not mu.
func (c *Center) saveLocked(ctx context.Context) {
	c.mu.Lock()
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
	c.mu.Unlock()
	if err == nil {
		err = c.file.Save(func(path string) error { return store.WriteFileAtomic(path, data, 0o600) })
	}
	if err == nil {
		return
	}
	var unread *store.NotReadError
	if errors.As(err, &unread) {
		// The warning came at the read. Nothing is lost: the list is in memory.
		return
	}
	c.log.WarnContext(ctx, "the notifications were not saved; Spork keeps them until the next change",
		"file", c.file.Name(), "error", err.Error())
}

// encodeLocked returns the file for the list, as store.WriteJSON writes a
// file: indented, with a final newline, and with no HTML escapes. The caller
// holds mu.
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

// publish sends the event of a change. The caller does not hold a lock.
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

// logRead writes the line of a read of the file: a warning when the file was
// not read or was damaged, and an information line when a later read
// succeeded. A read that found no file, and a first read that succeeded, write
// nothing.
func logRead(log *slog.Logger, file *store.File, err error, again bool) {
	var unread *store.NotReadError
	var damaged *store.DamagedError
	switch {
	case errors.As(err, &unread):
		log.Warn("the notification file cannot be read, so Spork changes nothing in the file until it can",
			"file", file.Name(), "error", unread.Err.Error())
	case errors.As(err, &damaged):
		log.Warn("the notification file is damaged, so it was moved aside and starts empty",
			"file", file.Name(), "moved_to", damaged.MovedTo, "error", damaged.Err.Error())
	case err == nil && again:
		log.Info("the notification file can be read now", "file", file.Name())
	}
}
