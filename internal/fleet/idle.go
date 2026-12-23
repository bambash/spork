package fleet

import (
	"context"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

const (
	// noIdleLimit is what idleLeftLocked returns when idle unload does not
	// apply to an instance.
	noIdleLimit time.Duration = -1
	// touchEventInterval is the shortest time between two events of one
	// instance that carry only a newer time of the last use. A client that
	// sends many requests must not flood the event stream.
	touchEventInterval = time.Second
)

// serve waits while the instance is ready: until the process ends, somebody
// asks for the stop, or the Manager closes. Each of these wakes it. With an
// idle time in the policy and a model that is not pinned, serve also stops
// the instance once it has answered no gateway request for that time, and
// returns. A change of the policy makes it look again at once.
//
// With no idle limit serve waits on no clock, so a test clock moves past it.
func (m *Manager) serve(in *instance) {
	defer m.followHeld(in)()
	for {
		now := m.clock.Now()
		busy := m.inFlight(in.id) > 0
		m.mu.Lock()
		left, changed := m.idleLeftLocked(in, now, busy)
		if left == 0 {
			in.snap.StopReason = apitypes.StopReasonIdle
			m.markStopLocked(in, now)
			model := in.snap.Model
			m.mu.Unlock()
			m.log.Info("the fleet unloads an instance that answered no request for the idle time of its policy",
				"instance", in.id, "model", model)
			m.commit()
			return
		}
		m.mu.Unlock()

		ctx, cancel := context.WithCancel(in.wakeCtx)
		stop := context.AfterFunc(changed, cancel)
		if left == noIdleLimit {
			<-ctx.Done()
		} else {
			_ = m.clock.Sleep(ctx, left)
		}
		stop()
		cancel()
		if in.wakeCtx.Err() != nil {
			return
		}
	}
}

// idleLeftLocked returns how long the ready instance may still go without a
// gateway request, and the context that ends at the next change of the
// policy. It returns 0 when the instance has gone without a request for the
// whole idle time, and noIdleLimit when idle unload does not apply: the
// policy has no idle time, the model is pinned, a stop is asked for, or the
// Manager closes.
//
// The idle time counts from the newest of: the end of the last request, the
// time the instance became ready, and the time the fleet took the engine
// over. A request in flight is a use now. The caller holds the mutex.
func (m *Manager) idleLeftLocked(in *instance, now time.Time, busy bool) (time.Duration, context.Context) {
	limit := time.Duration(m.policy.IdleUnloadMinutes) * time.Minute
	switch {
	case limit <= 0, in.stopAsked, m.closed, m.pinnedLocked(in.snap.Model):
		return noIdleLimit, m.policyCtx
	case busy:
		return limit, m.policyCtx
	}
	last := in.started
	if in.snap.ReadyAt != nil {
		last = *in.snap.ReadyAt
	}
	if used := in.snap.LastUsedAt; used != nil && used.After(last) {
		last = *used
	}
	// A model is not unloaded the moment the daemon is back.
	if in.attachedAt.After(last) {
		last = in.attachedAt
	}
	return max(limit-now.Sub(last), 0), m.policyCtx
}

// Touch records that a gateway request of the instance has ended now. Idle
// unload counts from the newest such time. Touch leaves an instance alone
// that the fleet does not know or that is not ready.
//
// The daemon calls it from the observer of the gateway, on the goroutine of
// the request, so it does little: it sends an event at most once in
// touchEventInterval for each instance.
func (m *Manager) Touch(instanceID string) {
	now := m.clock.Now()
	at := now.UTC()
	m.mu.Lock()
	in := m.findLocked(instanceID)
	if in == nil || in.snap.State != apitypes.InstanceReady {
		m.mu.Unlock()
		return
	}
	in.snap.LastUsedAt = &at
	send := now.Sub(in.lastEvent) >= touchEventInterval
	if send {
		m.queueLocked(in, now, false)
	}
	m.mu.Unlock()
	if send {
		m.flush()
	}
}
