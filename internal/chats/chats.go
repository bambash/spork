// Package chats keeps the conversations of the workbench Chat. One JSON file
// holds one conversation: its title, its messages, and the time and the
// revision of its last change. The daemon makes the IDs, checks each save, and
// sends an event with the ID of a change.
//
// A save names the revision that it read. A save with another revision is
// refused, so one browser does not overwrite a change of another. The store
// refuses a new conversation at MaxConversations. It never deletes a
// conversation by itself.
//
// The setting chat.keep_history turns the writes off. The package reads it
// through Options.Keep, so it does not import package config.
//
// The package keeps the text of a conversation in its files only. An error,
// a log line and an event hold no title, prompt, reply, thinking or
// instructions.
//
// The package imports store, events and api/apitypes, and nothing else from
// Spork.
package chats

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/store"
)

// fileVersion is the version of the form of a conversation file. A file with
// another version is not read.
const fileVersion = 1

// Options is what Open needs.
type Options struct {
	// Dir is the folder of the conversations: Layout.ChatsDir.
	Dir string
	// Keep reports the value of chat.keep_history. The daemon reads the
	// config file at each call. Nil means on.
	Keep func() (bool, error)
	// Events takes one event on apitypes.TopicChats for each change. Nil
	// sends none.
	Events events.Publisher
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Rand gives the random bytes of the IDs. Nil means crypto/rand.Reader.
	Rand io.Reader
	// Logger takes the warnings. Nil means slog.Default.
	Logger *slog.Logger
}

// entry is what the index keeps of one conversation. The messages stay in
// the file.
type entry struct {
	title     string
	model     string
	createdAt time.Time
	updatedAt time.Time
	revision  int
}

// Store keeps the conversations. It is safe for use by several goroutines.
type Store struct {
	dir    string
	keep   func() (bool, error)
	events events.Publisher
	now    func() time.Time
	rand   io.Reader
	log    *slog.Logger
	// open opens a conversation file for reading. Tests replace it to hold
	// a file.
	open openFunc

	mu sync.Mutex
	// loaded is true once the index holds the folder. A failed load is
	// tried again at the next call.
	loaded bool
	// entries is the index, by ID. Every key is an ID that validID accepts.
	entries map[string]entry
	// unread holds the IDs whose file could not be opened or read. Each call
	// that needs the index tries them again. No ID is in entries too.
	unread map[string]struct{}
}

// Open returns a store for the folder in opts. It reads nothing: the index
// loads at the first call.
func Open(opts Options) *Store {
	s := &Store{
		dir:    opts.Dir,
		keep:   opts.Keep,
		events: opts.Events,
		now:    opts.Now,
		rand:   opts.Rand,
		log:    opts.Logger,
		open:   openDisk,
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.rand == nil {
		s.rand = rand.Reader
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	return s
}

// List returns the conversations, the newest change first. With
// chat.keep_history off the list is empty.
func (s *Store) List(ctx context.Context) (apitypes.ConversationList, error) {
	keep, err := s.keepOn()
	if err != nil {
		return apitypes.ConversationList{}, err
	}
	list := apitypes.ConversationList{Chats: []apitypes.ConversationSummary{}, KeepHistory: keep}
	if !keep {
		return list, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(ctx); err != nil {
		return apitypes.ConversationList{}, err
	}
	for id, e := range s.entries {
		list.Chats = append(list.Chats, summaryOf(id, e))
	}
	slices.SortFunc(list.Chats, func(a, b apitypes.ConversationSummary) int {
		if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list, nil
}

// Get returns one conversation with its messages. It works with
// chat.keep_history off. An ID that names no conversation is a *Error with
// the code chat_not_found.
func (s *Store) Get(ctx context.Context, id string) (apitypes.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(ctx); err != nil {
		return apitypes.Conversation{}, err
	}
	if _, ok := s.lookupLocked(id); !ok {
		return apitypes.Conversation{}, notFound()
	}
	f, err := readFile(s.open, s.pathOf(id), id, true)
	if errors.Is(err, fs.ErrNotExist) {
		delete(s.entries, id)
		return apitypes.Conversation{}, notFound()
	}
	if err != nil {
		return apitypes.Conversation{}, fmt.Errorf("read conversation %s: %w", id, err)
	}
	return apitypes.Conversation{
		ID:        id,
		Title:     f.Title,
		Model:     f.Model,
		CreatedAt: f.CreatedAt,
		UpdatedAt: f.UpdatedAt,
		Revision:  f.Revision,
		Settings:  f.Settings,
		Messages:  copyMessages(f.Messages),
	}, nil
}

// Create makes a conversation and returns its summary. With
// chat.keep_history off it is refused with chat_history_off. At
// MaxConversations it is refused with chat_store_full, and no conversation
// is deleted to make room.
func (s *Store) Create(ctx context.Context, req apitypes.ConversationCreateRequest) (apitypes.ConversationSummary, error) {
	if err := s.writable(); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	if err := checkRequest(req.Title, req.Model, req.Settings, req.Messages); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	s.mu.Lock()
	sum, err := s.createLocked(ctx, req)
	s.mu.Unlock()
	if err != nil {
		return apitypes.ConversationSummary{}, err
	}
	s.publish(sum.ID)
	return sum, nil
}

// Replace replaces the title, the model, the settings and the messages of a
// conversation. Null settings keep the stored ones. The revision of req must
// be the current one, or the error is chat_revision_stale with the current
// revision in its detail. A file that is gone is not made again: the answer
// is chat_not_found.
func (s *Store) Replace(ctx context.Context, id string, req apitypes.ConversationSaveRequest) (apitypes.ConversationSummary, error) {
	if err := s.writable(); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	s.mu.Lock()
	sum, err := s.replaceLocked(ctx, id, req)
	s.mu.Unlock()
	if err != nil {
		return apitypes.ConversationSummary{}, err
	}
	s.publish(sum.ID)
	return sum, nil
}

// Delete removes one conversation. It works with chat.keep_history off.
func (s *Store) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	err := s.deleteLocked(ctx, id)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.publish(id)
	return nil
}

// DeleteAll removes every conversation file in the folder, also the ones
// that cannot be read, and the temporary files of the store. It works with
// chat.keep_history off. It goes on after a failure and returns the errors
// joined. It sends one event with an empty ID when a file was removed or an
// entry was dropped.
func (s *Store) DeleteAll(ctx context.Context) error {
	s.mu.Lock()
	changed, err := s.deleteAllLocked()
	s.mu.Unlock()
	if changed {
		s.publish("")
	}
	return err
}

// Stored returns the number of conversations in the store. It counts with
// chat.keep_history off too.
func (s *Store) Stored(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(ctx); err != nil {
		return 0, err
	}
	return len(s.entries), nil
}

// KeepChanged sends an event with an empty ID, so that an open page reads
// the list again after a change of chat.keep_history.
func (s *Store) KeepChanged() {
	s.publish("")
}

// Error is a refusal that the caller can act on. Its text holds no title and
// no text of a conversation.
type Error struct {
	// Code is one of the codes of package apitypes, such as
	// apitypes.CodeChatStoreFull.
	Code string
	// Message is for people. It holds no title and no text.
	Message string
	// Detail holds the values that belong to the code.
	Detail map[string]any
}

// Error returns the message.
func (e *Error) Error() string { return e.Message }

// keepOn reports the value of chat.keep_history. A read that fails is an
// error: the store does not guess the setting.
func (s *Store) keepOn() (bool, error) {
	if s.keep == nil {
		return true, nil
	}
	on, err := s.keep()
	if err != nil {
		return false, fmt.Errorf("read chat.keep_history: %w", err)
	}
	return on, nil
}

// writable returns the refusal of a write when chat.keep_history is off.
func (s *Store) writable() error {
	on, err := s.keepOn()
	if err != nil {
		return err
	}
	if !on {
		return &Error{Code: apitypes.CodeChatHistoryOff, Message: msgHistoryOff}
	}
	return nil
}

// createLocked makes the conversation. The caller holds s.mu.
func (s *Store) createLocked(ctx context.Context, req apitypes.ConversationCreateRequest) (apitypes.ConversationSummary, error) {
	if err := s.loadLocked(ctx); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	// A file that cannot be read now is still a conversation, so it counts.
	if len(s.entries)+len(s.unread) >= MaxConversations {
		return apitypes.ConversationSummary{}, &Error{
			Code:    apitypes.CodeChatStoreFull,
			Message: msgStoreFull,
			Detail:  map[string]any{"limit": MaxConversations},
		}
	}
	id, err := s.newIDLocked()
	if err != nil {
		return apitypes.ConversationSummary{}, fmt.Errorf("make the ID of a conversation: %w", err)
	}
	now := s.now().UTC().Round(0)
	f := fileForm{
		header: header{
			Version:   fileVersion,
			ID:        id,
			Title:     req.Title,
			Model:     req.Model,
			CreatedAt: now,
			UpdatedAt: now,
			Revision:  1,
		},
		Settings: settingsOf(req.Settings),
		Messages: copyMessages(req.Messages),
	}
	if err := s.writeLocked(f); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	e := entryOf(f)
	s.entries[id] = e
	return summaryOf(id, e), nil
}

// replaceLocked saves a conversation. The caller holds s.mu.
func (s *Store) replaceLocked(ctx context.Context, id string, req apitypes.ConversationSaveRequest) (apitypes.ConversationSummary, error) {
	if err := s.loadLocked(ctx); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	e, ok := s.lookupLocked(id)
	if !ok {
		return apitypes.ConversationSummary{}, notFound()
	}
	if err := checkRequest(req.Title, req.Model, req.Settings, req.Messages); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	if req.Revision != e.revision {
		return apitypes.ConversationSummary{}, &Error{
			Code:    apitypes.CodeChatRevisionStale,
			Message: msgStale,
			Detail:  map[string]any{"revision": e.revision},
		}
	}
	// A save must not bring back a conversation that was deleted outside
	// the store. The file is the truth, so a missing file ends the entry.
	if _, err := os.Lstat(s.pathOf(id)); errors.Is(err, fs.ErrNotExist) {
		delete(s.entries, id)
		return apitypes.ConversationSummary{}, notFound()
	}
	settings, err := s.settingsForSaveLocked(id, req.Settings)
	if err != nil {
		return apitypes.ConversationSummary{}, err
	}
	now := s.now().UTC().Round(0)
	f := fileForm{
		header: header{
			Version:   fileVersion,
			ID:        id,
			Title:     req.Title,
			Model:     req.Model,
			CreatedAt: e.createdAt,
			UpdatedAt: now,
			Revision:  e.revision + 1,
		},
		Settings: settings,
		Messages: copyMessages(req.Messages),
	}
	if err := s.writeLocked(f); err != nil {
		return apitypes.ConversationSummary{}, err
	}
	next := entryOf(f)
	s.entries[id] = next
	return summaryOf(id, next), nil
}

// settingsForSaveLocked returns the settings that a save writes. Null settings
// keep the stored ones, which it reads from the file. The caller holds s.mu
// and has checked the entry.
func (s *Store) settingsForSaveLocked(id string, in *apitypes.ConversationSettings) (apitypes.ConversationSettings, error) {
	if in != nil {
		return *in, nil
	}
	f, err := readFile(s.open, s.pathOf(id), id, true)
	if errors.Is(err, fs.ErrNotExist) {
		delete(s.entries, id)
		return apitypes.ConversationSettings{}, notFound()
	}
	if err != nil {
		return apitypes.ConversationSettings{}, fmt.Errorf("read conversation %s: %w", id, err)
	}
	return f.Settings, nil
}

// settingsOf returns the settings of a request, or empty settings for null.
func settingsOf(in *apitypes.ConversationSettings) apitypes.ConversationSettings {
	if in == nil {
		return apitypes.ConversationSettings{}
	}
	return *in
}

// deleteLocked removes one conversation file and its index entry. The caller
// holds s.mu.
func (s *Store) deleteLocked(ctx context.Context, id string) error {
	if err := s.loadLocked(ctx); err != nil {
		return err
	}
	if _, ok := s.lookupLocked(id); !ok {
		return notFound()
	}
	if err := os.Remove(s.pathOf(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete conversation %s: %w", id, err)
	}
	delete(s.entries, id)
	return nil
}

// deleteAllLocked removes every conversation file. After a pass with no
// error it also drops the entries that have no file. It reports whether a
// file was removed or an entry was dropped. The caller holds s.mu.
func (s *Store) deleteAllLocked() (bool, error) {
	known := len(s.entries)
	dirEntries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		clear(s.entries)
		clear(s.unread)
		return known > 0, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the conversations folder: %w", err)
	}
	var errs []error
	removed := false
	for _, de := range dirEntries {
		id, ok := strings.CutSuffix(de.Name(), ".json")
		if !ok || !validID(id) || !de.Type().IsRegular() {
			continue
		}
		err := os.Remove(s.pathOf(id))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("delete conversation %s: %w", id, err))
			continue
		}
		removed = removed || err == nil
		delete(s.entries, id)
		delete(s.unread, id)
	}
	if _, err := store.RemoveStaleTemp(s.dir, 0); err != nil {
		errs = append(errs, fmt.Errorf("remove temporary files of conversations: %w", err))
	}
	if len(errs) == 0 {
		clear(s.entries)
		clear(s.unread)
	}
	return removed || len(s.entries) < known, errors.Join(errs...)
}

// loadLocked fills the index from the folder at the first call. A later call
// tries only the files that could not be opened or read. The caller holds
// s.mu.
func (s *Store) loadLocked(ctx context.Context) error {
	if !s.loaded {
		return s.scanLocked(ctx)
	}
	for id := range s.unread {
		s.indexLocked(ctx, id)
	}
	return nil
}

// scanLocked reads the folder into a new index. A missing folder is an empty
// store. The caller holds s.mu.
func (s *Store) scanLocked(ctx context.Context) error {
	dirEntries, err := os.ReadDir(s.dir)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return fmt.Errorf("read the conversations folder: %w", err)
	}
	s.entries = map[string]entry{}
	s.unread = map[string]struct{}{}
	s.loaded = true
	if !missing {
		// A temporary file of an interrupted save holds text. An hour is
		// long enough for a save that runs.
		if _, err := store.RemoveStaleTemp(s.dir, time.Hour); err != nil {
			s.log.WarnContext(ctx, "a temporary file of a conversation was not removed", "error", err.Error())
		}
	}
	// A missing folder gives no entries.
	for _, de := range dirEntries {
		id, ok := strings.CutSuffix(de.Name(), ".json")
		if !ok || !validID(id) || !de.Type().IsRegular() {
			continue
		}
		s.indexLocked(ctx, id)
	}
	return nil
}

// indexLocked reads the header of one file into the index. A file that
// cannot be opened or read goes to s.unread and is logged once. A file with
// bad content stays on the disk, is logged with its reason, and is not
// listed. A file that is gone is no conversation. The caller holds s.mu.
func (s *Store) indexLocked(ctx context.Context, id string) {
	f, err := readFile(s.open, s.pathOf(id), id, false)
	if isHeld(err) {
		if _, known := s.unread[id]; !known {
			s.unread[id] = struct{}{}
			s.log.WarnContext(ctx, "a conversation file is not listed until it can be read",
				"file", id+".json", "reason", err.Error())
		}
		return
	}
	delete(s.unread, id)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		s.log.WarnContext(ctx, "a conversation file is not listed and stays on the disk",
			"file", id+".json", "reason", err.Error())
		return
	}
	s.entries[id] = entryOf(f)
}

// lookupLocked returns the index entry of an ID that validID accepts. The
// caller holds s.mu and has loaded the index.
func (s *Store) lookupLocked(id string) (entry, bool) {
	if !validID(id) {
		return entry{}, false
	}
	e, ok := s.entries[id]
	return e, ok
}

// writeLocked writes the file of a conversation. A failed write leaves the
// index and the old file as they were. The caller holds s.mu.
func (s *Store) writeLocked(f fileForm) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("make the conversations folder: %w", err)
	}
	if err := store.WriteSecretJSON(s.pathOf(f.ID), f); err != nil {
		return fmt.Errorf("write conversation %s: %w", f.ID, err)
	}
	return nil
}

// newIDLocked returns an ID that the index and the folder do not hold. The
// caller holds s.mu.
func (s *Store) newIDLocked() (string, error) {
	for range 8 {
		var b [8]byte
		if _, err := io.ReadFull(s.rand, b[:]); err != nil {
			return "", fmt.Errorf("read random bytes: %w", err)
		}
		id := "c-" + hex.EncodeToString(b[:])
		if _, taken := s.entries[id]; taken {
			continue
		}
		if _, err := os.Lstat(s.pathOf(id)); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return id, nil
	}
	return "", errors.New("eight random IDs were all taken")
}

// pathOf returns the file of a conversation. The ID must pass validID, so
// the path is a direct child of the folder.
func (s *Store) pathOf(id string) string {
	return filepath.Join(s.dir, id+".json")
}

// publish sends the event of a change. The caller does not hold s.mu.
func (s *Store) publish(id string) {
	if s.events == nil {
		return
	}
	s.events.Publish(apitypes.TopicChats, apitypes.ConversationChange{ID: id})
}

// notFound returns the refusal of an ID that names no conversation.
func notFound() error {
	return &Error{Code: apitypes.CodeChatNotFound, Message: msgNotFound}
}

// summaryOf returns the wire form of an index entry.
func summaryOf(id string, e entry) apitypes.ConversationSummary {
	return apitypes.ConversationSummary{
		ID:        id,
		Title:     e.title,
		Model:     e.model,
		CreatedAt: e.createdAt,
		UpdatedAt: e.updatedAt,
		Revision:  e.revision,
	}
}

// entryOf returns the index entry of a file.
func entryOf(f fileForm) entry {
	return entry{
		title:     f.Title,
		model:     f.Model,
		createdAt: f.CreatedAt,
		updatedAt: f.UpdatedAt,
		revision:  f.Revision,
	}
}

// copyMessages returns a copy of the messages. It is never nil, so the wire
// form holds a list.
func copyMessages(in []apitypes.ConversationMessage) []apitypes.ConversationMessage {
	out := make([]apitypes.ConversationMessage, len(in))
	copy(out, in)
	return out
}
