package enginemgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

// recordHold is the clock and the hold of a record file that a test opens with
// openHeld. While held, a read fails with an error that no system calls held,
// so a read does not wait.
type recordHold struct {
	held bool
	now  time.Time
}

// openHeld opens the record file at path through a store.File that the test
// holds. A held file is not read at the open: the store keeps it unknown.
func openHeld(path string, now time.Time, held bool) (*Store, *recordHold) {
	hold := &recordHold{now: now, held: held}
	file := store.NewFile(path, store.FileOptions{
		Damaged:  store.MoveDamagedAside,
		MaxBytes: maxFileBytes,
		Now:      func() time.Time { return hold.now },
		ReadFile: func(p string) ([]byte, error) {
			if _, err := os.Stat(p); hold.held && err == nil {
				return nil, &fs.PathError{Op: "open", Path: p, Err: errors.New("held by a test")}
			}
			return os.ReadFile(p)
		},
	})
	return openWith(file, knownEngines, func() time.Time { return hold.now }, quietLog()), hold
}

// TestRecordsThatCannotBeReadAreKept: while the record file cannot be read, a probe
// stays in memory, a Keep writes nothing, and a change of a managed copy or of the
// default is refused. The file keeps its bytes.
func TestRecordsThatCannotBeReadAreKept(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), FileName)
	dirA := t.TempDir()
	s := Open(path, knownEngines, func() time.Time { return now }, quietLog())
	if _, err := s.Note(engine.Basalt, dirA, okInstall(dirA)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	s2, _ := openHeld(path, now, true)
	dirB := t.TempDir()
	if _, err := s2.Note(engine.Basalt, dirB, okInstall(dirB)); err != nil {
		t.Errorf("Note of a file that cannot be read = %v, want no error", err)
	}
	if err := s2.Keep([]string{dirA, dirB}); err != nil {
		t.Errorf("Keep of a file that cannot be read = %v, want no error", err)
	}
	var unread *store.NotReadError
	if err := s2.SetDefault(engine.Basalt, RecordID(engine.Basalt, dirA)); !errors.As(err, &unread) {
		t.Errorf("SetDefault = %v, want a *store.NotReadError", err)
	}
	if _, err := s2.NoteManaged(engine.Basalt, dirB, okInstall(dirB), Managed{Channel: "upstream"}); !errors.As(err, &unread) {
		t.Errorf("NoteManaged = %v, want a *store.NotReadError", err)
	}
	if err := s2.Known(); !errors.As(err, &unread) {
		t.Errorf("Known = %v, want a *store.NotReadError", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, before) {
		t.Error("the record file changed while it could not be read")
	}
}

// TestTheRecordsJoinWhenTheyCanBeRead: when the file can be read, the probes join
// it. The file keeps the managed facts, the default and the added time of a copy,
// the probe takes the new version and the check time, and a Keep that came in
// between is applied.
func TestTheRecordsJoinWhenTheyCanBeRead(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), FileName)
	dirA, dirC := t.TempDir(), t.TempDir()
	s := Open(path, knownEngines, func() time.Time { return t0 }, quietLog())
	m := Managed{Channel: "upstream", Tag: "v0.8.0", Commit: "0123abc"}
	recA, err := s.NoteManaged(engine.Basalt, dirA, okInstall(dirA), m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Note(engine.Basalt, dirC, okInstall(dirC)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDefault(engine.Basalt, recA.ID); err != nil {
		t.Fatal(err)
	}

	now := t0.Add(time.Hour)
	s2, hold := openHeld(path, now, true)
	probe := okInstall(dirA)
	probe.Version = "0.9.0"
	if _, err := s2.Note(engine.Basalt, dirA, probe); err != nil {
		t.Fatal(err)
	}
	dirB := t.TempDir()
	if _, err := s2.Note(engine.Basalt, dirB, okInstall(dirB)); err != nil {
		t.Fatal(err)
	}
	if err := s2.Keep([]string{dirA, dirB}); err != nil {
		t.Fatal(err)
	}

	hold.held = false
	hold.now = now.Add(2 * time.Second)
	if got := s2.Default(engine.Basalt); got != recA.ID {
		t.Errorf("default after the read = %q, want %q", got, recA.ID)
	}
	got, ok := s2.Get(recA.ID)
	if !ok {
		t.Fatal("the copy with managed facts is gone after the read")
	}
	if got.Managed == nil || got.Managed.Tag != m.Tag || got.Managed.Commit != m.Commit {
		t.Errorf("the managed facts = %+v, want the facts of the file", got.Managed)
	}
	if got.Adopted || !got.Added.Equal(t0) {
		t.Errorf("adopted = %v, added = %v; want the file's adopted false and added %v", got.Adopted, got.Added, t0)
	}
	if got.Version != "0.9.0" || !got.Checked.Equal(now) {
		t.Errorf("the probe = version %q checked %v; want 0.9.0 and %v", got.Version, got.Checked, now)
	}
	if _, ok := s2.Get(RecordID(engine.Basalt, dirB)); !ok {
		t.Error("the probe of a new copy is not in the records")
	}
	if _, ok := s2.Get(RecordID(engine.Basalt, dirC)); ok {
		t.Error("Keep was not applied: the copy outside the folders is still there")
	}
	reopened := Open(path, knownEngines, nil, quietLog())
	if n := len(reopened.Records()); n != 2 {
		t.Errorf("the file holds %d records after the join; want 2", n)
	}
}

// knownEngines accepts the engines of the tests.
func knownEngines(id engine.ID) bool { return id == engine.Basalt || id == engine.LlamaCpp }

// testClock is a clock that a test moves.
type testClock struct{ at time.Time }

func (c *testClock) now() time.Time { return c.at }

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// okInstall is a copy in dir that can run. Invented values.
func okInstall(dir string) engine.Installation {
	return engine.Installation{Engine: engine.Basalt, Root: dir, Executable: filepath.Join(dir, "bin", "tern"),
		Version: "0.8.0", Health: engine.HealthOK}
}

// writeRecordFile writes f to path as the record file.
func writeRecordFile(t *testing.T, path string, f recordFile) {
	t.Helper()
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRecordIDNamesTheEngineAndTheFolder(t *testing.T) {
	dir := t.TempDir()
	id := RecordID(engine.Basalt, dir)
	if id != RecordID(engine.Basalt, dir+string(filepath.Separator)) {
		t.Errorf("a trailing separator changed the ID %q", id)
	}
	if id == RecordID(engine.LlamaCpp, dir) {
		t.Errorf("the ID does not name the engine: %q", id)
	}
	if id == RecordID(engine.Basalt, filepath.Join(dir, "other")) {
		t.Errorf("the ID does not name the folder: %q", id)
	}
	if !strings.HasPrefix(id, "c-") || len(id) != 18 {
		t.Errorf("the ID = %q; want c- and 16 hex digits", id)
	}
}

func TestNoteRecordsTheCopyAndKeepsTheAddedTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	dir := t.TempDir()
	clock := &testClock{at: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	s := Open(path, knownEngines, clock.now, quietLog())
	first, err := s.Note(engine.Basalt, dir, okInstall(dir))
	if err != nil {
		t.Fatal(err)
	}
	clock.at = clock.at.Add(time.Hour)
	next := okInstall(dir)
	next.Version = "0.9.0"
	second, err := s.Note(engine.Basalt, dir, next)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || !second.Added.Equal(first.Added) || !second.Checked.Equal(clock.at) {
		t.Errorf("the second note = %+v; want the first ID, the first added time and the new checked time", second)
	}
	if second.Version != "0.9.0" || !second.Adopted {
		t.Errorf("the second note = %+v; want version 0.9.0 and adopted", second)
	}
	reopened := Open(path, knownEngines, clock.now, quietLog())
	got, ok := reopened.Get(first.ID)
	if !ok || got.Version != "0.9.0" || !got.Added.Equal(first.Added) || !got.Checked.Equal(clock.at) {
		t.Errorf("after a reopen the record = %+v, %v", got, ok)
	}
}

func TestOpenDropsTheEntriesOfAnEditedFile(t *testing.T) {
	base := t.TempDir()
	good := filepath.Join(base, "good")
	other := filepath.Join(base, "other")
	goodRecord := Record{ID: RecordID(engine.Basalt, good), Engine: engine.Basalt, Dir: good, Health: engine.HealthOK}
	tests := []struct {
		name string
		bad  Record
	}{
		{"a folder that is not a full path", Record{ID: RecordID(engine.Basalt, "engines"), Engine: engine.Basalt, Dir: "engines", Health: engine.HealthOK}},
		{"an engine that Spork does not know", Record{ID: RecordID("tern", other), Engine: "tern", Dir: other, Health: engine.HealthOK}},
		{"an ID that does not fit the engine and the folder", Record{ID: RecordID(engine.Basalt, good), Engine: engine.Basalt, Dir: other, Health: engine.HealthOK}},
		{"an ID given twice", goodRecord},
		{"a health that Spork does not know", Record{ID: RecordID(engine.Basalt, other), Engine: engine.Basalt, Dir: other, Health: "fine"}},
		{"too many problems", Record{ID: RecordID(engine.Basalt, other), Engine: engine.Basalt, Dir: other, Health: engine.HealthBroken, Problems: make([]engine.Problem, maxProblems+1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			writeRecordFile(t, path, recordFile{
				Records:  []Record{goodRecord, tt.bad},
				Defaults: map[engine.ID]string{engine.LlamaCpp: goodRecord.ID},
			})
			s := Open(path, knownEngines, nil, quietLog())
			records := s.Records()
			if len(records) != 1 || records[0].ID != goodRecord.ID {
				t.Errorf("records = %+v; want only the good record", records)
			}
			if d := s.Default(engine.LlamaCpp); d != "" {
				t.Errorf("default of the other engine = %q; want none", d)
			}
		})
	}
}

func TestOpenDropsADefaultWithoutARecord(t *testing.T) {
	base := t.TempDir()
	good := filepath.Join(base, "good")
	other := filepath.Join(base, "other")
	goodRecord := Record{ID: RecordID(engine.Basalt, good), Engine: engine.Basalt, Dir: good, Health: engine.HealthOK}

	path := filepath.Join(t.TempDir(), FileName)
	writeRecordFile(t, path, recordFile{
		Records:  []Record{goodRecord},
		Defaults: map[engine.ID]string{engine.Basalt: RecordID(engine.Basalt, other)},
	})
	if d := Open(path, knownEngines, nil, quietLog()).Default(engine.Basalt); d != "" {
		t.Errorf("default without a record = %q; want none", d)
	}

	writeRecordFile(t, path, recordFile{
		Records:  []Record{goodRecord},
		Defaults: map[engine.ID]string{engine.Basalt: goodRecord.ID},
	})
	if d := Open(path, knownEngines, nil, quietLog()).Default(engine.Basalt); d != goodRecord.ID {
		t.Errorf("default with a record = %q; want %q", d, goodRecord.ID)
	}
}

func TestOpenKeepsAtMostMaxRecords(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(t.TempDir(), FileName)
	var records []Record
	for i := range MaxRecords + 5 {
		dir := filepath.Join(base, fmt.Sprintf("copy-%03d", i))
		records = append(records, Record{ID: RecordID(engine.Basalt, dir), Engine: engine.Basalt, Dir: dir, Health: engine.HealthOK})
	}
	writeRecordFile(t, path, recordFile{Records: records})

	s := Open(path, knownEngines, nil, quietLog())
	if n := len(s.Records()); n != MaxRecords {
		t.Fatalf("records = %d; want %d", n, MaxRecords)
	}
	_, err := s.Note(engine.Basalt, filepath.Join(base, "one-more"), okInstall(base))
	if !errors.Is(err, ErrFull) {
		t.Errorf("a note beyond the limit = %v; want ErrFull", err)
	}
}

func TestOpenStartsEmptyForAFileItCannotRead(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
	}{
		{"not JSON", []byte("{")},
		{"larger than the limit", bytes.Repeat([]byte(" "), maxFileBytes+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, tt.content, 0o600); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			s := Open(path, knownEngines, nil, log)
			if n := len(s.Records()); n != 0 {
				t.Errorf("records = %d; want none", n)
			}
			if !strings.Contains(logs.String(), "is damaged") {
				t.Errorf("log = %q; want a warning that the file is damaged", logs.String())
			}
			// The damaged file is moved aside with its bytes, and the next
			// change writes a new file.
			moved, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "engines.unreadable-*.json"))
			if len(moved) != 1 {
				t.Fatalf("the damaged file was not moved aside: %v", moved)
			}
			if data, _ := os.ReadFile(moved[0]); !bytes.Equal(data, tt.content) {
				t.Error("the file moved aside does not hold the bytes of the damaged file")
			}
			dir := t.TempDir()
			if _, err := s.Note(engine.Basalt, dir, okInstall(dir)); err != nil {
				t.Fatal(err)
			}
			if n := len(Open(path, knownEngines, nil, quietLog()).Records()); n != 1 {
				t.Errorf("after the next change the file holds %d records; want 1", n)
			}
		})
	}
}

func TestOpenOfAMissingFileIsSilent(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	s := Open(filepath.Join(t.TempDir(), FileName), knownEngines, nil, log)
	if n := len(s.Records()); n != 0 {
		t.Errorf("records = %d; want none", n)
	}
	if logs.Len() != 0 {
		t.Errorf("log = %q; want nothing", logs.String())
	}
}

func TestKeepDropsOtherFoldersAndTheirDefault(t *testing.T) {
	base := t.TempDir()
	keep := filepath.Join(base, "keep")
	drop := filepath.Join(base, "drop")
	path := filepath.Join(t.TempDir(), FileName)
	s := Open(path, knownEngines, nil, quietLog())
	if _, err := s.Note(engine.Basalt, keep, okInstall(keep)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Note(engine.Basalt, drop, okInstall(drop)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDefault(engine.Basalt, RecordID(engine.Basalt, drop)); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep([]string{keep}); err != nil {
		t.Fatal(err)
	}
	check := func(s *Store) {
		t.Helper()
		records := s.Records()
		if len(records) != 1 || records[0].Dir != keep {
			t.Errorf("records = %+v; want only the copy in %s", records, keep)
		}
		if d := s.Default(engine.Basalt); d != "" {
			t.Errorf("default = %q; want none", d)
		}
	}
	check(s)
	check(Open(path, knownEngines, nil, quietLog()))
}

func TestSetDefaultNeedsARecordOfTheEngine(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	dir := t.TempDir()
	s := Open(path, knownEngines, nil, quietLog())
	r, err := s.Note(engine.Basalt, dir, okInstall(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDefault(engine.LlamaCpp, r.ID); err == nil {
		t.Error("a default of another engine was accepted")
	}
	if err := s.SetDefault(engine.Basalt, "c-0000000000000000"); err == nil {
		t.Error("a default with no record was accepted")
	}
	if s.Default(engine.Basalt) != "" || s.Default(engine.LlamaCpp) != "" {
		t.Error("a refused default was kept")
	}
}

func TestTheRecordFileIsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the mode bits do not show the access list of Windows")
	}
	path := filepath.Join(t.TempDir(), FileName)
	dir := t.TempDir()
	s := Open(path, knownEngines, nil, quietLog())
	if _, err := s.Note(engine.Basalt, dir, okInstall(dir)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v; want 0600", info.Mode().Perm())
	}
}

func TestNoteManagedKeepsTheFactsOfTheInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	s := Open(path, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "engines", "basalt", "1.2.0")
	inst := engine.Installation{Engine: engine.Basalt, Version: "1.2.0", Root: dir, Health: engine.HealthOK}
	m := Managed{
		Channel: "upstream", Tag: "v1.2.0", Commit: strings.Repeat("ab", 20),
		Archive: "basalt-v1.2.0-windows-arm64.zip", ArchiveSHA256: strings.Repeat("cd", 32), UVVersion: "0.0.1",
	}
	r, err := s.NoteManaged(engine.Basalt, dir, inst, m)
	if err != nil {
		t.Fatal(err)
	}
	if r.Adopted || r.Managed == nil || r.Managed.Tag != "v1.2.0" {
		t.Fatalf("managed record = %+v, want not adopted and the tag v1.2.0", r)
	}
	if !r.Installation().Managed {
		t.Error("the installation of a managed record is not managed")
	}

	// A later probe keeps the facts of the install.
	if _, err := s.Note(engine.Basalt, dir, inst); err != nil {
		t.Fatal(err)
	}
	got, ok := s.Get(r.ID)
	if !ok || got.Adopted || got.Managed == nil {
		t.Fatalf("after a probe the record = %+v, want the managed facts kept", got)
	}
	reopened := Open(path, nil, nil, nil)
	again, ok := reopened.Get(r.ID)
	if !ok || again.Managed == nil || again.Managed.ArchiveSHA256 != m.ArchiveSHA256 {
		t.Fatalf("after a restart the record = %+v, want the archive hash kept", again)
	}

	// A copy that the record does not know is adopted.
	other := filepath.Join(t.TempDir(), "engines", "basalt", "1.1.0")
	o, err := s.Note(engine.Basalt, other, inst)
	if err != nil {
		t.Fatal(err)
	}
	if !o.Adopted || o.Managed != nil {
		t.Errorf("new copy = %+v, want adopted and no managed facts", o)
	}
}

func TestTheRecordKeepsTheRepositoryOfAManagedCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	s := Open(path, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "engines", "basalt", "1.2.0")
	inst := engine.Installation{Engine: engine.Basalt, Version: "1.2.0", Root: dir, Health: engine.HealthOK}
	r, err := s.NoteManaged(engine.Basalt, dir, inst, Managed{Channel: "upstream", Repo: "someone/basalt-fork", Tag: "v1.2.0"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Managed == nil || r.Managed.Repo != "someone/basalt-fork" {
		t.Fatalf("record = %+v, want the repository kept", r)
	}
	if again := Open(path, nil, nil, nil); again.Records() == nil {
		t.Fatal("reopen lost the records")
	} else if got, ok := again.Get(r.ID); !ok || got.Managed == nil || got.Managed.Repo != "someone/basalt-fork" {
		t.Errorf("after a restart the record = %+v, want the repository kept", got)
	}

	// A record that names no repository came from the default one.
	bare := filepath.Join(t.TempDir(), "engines", "basalt", "1.1.0")
	if _, err := s.NoteManaged(engine.Basalt, bare, inst, Managed{Channel: "upstream", Tag: "v1.1.0"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), `"repo"`) != 1 {
		t.Errorf("the file holds %d repo keys, want 1: a copy without a repository writes none", strings.Count(string(data), `"repo"`))
	}
}

func TestTheRecordKeepsTheWheelAndTheIndexesOfAnInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	s := Open(path, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "engines", "vllm", "0.2.2")
	inst := engine.Installation{Engine: engine.VLLM, Version: "0.32.0", Root: dir, Health: engine.HealthOK}
	m := Managed{
		Channel: "port", Tag: "v0.2.2", Archive: "vllm-for-rtx-spark-0.2.2-win_arm64.zip",
		Wheel: "vllm-0.32.0+rtx_spark.0.2.2-cp313-cp313-win_arm64.whl", WheelSHA256: strings.Repeat("ef", 32),
		Indexes: []string{"https://pypi.nvidia.com/nvtorch_oot/", "https://pypi.org/simple"},
		Check:   checkPassed,
	}
	r, err := s.NoteManaged(engine.VLLM, dir, inst, m)
	if err != nil {
		t.Fatal(err)
	}
	again := Open(path, nil, nil, nil)
	got, ok := again.Get(r.ID)
	if !ok || got.Managed == nil {
		t.Fatalf("after a restart the record = %+v, want the managed facts", got)
	}
	g := got.Managed
	if g.Wheel != m.Wheel || g.WheelSHA256 != m.WheelSHA256 || !slices.Equal(g.Indexes, m.Indexes) || g.Check != checkPassed {
		t.Errorf("after a restart the facts = %+v, want the wheel, its hash, the indexes and the check kept", g)
	}
}
