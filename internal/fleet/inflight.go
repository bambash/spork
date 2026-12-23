package fleet

import "time"

// inFlightEventInterval is the shortest time between two events of one
// instance that carry a new count of requests in flight. A client that sends
// many short requests must not flood the event stream. A change inside the
// interval goes out at its end, so the last count always arrives.
const inFlightEventInterval = time.Second

// InFlightChanged reads the count of the gateway requests of the instance
// from Deps.InFlight, puts it into the snapshot at once, and publishes the
// snapshot. Two such events of one instance are at least
// inFlightEventInterval apart. The gateway calls it after a request of the
// instance begins or ends. An instance that the fleet does not know is left
// alone.
func (m *Manager) InFlightChanged(instanceID string) {
	now := m.clock.Now()
	m.mu.Lock()
	in := m.findLocked(instanceID)
	if in == nil || m.closed {
		m.mu.Unlock()
		return
	}
	// The watcher of the engine looks at the log after each change, whether
	// the count moved or not.
	select {
	case in.nudge <- struct{}{}:
	default:
	}
	// The count is read under the mutex, so the last caller stores the last
	// count.
	n := m.inFlight(instanceID)
	if in.snap.InFlight == n {
		m.mu.Unlock()
		return
	}
	in.snap.InFlight = n
	if in.inFlightDue {
		m.mu.Unlock()
		return
	}
	if wait := inFlightEventInterval - now.Sub(in.lastEvent); wait > 0 {
		in.inFlightDue = true
		m.mu.Unlock()
		go m.sendInFlightLater(in, wait)
		return
	}
	m.queueLocked(in, now, false)
	m.mu.Unlock()
	m.flush()
}

// sendInFlightLater publishes the snapshot of the instance after wait, with
// the count of requests in flight of that time. It sends nothing when the
// Manager closes first.
func (m *Manager) sendInFlightLater(in *instance, wait time.Duration) {
	err := m.clock.Sleep(m.ctx, wait)
	m.mu.Lock()
	in.inFlightDue = false
	if err != nil || m.closed {
		m.mu.Unlock()
		return
	}
	in.snap.InFlight = m.inFlight(in.id)
	m.queueLocked(in, m.clock.Now(), false)
	m.mu.Unlock()
	m.flush()
}
