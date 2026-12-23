package fleet

import (
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// While the saved launch settings cannot be read, a start is refused before
// anything stops. The model that runs keeps serving, and nothing is drained,
// stopped or reserved. A start with explicit settings is refused too: the
// saved ones would be merged with them or replaced. The start goes on when the
// file can be read.
func TestAStartIsRefusedBeforeAnythingStopsWhileTheSavedSettingsCannotBeRead(t *testing.T) {
	h := newHarness(t)
	started := h.start(nil)
	h.untilState(started.ID, apitypes.InstanceReady)
	stopsBefore := len(h.procs.stops())

	var held atomic.Bool
	held.Store(true)
	file := store.NewFile(filepath.Join(h.layout.StateDir(), savedSettingsFile), store.FileOptions{
		Damaged: store.MoveDamagedAside, MaxBytes: savedSettingsMaxBytes, Now: tickingNow(), ReadFile: heldReader(&held),
	})
	h.m.saved = openSavedSettingsWith(file, tickingNow(), slog.New(slog.DiscardHandler))

	if err := h.m.CheckLoad(t.Context(), Want{Model: otherModel}); !refusedUnread(err) {
		t.Errorf("CheckLoad = %v, want the refusal of a file that cannot be read", err)
	}
	if err := h.m.PrepareLoad(t.Context(), Want{Model: otherModel}); !refusedUnread(err) {
		t.Errorf("PrepareLoad = %v, want the refusal of a file that cannot be read", err)
	}
	if _, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID); !refusedUnread(err) {
		t.Errorf("Swap = %v, want the refusal of a file that cannot be read", err)
	}
	if _, err := h.m.Start(t.Context(), StartRequest{Model: otherModel, Replace: started.ID}); !refusedUnread(err) {
		t.Errorf("Start with a replacement = %v, want the refusal of a file that cannot be read", err)
	}
	if _, err := h.m.Start(t.Context(), StartRequest{Model: otherModel, Options: map[string]any{"context": 2048}}); !refusedUnread(err) {
		t.Errorf("Start with explicit settings = %v, want the refusal of a file that cannot be read", err)
	}

	if got := h.get(started.ID); got.State != apitypes.InstanceReady {
		t.Errorf("the running instance is %s, want ready", got.State)
	}
	if n := len(h.procs.stops()); n != stopsBefore {
		t.Errorf("%d stops after the refusals, want %d", n, stopsBefore)
	}

	held.Store(false)
	if _, err := h.m.Swap(t.Context(), Want{Model: otherModel}, started.ID); err != nil {
		t.Errorf("Swap after the file can be read: %v", err)
	}
}
