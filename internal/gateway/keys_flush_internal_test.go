package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/store"
)

// heldFile is the read function of the file of the last uses in these tests.
// While held is true, a read fails as a file held by another program does. It
// counts the reads.
type heldFile struct {
	held  bool
	reads int
}

func (h *heldFile) read(path string) ([]byte, error) {
	h.reads++
	if h.held {
		return nil, errors.New("held by another program")
	}
	return os.ReadFile(path)
}

// newFlushKeys opens a key store in a new folder, with the file of the last
// uses read through h. It logs to logw. It returns the folder too.
func newFlushKeys(t *testing.T, clock func() time.Time, logw io.Writer) (*Keys, *heldFile, string) {
	t.Helper()
	dir := t.TempDir()
	h := &heldFile{}
	k := NewKeys(KeysOptions{Dir: dir, Now: clock, Logger: slog.New(slog.NewTextHandler(logw, nil))})
	k.usedOpts = store.FileOptions{Damaged: store.ReplaceDamaged, Now: clock, ReadFile: h.read}
	k.usedFile = store.NewFile(filepath.Join(dir, usedFileName), k.usedOpts)
	return k, h, dir
}

// writeUsed writes the file of the last uses with the given uses.
func writeUsed(t *testing.T, dir string, used map[string]time.Time) {
	t.Helper()
	data, err := json.Marshal(used)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, usedFileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// readUsed decodes the file of the last uses in dir.
func readUsed(t *testing.T, dir string) map[string]time.Time {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, usedFileName))
	if err != nil {
		t.Fatal(err)
	}
	var used map[string]time.Time
	if err := json.Unmarshal(data, &used); err != nil {
		t.Fatal(err)
	}
	return used
}

// TestFlushWritesAUseThatWaited proves that a use made while the file is held
// reaches the file at a stop, with the use the file already has for another key.
func TestFlushWritesAUseThatWaited(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	k, h, dir := newFlushKeys(t, clock, io.Discard)
	first, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := k.Create("second", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	writeUsed(t, dir, map[string]time.Time{second.ID: t0})

	h.held = true
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check during the hold = %v, %v; want the key to match", verdict, err)
	}
	h.held = false
	if err := k.Flush(context.Background()); err != nil {
		t.Fatalf("Flush = %v", err)
	}

	got := readUsed(t, dir)
	if !got[first.ID].Equal(t0) {
		t.Errorf("the first key's last use in the file = %v, want %v", got[first.ID], t0)
	}
	if !got[second.ID].Equal(t0) {
		t.Errorf("the second key's last use in the file = %v, want the file's %v", got[second.ID], t0)
	}
}

// TestFlushKeepsAFileThatCannotBeRead proves that a stop never writes over a
// file that it could not read, and that it logs the lost uses without a path.
func TestFlushKeepsAFileThatCannotBeRead(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	clock := func() time.Time { return t0 }
	var logs bytes.Buffer
	k, h, dir := newFlushKeys(t, clock, &logs)
	_, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	writeUsed(t, dir, map[string]time.Time{})
	before, err := os.ReadFile(filepath.Join(dir, usedFileName))
	if err != nil {
		t.Fatal(err)
	}

	h.held = true
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check during the hold = %v, %v; want the key to match", verdict, err)
	}
	if err := k.Flush(context.Background()); err != nil {
		t.Fatalf("Flush = %v, want nil for a file that cannot be read", err)
	}

	after, err := os.ReadFile(filepath.Join(dir, usedFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the file changed while it could not be read: %s", after)
	}
	if !strings.Contains(logs.String(), "the daemon stops and cannot read the last use of the API keys") {
		t.Errorf("the log has no line about the lost uses: %s", logs.String())
	}
	if strings.Contains(logs.String(), dir) {
		t.Errorf("the log holds the folder of the home: %s", logs.String())
	}
}

// TestFlushReadsNothingWithoutAWaitingUse proves that a stop reads no file and
// makes no file when no use waits.
func TestFlushReadsNothingWithoutAWaitingUse(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	k, h, dir := newFlushKeys(t, func() time.Time { return t0 }, io.Discard)
	if _, _, err := k.Create("first", ScopeInference); err != nil {
		t.Fatal(err)
	}
	if err := k.Flush(context.Background()); err != nil {
		t.Fatalf("Flush = %v", err)
	}
	if h.reads != 0 {
		t.Errorf("Flush read the file %d times, want 0", h.reads)
	}
	if _, err := os.Stat(filepath.Join(dir, usedFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Flush made the file of the last uses: %v", err)
	}
}

// TestFlushMakesOneTryWhenTheContextHasEnded proves that a stop with an ended
// context makes one real read of the file, with no wait, even when the last
// try failed less than a second before. Retry would skip that read.
func TestFlushMakesOneTryWhenTheContextHasEnded(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	k, h, dir := newFlushKeys(t, clock, io.Discard)
	first, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	h.held = true
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check during the hold = %v, %v; want the key to match", verdict, err)
	}

	// The last try failed at t0. The file reads now, and the gap of a retry
	// has not passed.
	now = t0.Add(500 * time.Millisecond)
	h.held = false
	before := h.reads
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := k.Flush(ctx); err != nil {
		t.Fatalf("Flush = %v", err)
	}
	if n := h.reads - before; n != 1 {
		t.Errorf("Flush with an ended context read the file %d times, want 1", n)
	}
	if got := readUsed(t, dir); !got[first.ID].Equal(t0) {
		t.Errorf("the file holds %v for the first key, want %v", got[first.ID], t0)
	}
}

// TestTheErrorOfFlushHoldsNoPath proves that a write that fails at a stop is an
// error, and that the error does not hold the folder of the home.
func TestTheErrorOfFlushHoldsNoPath(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	clock := func() time.Time { return t0 }
	k, _, dir := newFlushKeys(t, clock, io.Discard)
	_, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	// The folder of the file does not exist, so every write fails.
	k.usedFile = store.NewFile(filepath.Join(dir, "missing", usedFileName),
		store.FileOptions{Damaged: store.ReplaceDamaged, Now: clock})
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check = %v, %v; want the key to match", verdict, err)
	}

	err = k.Flush(context.Background())
	if err == nil {
		t.Fatal("Flush = nil, want the error of the failed write")
	}
	if strings.Contains(err.Error(), dir) {
		t.Errorf("the error holds the folder of the home: %v", err)
	}
}

// TestAUseThatWaitedIsWrittenWhenTheFileReads proves that a use that waited is
// saved at the first check after the file can be read, not at the next minute.
func TestAUseThatWaitedIsWrittenWhenTheFileReads(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	k, h, dir := newFlushKeys(t, clock, io.Discard)
	first, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	h.held = true
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check during the hold = %v, %v; want the key to match", verdict, err)
	}
	h.held = false
	now = t0.Add(2 * time.Second)
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check after the hold = %v, %v; want the key to match", verdict, err)
	}
	if got := readUsed(t, dir); !got[first.ID].Equal(t0) {
		t.Errorf("the file holds %v for the first key, want the use of %v", got[first.ID], t0)
	}
}

// TestListWaitsOnceForTheLastUses proves that List waits once for a held file
// without a lock, and that the use it waited for is in the answer.
func TestListWaitsOnceForTheLastUses(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	now := t0
	clock := func() time.Time { return now }
	k, h, _ := newFlushKeys(t, clock, io.Discard)
	first, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	h.held = true
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check during the hold = %v, %v; want the key to match", verdict, err)
	}

	// The read of List needs a gap after the last try. The clock moves on.
	now = t0.Add(2 * time.Second)
	waits := 0
	k.waitUsed = func(string) error {
		waits++
		if !k.mu.TryLock() {
			t.Error("List holds mu while it waits for the file")
		} else {
			k.mu.Unlock()
		}
		h.held = false
		return nil
	}
	infos, err := k.List()
	if err != nil {
		t.Fatal(err)
	}
	if waits != 1 {
		t.Errorf("the first List waited %d times, want 1", waits)
	}
	if len(infos) != 1 || infos[0].ID != first.ID || !infos[0].LastUsed.Equal(t0) {
		t.Errorf("List = %+v, want the first key used at %v", infos, t0)
	}

	if _, err := k.List(); err != nil {
		t.Fatal(err)
	}
	if waits != 1 {
		t.Errorf("the second List waited again: %d waits, want 1", waits)
	}
}

// TestADamagedLastUseFileIsReplaced proves that a damaged file of the last uses
// is replaced by the next save, and that the log says so.
func TestADamagedLastUseFileIsReplaced(t *testing.T) {
	t0 := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	clock := func() time.Time { return t0 }
	var logs bytes.Buffer
	k, _, dir := newFlushKeys(t, clock, &logs)
	first, value, err := k.Create("first", ScopeInference)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, usedFileName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, verdict, err := k.Check(value); err != nil || verdict != KeyMatched {
		t.Fatalf("Check = %v, %v; want the key to match", verdict, err)
	}
	if got := readUsed(t, dir); !got[first.ID].Equal(t0) {
		t.Errorf("the file holds %v for the first key, want %v", got[first.ID], t0)
	}
	if !strings.Contains(logs.String(), "the last use of the API keys is damaged") {
		t.Errorf("the log has no warning of the damaged file: %s", logs.String())
	}
}
