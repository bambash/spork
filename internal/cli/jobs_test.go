package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/client"
)

// neverInterrupted is an interrupt source that does not fire.
func neverInterrupted() (<-chan struct{}, func()) { return make(chan struct{}), func() {} }

func TestAskYes(t *testing.T) {
	tests := []struct {
		name, input string
		want        bool
	}{
		{"y", "y\n", true},
		{"upper case YES", "YES\n", true},
		{"spaces around yes", " yes \n", true},
		{"yes without a line break", "yes", true},
		{"empty answer", "\n", false},
		{"n", "n\n", false},
		{"a word that is not yes", "delete\n", false},
		{"end of the input", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if got := askYes(strings.NewReader(tt.input), &out, "Remove it?"); got != tt.want {
				t.Errorf("askYes(%q) = %v, want %v", tt.input, got, tt.want)
			}
			if !strings.Contains(out.String(), "Remove it? [y/N] ") {
				t.Errorf("the question is not printed: %q", out.String())
			}
		})
	}
}

// TestAskYesSharesOneReader guards a command that asks twice: the second
// answer must not be lost to the buffer of the first question. The order
// "n" then "y" fails when each call makes a reader of its own.
func TestAskYesSharesOneReader(t *testing.T) {
	tests := []struct {
		input string
		want  []bool
	}{
		{"y\nn\n", []bool{true, false}},
		{"n\ny\n", []bool{false, true}},
	}
	for _, tt := range tests {
		in := bufio.NewReader(strings.NewReader(tt.input))
		for i, want := range tt.want {
			if got := askYes(in, io.Discard, "Question?"); got != want {
				t.Errorf("input %q, answer %d: got %v, want %v", tt.input, i+1, got, want)
			}
		}
	}
}

// TestConfirmNeeded guards the refusal of a command with no terminal: exit 1
// and the code that the other commands use for the same refusal.
func TestConfirmNeeded(t *testing.T) {
	err := confirmNeeded("The input is not a terminal.")
	if got := exitOf(err); got != ExitError {
		t.Errorf("exit code = %d, want %d", got, ExitError)
	}
	if !strings.Contains(err.Error(), "["+codeConfirmNeeded+"]") {
		t.Errorf("error %q does not carry the code %s", err, codeConfirmNeeded)
	}
}

// TestUntilInterruptReleasesOnce calls the release function twice. The stop of
// the source fails the test when it runs a second time, as the stop of a real
// interrupt source would close a channel twice.
func TestUntilInterruptReleasesOnce(t *testing.T) {
	stops := 0
	interrupts := func() (<-chan struct{}, func()) {
		return make(chan struct{}), func() {
			stops++
			if stops > 1 {
				t.Error("the stop of the interrupt source ran a second time")
			}
		}
	}
	ctx, release := untilInterrupt(context.Background(), interrupts)
	release()
	release()
	if stops != 1 {
		t.Errorf("stop ran %d times, want 1", stops)
	}
	if ctx.Err() == nil {
		t.Error("the context is not ended by the release")
	}
}

func TestPollJobGoesOnAfterATimeLimit(t *testing.T) {
	answers := []struct {
		v   int
		err error
	}{{0, context.DeadlineExceeded}, {3, nil}}
	reads, busy := 0, 0
	p := jobPoll[int]{
		interrupts: neverInterrupted,
		every:      time.Millisecond,
		read: func(context.Context) (int, error) {
			a := answers[reads]
			reads++
			return a.v, a.err
		},
		show: func(v int) bool { return v == 3 },
		busy: func() { busy++ },
	}
	got, err := pollJob(context.Background(), p, 0)
	if err != nil {
		t.Fatalf("pollJob: %v", err)
	}
	if got != 3 {
		t.Errorf("last look = %d, want 3", got)
	}
	if busy != 1 {
		t.Errorf("busy ran %d times, want 1", busy)
	}
}

// TestPollJobEndsAtAnInterruptBetweenLooks fires the interrupt while the wait
// is between two looks. The timer is an hour, so only the interrupt can end it.
func TestPollJobEndsAtAnInterruptBetweenLooks(t *testing.T) {
	intr := make(chan struct{})
	reads := 0
	p := jobPoll[int]{
		interrupts: func() (<-chan struct{}, func()) { return intr, func() {} },
		every:      time.Hour,
		read: func(context.Context) (int, error) {
			reads++
			return 5, nil
		},
		show: func(int) bool {
			close(intr)
			return false
		},
	}
	got, err := pollJob(context.Background(), p, 7)
	if !errors.Is(err, errWaitInterrupted) {
		t.Fatalf("err = %v, want errWaitInterrupted", err)
	}
	if got != 5 {
		t.Errorf("last look = %d, want 5", got)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1: the wait must not look again", reads)
	}
}

func TestPollJobEndsWithTheJob(t *testing.T) {
	looks := []int{1, 2, 3}
	reads := 0
	p := jobPoll[int]{
		interrupts: neverInterrupted,
		every:      time.Millisecond,
		read: func(context.Context) (int, error) {
			v := looks[reads]
			reads++
			return v, nil
		},
		show: func(v int) bool { return v == 3 },
	}
	got, err := pollJob(context.Background(), p, 0)
	if err != nil {
		t.Fatalf("pollJob: %v", err)
	}
	if got != 3 {
		t.Errorf("last look = %d, want 3", got)
	}
	if reads != 3 {
		t.Errorf("reads = %d, want 3", reads)
	}
}

func TestPollJobGoesOnWhenTheDaemonIsBusy(t *testing.T) {
	answers := []struct {
		v   int
		err error
	}{{0, client.ErrNoAnswer}, {3, nil}}
	reads, busy := 0, 0
	p := jobPoll[int]{
		interrupts: neverInterrupted,
		every:      time.Millisecond,
		read: func(context.Context) (int, error) {
			a := answers[reads]
			reads++
			return a.v, a.err
		},
		show: func(v int) bool { return v == 3 },
		busy: func() { busy++ },
	}
	got, err := pollJob(context.Background(), p, 0)
	if err != nil {
		t.Fatalf("pollJob: %v", err)
	}
	if got != 3 {
		t.Errorf("last look = %d, want 3", got)
	}
	if busy != 1 {
		t.Errorf("busy ran %d times, want 1", busy)
	}
}

func TestPollJobEndsAtAnInterrupt(t *testing.T) {
	intr := make(chan struct{})
	reads := 0
	p := jobPoll[int]{
		interrupts: func() (<-chan struct{}, func()) { return intr, func() {} },
		every:      time.Millisecond,
		read: func(ctx context.Context) (int, error) {
			reads++
			if reads == 1 {
				return 5, nil
			}
			// The second look blocks until the interrupt cancels it.
			close(intr)
			<-ctx.Done()
			return 0, ctx.Err()
		},
		show: func(int) bool { return false },
	}
	got, err := pollJob(context.Background(), p, 7)
	if !errors.Is(err, errWaitInterrupted) {
		t.Fatalf("err = %v, want errWaitInterrupted", err)
	}
	if got != 5 {
		t.Errorf("last look = %d, want 5", got)
	}
}

func TestPollJobEndsWhenTheDaemonIsGone(t *testing.T) {
	reads := 0
	p := jobPoll[int]{
		interrupts: neverInterrupted,
		every:      time.Millisecond,
		read: func(context.Context) (int, error) {
			reads++
			return 0, client.ErrNotRunning
		},
		show: func(int) bool { return false },
	}
	got, err := pollJob(context.Background(), p, 7)
	if !errors.Is(err, client.ErrNotRunning) {
		t.Fatalf("err = %v, want client.ErrNotRunning", err)
	}
	if got != 7 {
		t.Errorf("last look = %d, want the seed 7", got)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1: the wait must not go on", reads)
	}
}
