package fleet

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
)

// keyProbe counts the questions that a scripted adapter gets: the key
// question and Ready.
type keyProbe struct {
	asks, readies atomic.Int32
}

// scriptKey puts a scripted adapter in the place of the fake one. Its key
// question gives the answer of checks and counts it. Its Ready gives the
// answer of ready and counts it.
func scriptKey(t *testing.T, probe *keyProbe, checks func(engine.Endpoint) (bool, error), ready func(engine.Endpoint) (engine.Readiness, error)) func(*Deps) {
	return scripted(t, &scriptedEngine{
		checks: func(ep engine.Endpoint) (bool, error) {
			probe.asks.Add(1)
			return checks(ep)
		},
		ready: func(_ int, ep engine.Endpoint) (engine.Readiness, error) {
			probe.readies.Add(1)
			return ready(ep)
		},
	})
}

// answerWith returns a key question that gives ok and err.
func answerWith(ok bool, err error) func(engine.Endpoint) (bool, error) {
	return func(engine.Endpoint) (bool, error) { return ok, err }
}

// readyAnswer is the answer of an engine that is ready.
func readyAnswer(engine.Endpoint) (engine.Readiness, error) {
	return engine.Readiness{State: engine.StateReady}, nil
}

// unreadableTable makes the process table fail, as a system that cannot list
// its processes does.
func unreadableTable(p *fakeProcs) {
	p.listErr = errors.New("the pretend system cannot list its processes")
}

// keylessEngine hides the key question of its adapter. The fleet then sees an
// adapter without the method.
type keylessEngine struct{ engine.Engine }

// keyless puts an adapter without a key question in the place of the fake one.
func keyless(t *testing.T) func(*Deps) {
	return func(d *Deps) {
		inner, err := d.Engines.Get(engine.Fake)
		if err != nil {
			t.Fatalf("find the fake adapter: %v", err)
		}
		d.Engines = mustRegistry(t, keylessEngine{inner})
	}
}

// TestATakeOverWithoutAProofNeedsAnAnswerForTheKey: a record that does not
// prove its process is taken over only when the server on its port refuses a
// request without the key and takes the same request with it (D1381). Any other
// answer leaves the process running, with no stop, and no Ready question.
//
// A record with no proof and a process table that cannot name the program is
// left running with no key question (decision 4 of the issue). A record with
// another saved boot ID ends before this question (D91).
func TestATakeOverWithoutAProofNeedsAnAnswerForTheKey(t *testing.T) {
	starts := map[string]struct {
		saved, now string
		// noBoot makes the boot ID of now unreadable.
		noBoot     bool
		unreadable bool
		// asked says whether the key question is asked.
		asked bool
	}{
		"no saved boot ID":                   {saved: "", now: "boot-a", asked: true},
		"no saved boot ID, unreadable table": {saved: "", now: "boot-a", unreadable: true},
		"same boot ID, unreadable table":     {saved: "boot-a", now: "boot-a", unreadable: true, asked: true},
		"saved boot ID, no boot ID now":      {saved: "boot-a", noBoot: true, asked: true},
		"no saved boot ID, no boot ID now":   {saved: "", noBoot: true, asked: true},
	}
	answers := map[string]struct {
		checks  func(engine.Endpoint) (bool, error)
		keyless bool
		ready   bool
	}{
		"the key is taken":   {checks: answerWith(true, nil), ready: true},
		"the key is refused": {checks: answerWith(false, nil)},
		"an error":           {checks: answerWith(false, errors.New("the server did not answer"))},
		"no key question":    {keyless: true},
	}
	for sName, st := range starts {
		for aName, ans := range answers {
			t.Run(sName+", "+aName, func(t *testing.T) {
				first := newHarness(t, onBoot(st.saved))
				ready, _ := readyThenClosed(first)
				if st.unreadable {
					first.procs.set(unreadableTable)
				}
				probe := &keyProbe{}
				change := scriptKey(t, probe, ans.checks, readyAnswer)
				if ans.keyless {
					change = keyless(t)
				}
				now := onBoot(st.now)
				if st.noBoot {
					now = noBootID
				}
				second := first.restart(now, change)
				got := second.get(ready.ID)
				if !st.asked {
					// Without the question, no answer can take the engine over.
					wantFailure(t, got, apitypes.FailureLeftRunning, engine.ExitUnknown)
					if n := probe.asks.Load(); n != 0 {
						t.Errorf("the key question was asked %d times, want none", n)
					}
				}
				if ans.ready && st.asked {
					if got.State != apitypes.InstanceReady || got.Failure != nil {
						t.Fatalf("the instance = state %s, failure %+v, want it ready: %s", got.State, got.Failure, second.logs.String())
					}
					if n := len(second.procs.stops()); n != 0 {
						t.Errorf("%d stops, want none", n)
					}
					if serving := second.m.Serving(); len(serving) != 1 {
						t.Errorf("Serving = %d entries, want the taken-over engine", len(serving))
					}
					return
				}
				wantFailure(t, got, apitypes.FailureLeftRunning, engine.ExitUnknown)
				if n := len(second.procs.stops()); n != 0 {
					t.Errorf("%d stops, want none", n)
				}
				if !second.procs.Alive(firstEngine) {
					t.Error("the fleet ended a process that it did not prove")
				}
				if n := len(second.m.Serving()); n != 0 {
					t.Errorf("Serving = %d entries, want none", n)
				}
				if n := probe.readies.Load(); n != 0 {
					t.Errorf("Ready was asked %d times for an engine that was left, want none", n)
				}
			})
		}
	}
}

// TestAProvenTakeOverAsksNoKeyQuestion: a record whose identity is proven by
// an equal boot ID, or by a system that needs no boot ID, takes over with no
// key question.
func TestAProvenTakeOverAsksNoKeyQuestion(t *testing.T) {
	for name, boot := range map[string]string{"an equal boot ID": "boot-a", "a system with no boot ID": ""} {
		t.Run(name, func(t *testing.T) {
			first := newHarness(t, onBoot(boot))
			ready, _ := readyThenClosed(first)
			probe := &keyProbe{}
			second := first.restart(onBoot(boot), scriptKey(t, probe, answerWith(false, errors.New("must not be asked")), readyAnswer))
			got := second.get(ready.ID)
			if got.State != apitypes.InstanceReady || got.Failure != nil {
				t.Fatalf("the instance = state %s, failure %+v, want it ready", got.State, got.Failure)
			}
			if n := probe.asks.Load(); n != 0 {
				t.Errorf("the key question was asked %d times, want none", n)
			}
		})
	}
}

// TestAReadyEngineIsTakenOverWhenTheProcessTableCannotBeRead: a proven
// identity and an answer for the key take the place of the program name when
// the process table cannot name the program. The engine is then taken over,
// with no stop.
func TestAReadyEngineIsTakenOverWhenTheProcessTableCannotBeRead(t *testing.T) {
	boots := map[string]string{"an equal boot ID": "boot-a", "a system with no boot ID": ""}
	tables := map[string]func(*fakeProcs){
		"an unreadable table":  unreadableTable,
		"a table with no name": func(p *fakeProcs) { p.unnamed = true },
	}
	for bName, boot := range boots {
		for tName, table := range tables {
			t.Run(bName+", "+tName, func(t *testing.T) {
				first := newHarness(t, onBoot(boot))
				ready, _ := readyThenClosed(first)
				first.procs.set(table)
				probe := &keyProbe{}
				second := first.restart(onBoot(boot), scriptKey(t, probe, answerWith(true, nil), readyAnswer))
				got := second.get(ready.ID)
				if got.State != apitypes.InstanceReady || got.Failure != nil {
					t.Fatalf("the instance = state %s, failure %+v, want it ready: %s", got.State, got.Failure, second.logs.String())
				}
				if n := len(second.procs.stops()); n != 0 {
					t.Errorf("%d stops, want none", n)
				}
				if n := probe.asks.Load(); n != 1 {
					t.Errorf("the key question was asked %d times, want once", n)
				}
			})
		}
	}
}

// TestAnUncheckedEngineIsNeverStopped: an engine whose program cannot be read
// is never stopped by a take-over, whatever fails after its identity is
// proven. Each failure leaves the process running.
func TestAnUncheckedEngineIsNeverStopped(t *testing.T) {
	cases := map[string]struct {
		checks  func(engine.Endpoint) (bool, error)
		ready   func(engine.Endpoint) (engine.Readiness, error)
		dropKey bool
		ports   bool
	}{
		"no key file":              {checks: answerWith(true, nil), dropKey: true},
		"a port outside the range": {checks: answerWith(true, nil), ports: true},
		"no answer for the key":    {checks: answerWith(false, errors.New("the server did not answer"))},
		"a refused key":            {checks: answerWith(false, nil)},
		"no answer as ready": {
			checks: answerWith(true, nil),
			ready: func(engine.Endpoint) (engine.Readiness, error) {
				return engine.Readiness{}, errors.New("the server did not answer")
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			first := newHarness(t, onBoot("boot-a"))
			ready, _ := readyThenClosed(first)
			first.procs.set(unreadableTable)
			if tc.dropKey {
				if err := os.Remove(keyPath(first, ready.ID)); err != nil {
					t.Fatalf("remove the key file of the fleet: %v", err)
				}
			}
			readyFor := readyAnswer
			if tc.ready != nil {
				readyFor = tc.ready
			}
			probe := &keyProbe{}
			changes := []func(*Deps){onBoot("boot-a"), scriptKey(t, probe, tc.checks, readyFor)}
			if tc.ports {
				changes = append(changes, func(d *Deps) { d.Ports = config.Engines{PortMin: 1, PortMax: 2} })
			}
			second := first.restart(changes...)
			got := second.get(ready.ID)
			wantFailure(t, got, apitypes.FailureLeftRunning, engine.ExitUnknown)
			if n := len(second.procs.stops()); n != 0 {
				t.Errorf("%d stops, want none", n)
			}
			if !second.procs.Alive(firstEngine) {
				t.Error("the fleet ended a process whose program it could not read")
			}
			if n := len(second.m.Serving()); n != 0 {
				t.Errorf("Serving = %d entries, want none", n)
			}
		})
	}
}
