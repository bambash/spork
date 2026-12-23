package gateway

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// waitAnswer is one answer of Ready: an error, or a ready flag.
type waitAnswer struct {
	ready bool
	err   error
}

// waitFleet answers Ready and Loading from scripts. Each instance has a list
// of answers for Ready; the last answer repeats. Loading answers from its
// own list, and the last answer repeats too. The other methods are unused.
type waitFleet struct {
	mu      sync.Mutex
	ready   map[string][]waitAnswer
	loading []string
}

func (f *waitFleet) Targets() []Target                                  { return nil }
func (f *waitFleet) Models(context.Context) ([]Model, error)            { return nil, nil }
func (f *waitFleet) Swap(context.Context, Want, string) (string, error) { return "", nil }
func (f *waitFleet) CheckLoad(context.Context, Want) error              { return nil }
func (f *waitFleet) PrepareLoad(context.Context, Want) error            { return nil }
func (f *waitFleet) AliasOwners(string) ([]string, error)               { return nil, nil }
func (f *waitFleet) HasRecipe(string, string) (bool, error)             { return false, nil }

func (f *waitFleet) Ready(id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	answers := f.ready[id]
	if len(answers) == 0 {
		return false, errors.New("the instance is not known")
	}
	a := answers[0]
	if len(answers) > 1 {
		f.ready[id] = answers[1:]
	}
	return a.ready, a.err
}

func (f *waitFleet) Loading(Want) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.loading) == 0 {
		return ""
	}
	id := f.loading[0]
	if len(f.loading) > 1 {
		f.loading = f.loading[1:]
	}
	return id
}

// waitClock moves its time only when Sleep is called, by the time slept.
type waitClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *waitClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *waitClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return nil
}

// waitDemand builds a Demand over the fleet and the clock, with a poll of
// poll.
func waitDemand(t *testing.T, f Fleet, c Clock, poll time.Duration) *Demand {
	t.Helper()
	d, err := NewDemand(DemandOptions{Fleet: f, Enabled: true, Clock: c, Poll: poll, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("NewDemand: %v", err)
	}
	return d
}

var errFirstFailed = &LoadFailure{Class: "refused_setting", Code: "engine_exited", Marked: false}

func TestAwaitReadyFollowsALoadThatStartsAgain(t *testing.T) {
	f := &waitFleet{
		ready: map[string][]waitAnswer{
			"inst-1": {{err: errFirstFailed}},
			"inst-2": {{ready: false}, {ready: true}},
		},
		loading: []string{"inst-2"},
	}
	d := waitDemand(t, f, &waitClock{now: time.Unix(0, 0)}, time.Millisecond)
	if err := d.awaitReady(context.Background(), Want{ModelID: "model-a"}, "inst-1"); err != nil {
		t.Fatalf("awaitReady: %v, want nil: the second instance became ready", err)
	}
}

func TestAwaitReadyGivesTheFailureWhenNothingLoadsAgain(t *testing.T) {
	f := &waitFleet{
		ready:   map[string][]waitAnswer{"inst-1": {{err: errFirstFailed}}},
		loading: []string{""},
	}
	d := waitDemand(t, f, &waitClock{now: time.Unix(0, 0)}, time.Millisecond)
	err := d.awaitReady(context.Background(), Want{ModelID: "model-a"}, "inst-1")
	var failed *LoadFailure
	if !errors.As(err, &failed) || failed != errFirstFailed {
		t.Fatalf("awaitReady = %v, want the failure of the load", err)
	}
	var ended *endedInstance
	if !errors.As(err, &ended) || ended.id != "inst-1" {
		t.Fatalf("awaitReady = %v, want an error that names the instance inst-1", err)
	}
}

func TestAwaitReadyFollowsAtMostThreeInstances(t *testing.T) {
	f := &waitFleet{
		ready: map[string][]waitAnswer{
			"inst-1": {{err: errFirstFailed}},
			"inst-2": {{err: errFirstFailed}},
			"inst-3": {{err: errFirstFailed}},
			"inst-4": {{ready: true}},
		},
		loading: []string{"inst-2", "inst-3", "inst-4"},
	}
	d := waitDemand(t, f, &waitClock{now: time.Unix(0, 0)}, time.Millisecond)
	err := d.awaitReady(context.Background(), Want{ModelID: "model-a"}, "inst-1")
	var failed *LoadFailure
	if !errors.As(err, &failed) {
		t.Fatalf("awaitReady = %v, want the failure of the third instance after three instances", err)
	}
}

func TestAwaitReadyEndsAtTheLoadLimit(t *testing.T) {
	f := &waitFleet{
		ready:   map[string][]waitAnswer{"inst-1": {{ready: false}}},
		loading: []string{""},
	}
	// Each Sleep moves the clock by a poll of half the limit, so the wait ends
	// after the third sleep.
	d := waitDemand(t, f, &waitClock{now: time.Unix(0, 0)}, loadLimit/2)
	if err := d.awaitReady(context.Background(), Want{ModelID: "model-a"}, "inst-1"); !errors.Is(err, errLoadTooLong) {
		t.Fatalf("awaitReady = %v, want errLoadTooLong", err)
	}
}
