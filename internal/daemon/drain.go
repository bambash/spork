package daemon

import (
	"context"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/gateway"
)

// drainPoll is the time between two looks at the count of the gateway
// requests in flight while a stop waits for them.
const drainPoll = 100 * time.Millisecond

// drainer is what the stop asks of the gateway. *gateway.Demand has it.
type drainer interface {
	// Total returns the number of gateway requests in flight.
	Total() int
	// BeginStop makes the gateway take no new request for a model.
	BeginStop()
	// CutAll ends every request in flight and returns their number.
	CutAll() int
}

var _ drainer = (*gateway.Demand)(nil)

// drain runs before anything shuts down. From now on the gateway takes no
// new request for a model and starts no load. drain waits until the gateway
// requests in flight have ended, up to the wait of the stop request, and
// then cuts the rest: a streamed reply ends with an error event. ctx ends at
// a signal, which ends the wait at once, as a stop with no wait and a second
// stop request do. With no request in flight drain returns at once, so such
// a stop is as fast as one without the wait.
//
// drain writes the outcome to the stop record before it returns, for every
// stop, so the command line can say what the wait did.
func (w *wiring) drain(ctx context.Context) {
	// A queued load is canceled first. Otherwise the end of the last reply
	// could start it while the daemon stops.
	w.daemon.cancelQueuedLoad()
	start := w.clock.Now()
	rec := apitypes.DaemonStopRecord{PID: w.pid}
	defer func() {
		rec.WaitedMS = w.clock.Now().Sub(start).Milliseconds()
		w.writeStopRecord(rec)
	}()
	g := w.daemon.drainerOf()
	if g == nil {
		return
	}
	g.BeginStop()
	n := g.Total()
	rec.InFlight = n
	if limit := w.daemon.waitLimit(); n > 0 && limit > 0 {
		w.log.InfoContext(ctx, "the daemon waits for the gateway requests in flight before it stops",
			"in_flight", n, "wait", limit)
		w.waitForRequests(ctx, g, start, limit)
	}
	rec.Cut = g.CutAll()
	if n > 0 {
		w.log.Info("the gateway requests in flight are over",
			"in_flight_at_stop", n, "cut", rec.Cut, "waited", w.clock.Now().Sub(start))
	}
}

// writeStopRecord writes the stop record of the home. A failed write does
// not stop the shutdown: the command line then makes no claim about replies.
func (w *wiring) writeStopRecord(rec apitypes.DaemonStopRecord) {
	if err := client.WriteStopRecord(w.layout, rec); err != nil {
		w.log.Warn("the stop record could not be written", "error", err)
	}
}

// unloadEngines stops every instance when a stop asked for it. It runs after
// drain, so the unload cuts no reply that the wait let run. The daemon does
// it, because the command line cannot reach the daemon once it has stopped.
// It runs even when ctx has ended: it is part of the stop.
func (w *wiring) unloadEngines(ctx context.Context) {
	unload := w.daemon.unloaderIfAsked()
	if unload == nil {
		return
	}
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
	defer cancel()
	if err := unload(uctx); err != nil {
		w.log.WarnContext(ctx, "the daemon could not unload every model before it stopped", "error", err)
	}
}

// waitForRequests waits until no gateway request is in flight, until limit
// has passed since start, until ctx ends, or until the stop must cut at
// once.
func (w *wiring) waitForRequests(ctx context.Context, g drainer, start time.Time, limit time.Duration) {
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-w.daemon.cutNow:
			cancel()
		case <-waitCtx.Done():
		}
	}()
	for g.Total() > 0 {
		select {
		case <-w.daemon.cutNow:
			return
		case <-waitCtx.Done():
			return
		default:
		}
		left := limit - w.clock.Now().Sub(start)
		if left <= 0 {
			return
		}
		if err := w.clock.Sleep(waitCtx, min(drainPoll, left)); err != nil {
			return
		}
	}
}
