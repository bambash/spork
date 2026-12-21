package winsys

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestTransientWait(t *testing.T) {
	ms := time.Millisecond
	tests := []struct {
		name  string
		fault openFault
		want  []time.Duration
	}{
		{"in removal", faultPending, []time.Duration{ms, 2 * ms, 4 * ms, 8 * ms, 16 * ms, 32 * ms, 32 * ms}},
		{"busy", faultBusy, []time.Duration{ms, 2 * ms, 4 * ms, 8 * ms, 16 * ms, 32 * ms, 32 * ms}},
		{"replaced", faultReplaced, []time.Duration{0, 0, 0, 0, 0, 0, 0}},
		{"refused", faultRefused, []time.Duration{0, 0, 0, 0, 0, 0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []time.Duration
			for try := range transientTries - 1 {
				got = append(got, transientWait(tt.fault, try))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("waits = %v, want %v", got, tt.want)
			}
		})
	}
}

// alternate returns transientTries faults that alternate between first and
// second, starting with first.
func alternate(first, second openFault) []openFault {
	faults := make([]openFault, transientTries)
	for i := range faults {
		faults[i] = first
		if i%2 == 1 {
			faults[i] = second
		}
	}
	return faults
}

func TestRetryTransient(t *testing.T) {
	errOpen := errors.New("open: refused")
	errBroken := errors.New("open: broken")
	tests := []struct {
		name string
		// faults are the faults of the tries in order. A try past the end
		// repeats the last one. faultNone takes the lock.
		faults    []openFault
		errs      map[openFault]error
		wantLock  bool
		wantTries int
		wantWaits int
		wantIs    []error
		wantNot   []error
	}{
		{name: "first try", faults: []openFault{faultNone}, wantLock: true, wantTries: 1},
		{name: "after removal", faults: []openFault{faultPending, faultPending, faultNone}, wantLock: true, wantTries: 3, wantWaits: 2},
		{name: "after replacement", faults: []openFault{faultReplaced, faultNone}, wantLock: true, wantTries: 2},
		{name: "fatal at once", faults: []openFault{faultFatal}, errs: map[openFault]error{faultFatal: errBroken}, wantTries: 1, wantIs: []error{errBroken}, wantNot: []error{ErrLockHeld}},
		{name: "held at once", faults: []openFault{faultFatal}, errs: map[openFault]error{faultFatal: ErrLockHeld}, wantTries: 1, wantIs: []error{ErrLockHeld}},
		{name: "still in removal", faults: []openFault{faultPending}, errs: map[openFault]error{faultPending: errOpen}, wantTries: transientTries, wantWaits: transientTries - 1, wantIs: []error{ErrLockHeld, errOpen}},
		{name: "always replaced", faults: []openFault{faultReplaced}, wantTries: transientTries, wantIs: []error{ErrLockHeld}},
		{name: "always refused", faults: []openFault{faultRefused}, errs: map[openFault]error{faultRefused: errOpen}, wantTries: transientTries, wantIs: []error{errOpen}, wantNot: []error{ErrLockHeld}},
		{name: "always busy", faults: []openFault{faultBusy}, errs: map[openFault]error{faultBusy: errOpen}, wantTries: transientTries, wantWaits: transientTries - 1, wantIs: []error{errOpen}, wantNot: []error{ErrLockHeld}},
		{name: "refused, then held", faults: []openFault{faultRefused, faultFatal}, errs: map[openFault]error{faultRefused: errOpen, faultFatal: ErrLockHeld}, wantTries: 2, wantIs: []error{ErrLockHeld}},
		// Alternating faults: the bounded count of tries ends on the last
		// fault, and that fault's answer is the error. Only the pending
		// tries wait, and the last try never waits: 4 waits, at indexes
		// 0, 2, 4 and 6.
		{name: "alternating, ends refused", faults: alternate(faultPending, faultRefused), errs: map[openFault]error{faultPending: errOpen, faultRefused: errBroken}, wantTries: transientTries, wantWaits: transientTries / 2, wantIs: []error{errBroken}, wantNot: []error{ErrLockHeld, errOpen}},
		// The same alternation, ending on a pending try: the answer is held.
		// The pending tries sit at indexes 1, 3 and 5 and wait. Index 7 is
		// the last try and does not wait: 3 waits.
		{name: "alternating, ends pending", faults: alternate(faultRefused, faultPending), errs: map[openFault]error{faultRefused: errBroken, faultPending: errOpen}, wantTries: transientTries, wantWaits: transientTries/2 - 1, wantIs: []error{ErrLockHeld, errOpen}},
		{name: "busy, then success", faults: []openFault{faultBusy, faultNone}, errs: map[openFault]error{faultBusy: errOpen}, wantLock: true, wantTries: 2, wantWaits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tries, waits := 0, 0
			attempt := func() (func() error, openFault, error) {
				fault := tt.faults[min(tries, len(tt.faults)-1)]
				tries++
				if fault == faultNone {
					return func() error { return nil }, faultNone, nil
				}
				return nil, fault, tt.errs[fault]
			}
			unlock, err := retryTransient("test.lock", func(time.Duration) { waits++ }, attempt)
			if got := unlock != nil; got != tt.wantLock || (err == nil) != tt.wantLock {
				t.Fatalf("retryTransient: unlock set %v, error %v; want the lock %v", got, err, tt.wantLock)
			}
			if tries != tt.wantTries {
				t.Errorf("tries = %d, want %d", tries, tt.wantTries)
			}
			if waits != tt.wantWaits {
				t.Errorf("waits = %d, want %d", waits, tt.wantWaits)
			}
			for _, want := range tt.wantIs {
				if !errors.Is(err, want) {
					t.Errorf("error = %v, want one that is %v", err, want)
				}
			}
			for _, not := range tt.wantNot {
				if errors.Is(err, not) {
					t.Errorf("error = %v, which is %v", err, not)
				}
			}
		})
	}
}
