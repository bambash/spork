package daemon

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/bambash/spork/internal/notify"
)

// notifyBuffer is the room of the subscription of the notifications. A burst
// beyond it drops the oldest events: a source then misses one change.
const notifyBuffer = 64

// startNotifications opens the notifications in the state folder and keeps
// them up to date from the events of the fleet and of the downloads until
// the shutdown. Every change of the list goes out on the event hub.
func startNotifications(ctx context.Context, w *wiring) *notify.Center {
	center := notify.Open(notify.Options{
		Path:   filepath.Join(w.layout.StateDir(), notify.FileName),
		Events: w.hub,
		Now:    w.clock.Now,
		Logger: w.log,
	})
	sub := w.hub.Subscribe(notify.FollowTopics(), notifyBuffer)
	done := make(chan struct{})
	go func() {
		defer close(done)
		center.Follow(ctx, sub)
	}()
	w.onShutdown("notifications", func(stopCtx context.Context) error {
		sub.Close()
		select {
		case <-done:
			return nil
		case <-stopCtx.Done():
			return fmt.Errorf("wait for the notifications: %w", stopCtx.Err())
		}
	})
	return center
}
