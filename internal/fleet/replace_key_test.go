package fleet

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
)

// keyLeak is a process manager whose start of a new engine fails with the
// engine key in its error, the way an engine that prints its settings would
// fail. Only the start after on is set makes that failure. The key is the one
// of a new instance folder: the key of the old model, skip, is never used.
type keyLeak struct {
	inner  Processes
	layout config.Layout
	on     atomic.Bool
	skip   string

	mu     sync.Mutex
	leaked string
}

// Start fails the start while on is set, and passes every other start on.
func (k *keyLeak) Start(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
	if !k.on.Load() {
		return k.inner.Start(ctx, spec)
	}
	key := k.newKey()
	if key == "" {
		return proc.Identity{}, fmt.Errorf("the test found no key to leak")
	}
	k.mu.Lock()
	k.leaked = key
	k.mu.Unlock()
	return proc.Identity{}, fmt.Errorf("the engine refused its settings with the key %s", key)
}

// Stop, Wait, Alive and Processes pass on to the inner process manager.
func (k *keyLeak) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	return k.inner.Stop(ctx, id, opts)
}

func (k *keyLeak) Wait(ctx context.Context, id proc.Identity) (int, bool, error) {
	return k.inner.Wait(ctx, id)
}

func (k *keyLeak) Alive(id proc.Identity) bool { return k.inner.Alive(id) }

func (k *keyLeak) Processes() ([]proc.Info, error) { return k.inner.Processes() }

// leakedKey returns the key that the failed start leaked, or "".
func (k *keyLeak) leakedKey() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.leaked
}

// newKey returns the key of an instance folder that is not the old key.
func (k *keyLeak) newKey() string {
	entries, err := os.ReadDir(k.layout.InstancesDir())
	if err != nil {
		return ""
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(k.layout.InstancesDir(), e.Name(), engine.KeyFileName))
		if err != nil {
			continue
		}
		if key := strings.TrimSpace(string(data)); len(key) >= 40 && key != k.skip {
			return key
		}
	}
	return ""
}

// TestAFailedStartLogsNoKeyThroughTheQueuedPath: the process start of a queued
// load fails with the engine key in its error. The key reaches neither the log
// nor the failure of the instance, because the start masks its errors.
func TestAFailedStartLogsNoKeyThroughTheQueuedPath(t *testing.T) {
	leak := &keyLeak{}
	h, _ := newReplaceRig(t, func(d *Deps) {
		leak.inner = d.Procs
		leak.layout = d.Layout
		d.Procs = leak
	})
	old := h.readyDemo()
	leak.skip = h.keyOf(old.ID)
	leak.on.Store(true)

	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	failed := h.untilState(queued.ID, apitypes.InstanceFailed)
	key := leak.leakedKey()
	if key == "" {
		t.Fatal("the test did not leak a key: the queued start was not reached")
	}
	// endQueued logs the failure after the state turns failed. The key check
	// runs after that line is written, or it proves nothing.
	h.eventually("the log line of the failed load", func() bool {
		return strings.Contains(h.logs.String(), "a queued load failed")
	})
	if logged := h.logs.String(); strings.Contains(logged, key) {
		t.Fatalf("the log holds the engine key:\n%s", logged)
	}
	if failed.Failure != nil && strings.Contains(failed.Failure.Message, key) {
		t.Fatalf("the failure of the instance holds the engine key: %q", failed.Failure.Message)
	}
	if !strings.Contains(h.logs.String(), engine.Mask) {
		t.Fatalf("the log has no mask where the key was:\n%s", h.logs.String())
	}
}
