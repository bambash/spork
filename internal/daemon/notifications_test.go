package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/notify"
)

func TestNotificationsFollowTheFleet(t *testing.T) {
	at := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	w := &wiring{
		layout: config.Layout{Home: t.TempDir()},
		log:    testLogger(&syncBuffer{}),
		clock:  &fakeClock{now: at},
		hub:    events.NewHub(),
	}
	if err := os.MkdirAll(w.layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	center := startNotifications(t.Context(), w)
	w.hub.Publish(apitypes.TopicFleetInstance, apitypes.Instance{
		ID: "i-1", Model: "gguf-tern-9b-0a1b2c3d", ModelName: "Tern 9B",
		State: apitypes.InstanceFailed, Failure: &apitypes.InstanceFailure{Class: "out_of_memory"},
	})
	deadline := time.Now().Add(5 * time.Second)
	for center.List(t.Context()).Unread == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the failed load raised no notification")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(w.stops) != 1 {
		t.Fatalf("shutdown steps = %d, want the notifications", len(w.stops))
	}
	if err := w.stops[0].stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	again := notify.Open(notify.Options{Path: filepath.Join(w.layout.StateDir(), notify.FileName)})
	list := again.List(t.Context())
	if len(list.Notifications) != 1 || list.Notifications[0].Kind != apitypes.NotifyKindLoadFailed {
		t.Errorf("saved list = %+v, want the load failure", list)
	}
}
