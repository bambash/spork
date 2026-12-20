package models

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/store"
)

const (
	// MaxUseEntries is the most models that the record of use keeps. The
	// models with the oldest use leave first.
	MaxUseEntries = 1000
	// useFlushEvery is the longest time that a later use of a model that the
	// record knows stays in memory only. A model that serves sends a use
	// each second, so the record does not write each one.
	useFlushEvery = time.Minute
)

// useFile is the record of use on disk.
type useFile struct {
	// Uses holds the last use of each model, by model ID, in UTC.
	Uses map[string]time.Time `json:"uses"`
}

// UseLog keeps the time of the last use of each model, by model ID, in a
// small JSON file. A use is the time when an instance of the model became
// ready, its last request, or its end. UseLog is safe for concurrent use.
type UseLog struct {
	path string
	now  func() time.Time
	log  *slog.Logger
	// limit is the most entries. Tests lower it.
	limit int

	mu   sync.Mutex
	uses map[string]time.Time
	// dirty says that uses holds a change that the file does not.
	dirty bool
	// written is when the file was last written.
	written time.Time
}

// OpenUseLog reads the record of use at path. A missing file gives an empty
// record. A file that cannot be read is logged, the record starts empty,
// and the next write replaces the file. A nil now means time.Now, and a nil
// log means slog.Default.
func OpenUseLog(path string, now func() time.Time, log *slog.Logger) *UseLog {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	u := &UseLog{path: path, now: now, log: log, limit: MaxUseEntries, uses: map[string]time.Time{}}
	var f useFile
	if err := store.ReadJSON(path, &f); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn("the record of model use cannot be read, so it starts again", "error", err)
	}
	for id, at := range f.Uses {
		if id != "" && !at.IsZero() {
			u.uses[id] = at.UTC()
		}
	}
	u.trimLocked()
	u.written = now()
	return u
}

// Note records a use of the model with the ID id at the time at, when it is
// later than the use that the record holds. It writes the file at once when
// flush is set or when the model is new to the record, and otherwise when
// the last write is useFlushEvery old. A use that is not written waits for
// a later Note or for Flush.
func (u *UseLog) Note(id string, at time.Time, flush bool) error {
	if id == "" || at.IsZero() {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	old, known := u.uses[id]
	if known && !at.After(old) {
		if flush && u.dirty {
			return u.writeLocked()
		}
		return nil
	}
	u.uses[id] = at.UTC()
	u.dirty = true
	u.trimLocked()
	if flush || !known || u.now().Sub(u.written) >= useFlushEvery {
		return u.writeLocked()
	}
	return nil
}

// Flush writes the uses that wait in memory.
func (u *UseLog) Flush() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.dirty {
		return nil
	}
	return u.writeLocked()
}

// Last returns a copy of the record: the last use of each model, by model
// ID.
func (u *UseLog) Last() map[string]time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	return maps.Clone(u.uses)
}

// writeLocked writes the file. The caller holds the mutex.
func (u *UseLog) writeLocked() error {
	if err := store.WriteJSON(u.path, useFile{Uses: u.uses}, 0o600); err != nil {
		return fmt.Errorf("write the record of model use: %w", err)
	}
	u.dirty = false
	u.written = u.now()
	return nil
}

// trimLocked drops the entries with the oldest use beyond the limit. The
// caller holds the mutex.
func (u *UseLog) trimLocked() {
	if len(u.uses) <= u.limit {
		return
	}
	ids := slices.Collect(maps.Keys(u.uses))
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(u.uses[a].Compare(u.uses[b]), strings.Compare(a, b))
	})
	for _, id := range ids[:len(ids)-u.limit] {
		delete(u.uses, id)
	}
}
