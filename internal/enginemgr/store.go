// Package enginemgr keeps the record of the engine copies that Spork knows:
// what the last probe of each copy found, the default copy of each engine,
// and the facts of each copy that Spork installed itself. It also runs the
// install jobs of the engines that have a release channel.
//
// The record is a cache and a preference, not a source of programs. Spork
// never runs a path that the record names: a start probes a folder of
// engines.dirs again and runs what the adapter finds there, and the daemon
// drops the record of a folder that is not in engines.dirs. An install adds
// the folder of its copy to engines.dirs. So the record file, which the
// owner can edit as the config file, can change what the engine list shows
// and which configured folder a start tries first. The removal of a managed
// copy deletes its folder only when the folder is a version folder inside
// Spork's own engines folder, after links are resolved.
package enginemgr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

const (
	// FileName is the name of the record file in the state folder.
	FileName = "engines.json"
	// MaxRecords is the most copies that the record keeps. Open drops the
	// records beyond it, and Note refuses a new copy beyond it.
	MaxRecords = 256
	// maxProblems is the most problems of one record.
	maxProblems = 32
	// maxFileBytes limits the record file that Open reads.
	maxFileBytes = 1 << 20
)

// ErrFull is the error of Note for a new copy when the record holds
// MaxRecords copies.
var ErrFull = errors.New("the record of the engine copies is full")

// Error is a refusal with a stable code for the routes of the engine
// copies.
type Error struct {
	// Code is one of the codes that package apitypes defines for the
	// routes of the engine copies.
	Code string
	// Message is for people.
	Message string
	// Detail, when set, goes to the detail of the error answer.
	Detail map[string]any
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// Record is what Spork knows of one copy of one engine.
type Record struct {
	// ID is RecordID of Engine and Dir.
	ID     string    `json:"id"`
	Engine engine.ID `json:"engine"`
	// Dir is the entry of engines.dirs that holds the copy, cleaned.
	Dir string `json:"dir"`
	// Root and Executable are what the last probe reported. They are for
	// people to read: Spork never runs them.
	Root       string `json:"root"`
	Executable string `json:"executable"`
	// Version is the version as the copy reported it at the last probe.
	Version string `json:"version"`
	// Adopted is true for a copy that the user pointed Spork at. Spork
	// never changes or deletes an adopted copy. A copy that Spork installed
	// has Adopted false and Managed set.
	Adopted bool `json:"adopted"`
	// Managed holds the facts of the install of a copy that Spork
	// installed, and is nil for an adopted copy.
	Managed  *Managed         `json:"managed,omitempty"`
	Health   engine.Health    `json:"health"`
	Problems []engine.Problem `json:"problems,omitempty"`
	// Added is when Spork first recorded the copy, and Checked is when it
	// last probed it, both in UTC. Zero means not known.
	Added   time.Time `json:"added"`
	Checked time.Time `json:"checked"`
}

// Managed holds the facts of a copy that Spork installed.
type Managed struct {
	// Channel names the source, such as "upstream".
	Channel string `json:"channel"`
	// Repo is the repository that the copy came from, in its canonical form.
	// A record that Spork wrote before it kept the repository has none: such
	// a copy came from the default repository of its engine.
	Repo string `json:"repo,omitempty"`
	// Tag and Commit are the release as its manifest names it.
	Tag    string `json:"tag"`
	Commit string `json:"commit"`
	// Archive is the file name of the archive, and ArchiveSHA256 its hash.
	Archive       string `json:"archive"`
	ArchiveSHA256 string `json:"archive_sha256"`
	// Checksum says where the checksums of the release came from, as one of
	// the apitypes.EngineChecksum values.
	Checksum string `json:"checksum,omitempty"`
	// Extras are the extra archives that the install unpacked beside the
	// program, each with the hash it was checked against.
	Extras []LibraryCopy `json:"extras,omitempty"`
	// Libraries are the files that the install put beside the program.
	// LibrariesFrom is the folder that they were copied from, or the address
	// of the archive that they were downloaded from.
	Libraries     []LibraryCopy `json:"libraries,omitempty"`
	LibrariesFrom string        `json:"libraries_from,omitempty"`
	// LibrariesPackage names the pinned package of a download, such as
	// "libcublas 13.10.0.20", and LibrariesArchiveSHA256 is the SHA-256 of
	// its archive. Both are empty when a copy lent the libraries.
	LibrariesPackage       string `json:"libraries_package,omitempty"`
	LibrariesArchiveSHA256 string `json:"libraries_archive_sha256,omitempty"`
	// UVVersion is the version of uv that made the Python environment.
	UVVersion string `json:"uv_version,omitempty"`
	// Wheel is the file name of the wheel that the install installed, and
	// WheelSHA256 is the SHA-256 that the release names for it and that the
	// install checked inside the archive. Empty for an engine without a wheel.
	Wheel       string `json:"wheel,omitempty"`
	WheelSHA256 string `json:"wheel_sha256,omitempty"`
	// Indexes are the package indexes that the install of the environment
	// used, in the order of the install.
	Indexes []string `json:"indexes,omitempty"`
	// Check is the result of the check of the copy at its install: "passed",
	// or "not_run" when the install skipped it, such as while an instance
	// ran. Empty is a record that predates the field. CheckAt is when the
	// result was decided, in UTC.
	Check   string    `json:"check,omitempty"`
	CheckAt time.Time `json:"check_at"`
	// InstalledAt is when the install ended, in UTC.
	InstalledAt time.Time `json:"installed_at"`
}

// LibraryCopy is one file that an install put beside the program.
type LibraryCopy struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// Installation returns the copy as its last probe described it.
func (r Record) Installation() engine.Installation {
	return engine.Installation{
		Engine: r.Engine, Version: r.Version, Root: r.Root, Executable: r.Executable,
		Health: r.Health, Problems: slices.Clone(r.Problems), Managed: r.Managed != nil,
	}
}

// RecordID returns the ID of the copy of the engine in the folder. It is a
// hash of both: the same copy keeps its ID across restarts, and an ID that
// does not fit its engine and folder shows an edit of the file.
func RecordID(id engine.ID, dir string) string {
	key := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(string(id) + "\x00" + key))
	return "c-" + hex.EncodeToString(sum[:8])
}

// recordFile is the record on disk.
type recordFile struct {
	Records  []Record             `json:"records"`
	Defaults map[engine.ID]string `json:"defaults"`
}

// Store holds the record in memory and writes each change to its file. It
// is safe for use by several goroutines.
//
// A file that exists and cannot be read is unknown. Then the store writes
// nothing over it. Its changes that need the file are refused, and a probe
// stays in memory until the file can be read: see readAgainLocked.
type Store struct {
	// file is the record file. It is nil for a record in memory only.
	file *store.File
	now  func() time.Time
	log  *slog.Logger
	// known accepts an engine. It is nil for every engine.
	known func(engine.ID) bool

	mu       sync.Mutex
	records  []Record
	defaults map[engine.ID]string
	// keep and keepSet hold the folders of the last Keep while the records
	// were unknown. The next read that settles them applies Keep.
	keep    []string
	keepSet bool
}

// Open reads the record file at path. An empty path keeps the record in
// memory only. A missing file gives an empty record. A file that was read
// and is damaged, is larger than 1 MiB or is not JSON is moved aside, and the
// record starts empty. A file that cannot be read is kept as it is, and the
// store writes nothing over it until a read settles it. Open drops, and logs
// the number of, every record with a folder that is not a full path, an engine
// that known does not accept, a health that Spork does not know, more than
// 32 problems, an ID that is not RecordID of its engine and folder, an ID
// that came before, or a place beyond MaxRecords; and every default that
// does not name a kept record of its engine. A nil known accepts every
// engine, a nil now means time.Now, and a nil log means slog.Default.
func Open(path string, known func(engine.ID) bool, now func() time.Time, log *slog.Logger) *Store {
	if now == nil {
		now = time.Now
	}
	var file *store.File
	if path != "" {
		file = store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: maxFileBytes, Now: now})
	}
	return openWith(file, known, now, log)
}

// openWith is Open with the file made by the caller. A nil file keeps the
// record in memory only.
func openWith(file *store.File, known func(engine.ID) bool, now func() time.Time, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	s := &Store{file: file, now: now, log: log, known: known, defaults: make(map[engine.ID]string)}
	if file == nil {
		return s
	}
	var f recordFile
	err := file.Read(decodeRecords(&f))
	var damaged *store.DamagedError
	switch {
	case err == nil:
		s.take(f)
	case errors.Is(err, fs.ErrNotExist):
	case errors.As(err, &damaged):
		log.Warn("the record of the engine copies is damaged, so it was moved aside and starts empty", "file", file.Name(), "moved_to", damaged.MovedTo, "error", errors.Unwrap(err))
	default:
		log.Warn("the record of the engine copies cannot be read, so Spork changes nothing in the file until it can", "file", file.Name(), "error", errors.Unwrap(err))
	}
	return s
}

// take adds the records and the defaults of f that the store can use, and
// logs the number of the others. The caller holds the mutex, or owns the
// store alone.
func (s *Store) take(f recordFile) {
	dropped := 0
	for _, r := range f.Records {
		if len(s.records) >= MaxRecords || !valid(r, s.known) || s.index(r.ID) >= 0 {
			dropped++
			continue
		}
		r.Dir = filepath.Clean(r.Dir)
		s.records = append(s.records, r)
	}
	for id, copyID := range f.Defaults {
		if i := s.index(copyID); i >= 0 && s.records[i].Engine == id {
			s.defaults[id] = copyID
			continue
		}
		dropped++
	}
	if dropped > 0 {
		s.log.Warn("the record of the engine copies holds entries that Spork does not use", "dropped", dropped)
	}
}

// readAgainLocked tries the record file again when it was not read. A try
// that settles the file joins the probes that Note kept in memory with the
// file: the file keeps its Managed facts, its added time and its defaults, and
// the probe takes the rest. A Keep that came meanwhile is applied, and the file
// is written once. It does nothing for a settled file and for a store with no
// file. The caller holds s.mu.
func (s *Store) readAgainLocked() {
	if s.file == nil || s.file.Unread() == nil {
		return
	}
	var f recordFile
	settled, err := s.file.Retry(decodeRecords(&f))
	if !settled {
		return
	}
	var damaged *store.DamagedError
	switch {
	case err == nil:
		s.log.Info("the record of the engine copies can be read again", "file", s.file.Name())
	case errors.Is(err, fs.ErrNotExist):
	case errors.As(err, &damaged):
		s.log.Warn("the record of the engine copies is damaged, so it was moved aside and starts empty", "file", s.file.Name(), "moved_to", damaged.MovedTo, "error", causeText(err))
	}
	probed := s.records
	s.records = nil
	s.defaults = make(map[engine.ID]string)
	s.take(f)
	for _, p := range probed {
		i := s.index(p.ID)
		if i < 0 {
			if len(s.records) < MaxRecords {
				s.records = append(s.records, p)
			}
			continue
		}
		r := s.records[i]
		r.Root, r.Executable, r.Version = p.Root, p.Executable, p.Version
		r.Health, r.Problems, r.Checked = p.Health, p.Problems, p.Checked
		s.records[i] = r
	}
	if s.keepSet {
		s.keepLocked(s.keep)
		s.keep, s.keepSet = nil, false
	}
	if err := s.writeLocked(); err != nil {
		s.log.Warn("save the record of the engine copies after it was read again", "file", s.file.Name(), "error", causeText(err))
	}
}

// unreadLocked returns the *store.NotReadError of the file, or nil when the
// records are known. The caller holds s.mu.
func (s *Store) unreadLocked() error {
	if s.file == nil {
		return nil
	}
	return s.file.Unread()
}

// Known tries the record file again when it was not read. It returns nil when
// the records are known, and the *store.NotReadError of the file when they are
// not. A caller that is about to change a copy asks it first.
func (s *Store) Known() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	return s.unreadLocked()
}

// Get returns the record with the ID.
func (s *Store) Get(copyID string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	if i := s.index(copyID); i >= 0 {
		return s.records[i], true
	}
	return Record{}, false
}

// Records returns every record, in the order of the file.
func (s *Store) Records() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	return slices.Clone(s.records)
}

// InFolder returns the records of the copies in the folder.
func (s *Store) InFolder(dir string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	dir = filepath.Clean(dir)
	var out []Record
	for _, r := range s.records {
		if sameFolder(r.Dir, dir) {
			out = append(out, r)
		}
	}
	return out
}

// Default returns the ID of the default copy of the engine, or an empty
// text.
func (s *Store) Default(id engine.ID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	return s.defaults[id]
}

// Note records what a probe found in the folder dir for the engine id, and
// writes the file. A copy that the record knows keeps its added time and,
// when Spork installed it, its Managed facts. A health that Spork does not
// know is recorded as broken. The record keeps the first 32 problems. A new
// copy beyond MaxRecords gives ErrFull and is not recorded. When the write
// fails, the record in memory holds the change and the error comes back.
//
// While the record file is unknown, the probe stays in memory and Note returns
// no error. The file takes the probe when it can be read.
func (s *Store) Note(id engine.ID, dir string, inst engine.Installation) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	return s.noteLocked(id, dir, inst, nil)
}

// NoteManaged is Note for a copy that Spork installed: the record keeps m
// and is not adopted. While the record file is unknown, it returns the
// *store.NotReadError and changes nothing.
func (s *Store) NoteManaged(id engine.ID, dir string, inst engine.Installation, m Managed) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	if err := s.unreadLocked(); err != nil {
		return Record{}, err
	}
	return s.noteLocked(id, dir, inst, &m)
}

// noteLocked is Note. A nil managed keeps the Managed facts of a record
// that the store knows. The caller holds the mutex.
func (s *Store) noteLocked(id engine.ID, dir string, inst engine.Installation, managed *Managed) (Record, error) {
	dir = filepath.Clean(dir)
	now := s.now().UTC()
	health := inst.Health
	switch health {
	case engine.HealthOK, engine.HealthDegraded, engine.HealthBroken:
	default:
		health = engine.HealthBroken
	}
	problems := slices.Clone(inst.Problems)
	if len(problems) > maxProblems {
		problems = problems[:maxProblems]
	}
	r := Record{
		ID: RecordID(id, dir), Engine: id, Dir: dir, Root: inst.Root, Executable: inst.Executable,
		Version: inst.Version, Health: health, Problems: problems, Added: now, Checked: now,
	}
	i := s.index(r.ID)
	if managed == nil && i >= 0 {
		managed = s.records[i].Managed
	}
	r.Managed = managed
	r.Adopted = managed == nil
	if i >= 0 {
		r.Added = s.records[i].Added
		s.records[i] = r
	} else {
		if len(s.records) >= MaxRecords {
			return Record{}, ErrFull
		}
		s.records = append(s.records, r)
	}
	if s.unreadLocked() == nil {
		return r, s.writeLocked()
	}
	// The probe waits in memory: the next read that settles the file writes
	// it with the file.
	return r, nil
}

// SetDefault makes the copy with the ID the default copy of the engine, and
// writes the file. The copy must be a record of that engine. While the record
// file is unknown, it returns the *store.NotReadError and changes nothing.
func (s *Store) SetDefault(id engine.ID, copyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	if err := s.unreadLocked(); err != nil {
		return err
	}
	i := s.index(copyID)
	if i < 0 || s.records[i].Engine != id {
		return fmt.Errorf("set the default copy of the engine %q: the record has no copy %q of it", id, copyID)
	}
	s.defaults[id] = copyID
	return s.writeLocked()
}

// Keep drops the records whose folder is not one of dirs, and every default
// that then names no record. It writes the file only when something was
// dropped.
//
// While the record file is unknown, Keep writes nothing. It keeps the folders,
// and the read that settles the file applies them.
func (s *Store) Keep(dirs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAgainLocked()
	changed := s.keepLocked(dirs)
	if s.unreadLocked() != nil {
		s.keep, s.keepSet = slices.Clone(dirs), true
		return nil
	}
	if !changed {
		return nil
	}
	return s.writeLocked()
}

// keepLocked drops the records whose folder is not one of dirs, and each
// default that then names no record. It reports whether it dropped something.
// The caller holds the mutex.
func (s *Store) keepLocked(dirs []string) bool {
	kept := make([]Record, 0, len(s.records))
	for _, r := range s.records {
		if slices.ContainsFunc(dirs, func(d string) bool { return sameFolder(filepath.Clean(d), r.Dir) }) {
			kept = append(kept, r)
		}
	}
	changed := len(kept) != len(s.records)
	s.records = kept
	for id, copyID := range s.defaults {
		if s.index(copyID) < 0 {
			delete(s.defaults, id)
			changed = true
		}
	}
	return changed
}

// index returns the place of the record with the ID, or -1. The caller
// holds the mutex, or owns the store alone.
func (s *Store) index(copyID string) int {
	return slices.IndexFunc(s.records, func(r Record) bool { return r.ID == copyID })
}

// writeLocked writes the file, owner only. The caller holds the mutex.
func (s *Store) writeLocked() error {
	if s.file == nil {
		return nil
	}
	records := s.records
	if records == nil {
		records = []Record{}
	}
	err := s.file.Save(func(path string) error {
		return store.WriteJSON(path, recordFile{Records: records, Defaults: s.defaults}, 0o600)
	})
	if err != nil {
		return fmt.Errorf("write the record of the engine copies: %w", err)
	}
	return nil
}

// valid reports whether a record of the file can be used.
func valid(r Record, known func(engine.ID) bool) bool {
	if r.Dir == "" || !filepath.IsAbs(r.Dir) || len(r.Problems) > maxProblems {
		return false
	}
	if known != nil && !known(r.Engine) {
		return false
	}
	switch r.Health {
	case engine.HealthOK, engine.HealthDegraded, engine.HealthBroken:
	default:
		return false
	}
	return r.ID == RecordID(r.Engine, r.Dir)
}

// decodeRecords returns the decode function of the record file. It decodes
// into a new value and sets f only when the content is valid.
func decodeRecords(f *recordFile) func([]byte) error {
	return func(data []byte) error {
		var v recordFile
		if err := json.Unmarshal(data, &v); err != nil {
			return fmt.Errorf("decode the record of the engine copies: %w", err)
		}
		*f = v
		return nil
	}
}

// sameFolder reports whether two cleaned paths name the same folder.
// Windows does not tell upper and lower case apart in a path.
func sameFolder(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// causeText returns the cause of a failed write or read without a path, which
// a log must not hold. A file error keeps its operation and its cause. Any other
// error gives the text of its innermost cause.
func causeText(err error) string {
	var path *fs.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return path.Op + ": " + path.Err.Error()
	case errors.As(err, &link):
		return link.Op + ": " + link.Err.Error()
	}
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return err.Error()
}
