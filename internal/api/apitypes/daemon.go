package apitypes

// DaemonStopWaitDefault is the wait of a stop request without the field
// wait_seconds, in seconds: two minutes.
const DaemonStopWaitDefault = 120

// DaemonStopWaitMax is the longest wait that a stop request may ask for, in
// seconds: one hour.
const DaemonStopWaitMax = 3600

// DaemonStopRequest is the body of POST /api/v1/daemon/stop. The body can be
// left out, and so can the field: the wait is then DaemonStopWaitDefault.
type DaemonStopRequest struct {
	// WaitSeconds is how long the daemon lets the gateway requests in flight
	// run before it cuts them, from 0 to DaemonStopWaitMax. 0 cuts them at
	// once. nil, the field left out, means DaemonStopWaitDefault.
	WaitSeconds *int `json:"wait_seconds,omitempty"`
	// Engines asks the daemon to unload every instance after the wait, so
	// that no engine runs when the daemon has ended. The daemon does it,
	// because the command line cannot reach it after the wait.
	Engines bool `json:"engines,omitempty"`
}

// DaemonStopAnswer is the answer to POST /api/v1/daemon/stop.
type DaemonStopAnswer struct {
	// InFlight is the number of gateway requests in flight when the daemon
	// took the request.
	InFlight int `json:"in_flight"`
	// WaitSeconds is how long the daemon lets them run. It is 0 when no
	// request is in flight, and when a stop waits already: a second stop
	// request ends that wait, and the daemon cuts the requests at once.
	WaitSeconds int `json:"wait_seconds"`
}

// DaemonStopRecord is the content of the file stop.json in the run folder.
// The daemon writes it when its stop has ended its wait and cut the rest,
// before it removes the run file. The command line reads it after the
// daemon has ended. It is a file, not the answer of a route: no request
// carries it.
type DaemonStopRecord struct {
	// PID is the process ID of the daemon that wrote the record. The command
	// line uses it to refuse the record of another daemon.
	PID int `json:"pid"`
	// InFlight is the number of gateway requests in flight when the stop
	// began.
	InFlight int `json:"in_flight"`
	// Cut is the number of gateway requests that the stop cut. A request
	// that ended inside the wait is not counted.
	Cut int `json:"cut"`
	// WaitedMS is the time that the daemon waited, in milliseconds.
	WaitedMS int64 `json:"waited_ms"`
}
