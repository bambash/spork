package fleet

import (
	"context"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// versionedInstalls is an Installs that reports the copy of its inner list
// with the given version. The fake engine reports the version of Spork, so a
// test that needs another version sets it here.
type versionedInstalls struct {
	Installs
	version string
}

// Installation returns the copy of the inner list, with the version of the test.
func (v versionedInstalls) Installation(ctx context.Context, id engine.ID) (engine.Installation, engine.Capabilities, error) {
	inst, caps, err := v.Installs.Installation(ctx, id)
	inst.Version = v.version
	return inst, caps, err
}

// withEngineVersion makes the fleet find the copy of the engine at the given version.
func withEngineVersion(version string) func(*Deps) {
	return func(d *Deps) {
		d.Installs = versionedInstalls{Installs: d.Installs, version: version}
	}
}

func TestTheInstanceHoldsTheEngineVersion(t *testing.T) {
	h := newHarness(t, withEngineVersion("0.9.0"))
	started := h.start(nil)
	if got := h.get(started.ID).EngineVersion; got != "0.9.0" {
		t.Fatalf("EngineVersion = %q, want 0.9.0", got)
	}
	if got := h.savedState().Instances[0].Instance.EngineVersion; got != "0.9.0" {
		t.Errorf("saved EngineVersion = %q, want 0.9.0", got)
	}
}

func TestTheEngineVersionOutlivesARestart(t *testing.T) {
	h := newHarness(t, withEngineVersion("0.9.0"))
	ready := h.readyDemo()
	h = h.restart()
	if got := h.get(ready.ID).EngineVersion; got != "0.9.0" {
		t.Errorf("after the restart: EngineVersion = %q, want 0.9.0", got)
	}
}

func TestAQueuedReplacementHoldsTheEngineVersion(t *testing.T) {
	h, rig := newReplaceRig(t, withEngineVersion("0.9.0"))
	old := h.readyDemo()
	rig.inFlight.Store(0)
	queued, err := h.replaceWith(otherModel, old.ID)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if queued.State != apitypes.InstanceQueued {
		t.Fatalf("state = %s, want queued", queued.State)
	}
	if queued.EngineVersion != "0.9.0" {
		t.Errorf("queued EngineVersion = %q, want 0.9.0", queued.EngineVersion)
	}
}
