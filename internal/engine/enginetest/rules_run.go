package enginetest

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// callTimeout bounds one question to an adapter, so an adapter that hangs
// fails the test and does not block it.
const callTimeout = 10 * time.Second

// serve starts an HTTP server on loopback with the handler of a fixture,
// and calls ask with its endpoint.
func serve(handler http.Handler, ask func(ctx context.Context, ep engine.Endpoint)) {
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	ask(ctx, engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(Key)})
}

// silent starts a listener on loopback that closes every connection with no
// answer, as an engine does before its HTTP server runs. The port belongs
// to the test for as long as the listener is open, so no request can reach
// another program.
func silent(ctx context.Context) (ep engine.Endpoint, stop func(), err error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return engine.Endpoint{}, nil, fmt.Errorf("listen on loopback: %w", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	stop = func() {
		_ = ln.Close()
		<-done
	}
	return engine.Endpoint{BaseURL: "http://" + ln.Addr().String(), Key: engine.NewSecret(Key)}, stop, nil
}

// checkReady: the adapter reads each state of the fixtures. An engine that
// does not answer yet is starting, and a caller that gave up gets an error.
func checkReady(h *harness, r *report) {
	var ready http.Handler
	for _, c := range h.fx.Ready {
		if ready == nil && !c.WantErr && c.Want.State == engine.StateReady {
			ready = c.Handler
		}
		serve(c.Handler, func(ctx context.Context, ep engine.Endpoint) {
			got, err := h.e.Ready(ctx, ep)
			switch {
			case c.WantErr && err == nil:
				r.failf("%s: Ready gave no error for a reply that cannot be read", c.Name)
			case c.WantErr:
			case err != nil:
				r.failf("%s: Ready gave an error: %v", c.Name, err)
			default:
				for _, d := range diffReadiness(got, c.Want) {
					r.failf("%s: %s", c.Name, d)
				}
			}
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	ep, stop, err := silent(ctx)
	if err != nil {
		r.failf("start a listener for the test: %v", err)
		return
	}
	got, err := h.e.Ready(ctx, ep)
	stop()
	switch {
	case err != nil:
		r.failf("Ready gave an error for an engine that does not answer yet: %v. It must give the state %q", err, engine.StateStarting)
	case got.State != engine.StateStarting:
		r.failf("Ready gave the state %q for an engine that does not answer yet, want %q", got.State, engine.StateStarting)
	}

	serve(ready, func(_ context.Context, ep engine.Endpoint) {
		ended, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := h.e.Ready(ended, ep); err == nil {
			r.failf("Ready gave no error after its context ended")
		}
	})
}

func diffReadiness(got, want engine.Readiness) []string {
	var out []string
	if got.State != want.State {
		out = append(out, fmt.Sprintf("state = %q, want %q", got.State, want.State))
	}
	if !sameFloat(got.Progress, want.Progress) {
		out = append(out, fmt.Sprintf("progress = %v, want %v", got.Progress, want.Progress))
	}
	if p, ok := got.Progress.Get(); ok && (math.IsNaN(p) || p < 0 || p > 1) {
		out = append(out, fmt.Sprintf("progress = %v, want a number from 0 to 1", p))
	}
	if got.ContextLength != want.ContextLength {
		out = append(out, fmt.Sprintf("context length = %d, want %d", got.ContextLength, want.ContextLength))
	}
	if want.Detail != "" && got.Detail != want.Detail {
		out = append(out, fmt.Sprintf("detail = %q, want %q", got.Detail, want.Detail))
	}
	return out
}

// sameFloat compares two numbers that may be unknown. Two known numbers are
// the same when they differ by rounding only.
func sameFloat(a, b engine.Opt[float64]) bool {
	x, okA := a.Get()
	y, okB := b.Get()
	if !okA || !okB {
		return okA == okB
	}
	return math.Abs(x-y) <= 1e-9*math.Max(1, math.Abs(y))
}

// checkMetrics: the adapter reads each reply of the fixtures. A number that
// the engine did not report stays unknown, and never becomes 0.
func checkMetrics(h *harness, r *report) {
	for _, c := range h.fx.Metrics {
		serve(c.Handler, func(ctx context.Context, ep engine.Endpoint) {
			got, err := h.e.Metrics(ctx, ep)
			switch {
			case c.WantErr && err == nil:
				r.failf("%s: Metrics gave no error for a reply that cannot be read", c.Name)
			case c.WantErr:
				if got != (engine.Metrics{}) {
					r.failf("%s: Metrics gave numbers together with an error", c.Name)
				}
			case err != nil:
				r.failf("%s: Metrics gave an error: %v", c.Name, err)
			default:
				for _, d := range diffMetrics(got, c.Want) {
					r.failf("%s: %s", c.Name, d)
				}
			}
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	ep, stop, err := silent(ctx)
	if err != nil {
		r.failf("start a listener for the test: %v", err)
		return
	}
	got, err := h.e.Metrics(ctx, ep)
	stop()
	if err == nil {
		r.failf("Metrics gave no error for an engine that does not answer")
	}
	if got != (engine.Metrics{}) {
		r.failf("Metrics gave numbers for an engine that does not answer: a number that nobody reported must stay unknown")
	}

	// An engine that answers and reports nothing has no numbers either.
	nothing := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	serve(nothing, func(ctx context.Context, ep engine.Endpoint) {
		if got, err := h.e.Metrics(ctx, ep); err == nil && got != (engine.Metrics{}) {
			r.failf("Metrics gave numbers for an empty reply: a number that nobody reported must stay unknown, got %+v", got)
		}
	})
}

// diffMetrics compares every field of two snapshots.
func diffMetrics(got, want engine.Metrics) []string {
	var out []string
	vg, vw := reflect.ValueOf(got), reflect.ValueOf(want)
	for i := range vg.NumField() {
		name := vg.Type().Field(i).Name
		switch g := vg.Field(i).Interface().(type) {
		case engine.Opt[int64]:
			if w, _ := vw.Field(i).Interface().(engine.Opt[int64]); g != w {
				out = append(out, fmt.Sprintf("%s = %v, want %v", name, g, w))
			}
		case engine.Opt[float64]:
			if w, _ := vw.Field(i).Interface().(engine.Opt[float64]); !sameFloat(g, w) {
				out = append(out, fmt.Sprintf("%s = %v, want %v", name, g, w))
			}
		case int:
			if w, _ := vw.Field(i).Interface().(int); g != w {
				out = append(out, fmt.Sprintf("%s = %d, want %d", name, g, w))
			}
		default:
			out = append(out, fmt.Sprintf("%s has a type that the contract test cannot compare", name))
		}
	}
	return out
}

// status returns a Windows exit status the way the os package reports it.
func status(code uint32) int { return int(code) }

// checkExit: a clean exit is clean, the exits of the fixtures have their
// class, and every answer is a class that Spork knows.
func checkExit(h *harness, r *report) {
	if got := h.e.ClassifyExit(0, ""); got != engine.ExitClean {
		r.failf("ClassifyExit(0, \"\") = %q, want %q", got, engine.ExitClean)
	}
	for _, c := range h.fx.Exits {
		if got := h.e.ClassifyExit(c.Code, c.LogTail); got != c.Want {
			r.failf("%s: ClassifyExit(%d, log) = %q, want %q", c.Name, c.Code, got, c.Want)
		}
	}
	known := map[engine.ExitClass]bool{
		engine.ExitClean: true, engine.ExitRefusedSetting: true, engine.ExitOutOfMemory: true,
		engine.ExitMissingLibrary: true, engine.ExitPortInUse: true, engine.ExitCrash: true, engine.ExitUnknown: true,
	}
	codes := []int{0, 1, 2, -1, 78, 137, status(0xC0000005), status(0xC0000135)}
	tails := []string{"", "out of memory", "address already in use", "enginetest: a line that means nothing"}
	for _, code := range codes {
		for _, tail := range tails {
			got := h.e.ClassifyExit(code, tail)
			if !known[got] {
				r.failf("ClassifyExit(%d, %q) = %q, which is not a class that Spork knows", code, tail, got)
			}
			if h.e.ClassifyExit(code, tail) != got {
				r.failf("ClassifyExit(%d, %q) gives two different answers", code, tail)
			}
		}
	}
}

// checkConcurrentUse: several goroutines can use one adapter at once and
// get the same answers. Run the test with the race detector to find shared
// state that the answers do not show.
func checkConcurrentUse(h *harness, r *report) {
	_, want, ok := h.plan(r)
	if !ok {
		return
	}
	const workers, rounds = 8, 25
	failures := make(chan string, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range rounds {
				got, err := h.e.Plan(context.Background(), h.request())
				if err != nil {
					failures <- fmt.Sprintf("Plan gave an error while several goroutines used the adapter: %v", err)
					return
				}
				if !reflect.DeepEqual(got, want) {
					failures <- "Plan gave another plan while several goroutines used the adapter"
					return
				}
				h.e.Schema(h.fx.Capabilities)
				h.e.ManagedKeys()
				h.e.RefusedKeys()
				h.e.Formats()
				h.e.ClassifyExit(1, "")
			}
		})
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		r.failf("%s", failure)
	}
}
