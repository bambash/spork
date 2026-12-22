package models

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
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
//
// A file that cannot be read keeps the uses in memory: a write waits until a
// read succeeds, and then the later time of each model wins. A damaged file is
// replaced by the next write.
type UseLog struct {
	file *store.File
	now  func() time.Time
	log  *slog.Logger
	// limit is the most entries. Tests lower it.
	limit int

	// mu guards the record. The lock of the file is taken inside it, and the
	// file never takes mu: the decode function joins under the lock that the
	// caller holds.
	mu   sync.Mutex
	uses map[string]time.Time
	// dirty says that uses holds a change that the file does not.
	dirty bool
	// written is when the file was last written.
	written time.Time
}

// OpenUseLog reads the record of use at path. A missing file gives an empty
// record. A damaged file is logged, the record starts empty, and the next write
// replaces it. A file that cannot be read keeps the uses in memory until a
// later read succeeds. A nil now means time.Now, and a nil log means
// slog.Default.
func OpenUseLog(path string, now func() time.Time, log *slog.Logger) *UseLog {
	if now == nil {
		now = time.Now
	}
	file := store.NewFile(path, store.FileOptions{Damaged: store.ReplaceDamaged, Now: now})
	return openUseLogWith(file, now, log)
}

// openUseLogWith reads the file once. OpenUseLog calls it with the file of the
// record, and a test calls it with a file that fails its read.
func openUseLogWith(file *store.File, now func() time.Time, log *slog.Logger) *UseLog {
	if log == nil {
		log = slog.Default()
	}
	u := &UseLog{file: file, now: now, log: log, limit: MaxUseEntries, uses: map[string]time.Time{}}
	err := file.Read(u.adopt)
	logRead(log, file, err, false)
	u.trimLocked()
	u.written = now()
	return u
}

// adopt joins the uses of the file with the record: each model keeps the later
// of its two times. The caller holds mu, and the lock of the file is held here,
// so the uses are in place before the file counts as read. A file that does not
// decode returns its error, and the record is not changed.
func (u *UseLog) adopt(data []byte) error {
	var f useFile
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("read the record of model use: %w", err)
	}
	for id, at := range f.Uses {
		if id == "" || at.IsZero() {
			continue
		}
		at = at.UTC()
		if old, ok := u.uses[id]; !ok || at.After(old) {
			u.uses[id] = at
		}
	}
	u.trimLocked()
	return nil
}

// readAgainLocked tries to read the file again while it is not read. It makes
// one try and does not wait, so a request never waits for a held file. When the
// read settles with content, the record is marked dirty, so the merged uses reach the file at the
// next write: a Flush writes at once, and a Note writes only when its own rule says so. The caller holds mu.
func (u *UseLog) readAgainLocked() {
	if u.file.Unread() == nil {
		return
	}
	settled, err := u.file.Retry(u.adopt)
	if !settled {
		return
	}
	logRead(u.log, u.file, err, true)
	if err == nil {
		u.dirty = true
	}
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
	u.readAgainLocked()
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
	u.readAgainLocked()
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
	u.readAgainLocked()
	return maps.Clone(u.uses)
}

// writeLocked writes the file. A file that is not read is not written: the
// uses stay in memory and the record stays dirty, and no error is returned for
// it, because the warning came at the read. The caller holds mu.
func (u *UseLog) writeLocked() error {
	err := u.file.Save(func(path string) error { return store.WriteJSON(path, useFile{Uses: u.uses}, 0o600) })
	if err != nil {
		if unreadErr(err) {
			return nil
		}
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

// unreadErr reports whether err says that a file exists and was not read.
func unreadErr(err error) bool {
	var unread *store.NotReadError
	return errors.As(err, &unread)
}

// logRead writes the line of a read of the record: a warning when the file was
// not read or was damaged, and an information line when a later read succeeded.
func logRead(log *slog.Logger, file *store.File, err error, again bool) {
	var unread *store.NotReadError
	var damaged *store.DamagedError
	switch {
	case errors.As(err, &unread):
		log.Warn("the record of model use cannot be read, so Spork changes nothing in the file until it can",
			"file", file.Name(), "error", unread.Err.Error())
	case errors.As(err, &damaged):
		log.Warn("the record of model use is damaged, so the next write replaces it",
			"file", file.Name(), "error", damaged.Err.Error())
	case err == nil && again:
		log.Info("the record of model use can be read now", "file", file.Name())
	}
}
