package gateway

// Waiting returns the number of requests that wait for the load under way.
// The tests use it to know that every request waits.
func Waiting(d *Demand) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current == nil {
		return 0
	}
	return d.current.waiters
}

// Retiring reports whether a swap is about to stop the instance: its drain
// runs. The tests use it to send a request while the drain waits.
func Retiring(d *Demand, instanceID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.retiring[instanceID]
}
