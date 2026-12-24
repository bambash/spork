package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// The words of a read that ran out of its time, with the limit of the
// serve commands.
const lateReadWords = "The Spork daemon did not answer within 30 seconds, the time limit of this command. Try again. [no_answer]"

// wantNoAnswer checks that a run ended with exit 4 and the stable code, and
// that no output holds the Go text of the deadline.
func wantNoAnswer(t *testing.T, got result, text string) {
	t.Helper()
	got.wantCode(t, exitNoAnswer)
	out := got.stdout + got.stderr
	if !strings.Contains(out, text) {
		t.Errorf("output lacks %q:\nstdout:\n%s\nstderr:\n%s", text, got.stdout, got.stderr)
	}
	if strings.Contains(out, "context deadline exceeded") {
		t.Errorf("output holds the Go text of the deadline:\n%s%s", got.stdout, got.stderr)
	}
}

// TestLateTextIsOneText pins the words that every command uses for a call
// that ran out of its time, and the error that carries them.
func TestLateTextIsOneText(t *testing.T) {
	if got := lateText(30 * time.Second); got != "the Spork daemon did not answer within 30 seconds, the time limit of this command. Try again" {
		t.Errorf("lateText = %q", got)
	}
	var se serveError
	if err := lateError(30 * time.Second); !errors.As(err, &se) || se.exit != exitNoAnswer || se.code != codeNoAnswer ||
		se.message != "The Spork daemon did not answer within 30 seconds, the time limit of this command. Try again." {
		t.Errorf("lateError = %#v", err)
	}
	if err := lateAction("The load may have started. See spork ps."); !errors.As(err, &se) || se.exit != exitNoAnswer ||
		se.message != "Spork did not answer in time. The load may have started. See spork ps." {
		t.Errorf("lateAction = %#v", err)
	}
}

// TestLateReadsUseOneText: a read that ran out of its time ends with exit 4
// and the same words in every command.
func TestLateReadsUseOneText(t *testing.T) {
	t.Run("ps", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), steps: []fleetStep{{err: context.DeadlineExceeded}}}
		wantNoAnswer(t, runCmd(t, newPsCmd(fakeServeDeps(f))), lateReadWords)
	})
	t.Run("logs", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), logErr: context.DeadlineExceeded,
			steps: []fleetStep{{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}}}}
		wantNoAnswer(t, runCmd(t, newLogsCmd(fakeServeDeps(f)), "demo-mirepoix-9b"), lateReadWords)
	})
	t.Run("downloads", func(t *testing.T) {
		h := &fakeHub{listErr: context.DeadlineExceeded}
		wantNoAnswer(t, runDownloadsCmd(t, fakeHubDeps(h)), lateReadWords)
	})
}

// TestLateLoadAndDownloadActionsSayWhatMayGoOn: an action that ran out of its
// time says that it may have happened, and where to look.
func TestLateLoadAndDownloadActionsSayWhatMayGoOn(t *testing.T) {
	t.Run("load", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), startErr: context.DeadlineExceeded}
		wantNoAnswer(t, runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b"),
			"Spork did not answer in time. The load may have started. See spork ps. [no_answer]")
	})
	t.Run("download pause", func(t *testing.T) {
		h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}, actionErr: context.DeadlineExceeded}
		wantNoAnswer(t, runDownloadsCmd(t, fakeHubDeps(h), "pause", dRunning),
			"Spork did not answer in time. The change may still happen. See spork downloads --all. [no_answer]")
	})
}

// TestUnloadTimeoutSaysTheUnloadMayGoOn: a stop that ran out of its time
// names the model, and that its unload may go on.
func TestUnloadTimeoutSaysTheUnloadMayGoOn(t *testing.T) {
	a := readyInst("i-1", "demo-mirepoix-9b")
	f := &fakeFleet{models: demoModels(),
		stopErrs: map[string]error{"i-1": context.DeadlineExceeded},
		steps:    []fleetStep{{insts: []apitypes.Instance{a}}}}
	wantNoAnswer(t, runCmd(t, newUnloadCmd(fakeServeDeps(f)), "demo-mirepoix-9b"),
		"Spork did not answer in time. The unload of Mirepoix 9B may go on. See spork ps. [no_answer]")
}

// TestUnloadAllTimeoutAndFailureEndWithTheFailure: a stop that ran out of its
// time and a stop that failed end the command with exit 7, the worse of the two.
func TestUnloadAllTimeoutAndFailureEndWithTheFailure(t *testing.T) {
	a := readyInst("i-1", "demo-mirepoix-9b")
	b := readyInst("i-2", "demo-brioche-27b")
	f := &fakeFleet{models: demoModels(),
		stopErrs: map[string]error{
			"i-1": context.DeadlineExceeded,
			"i-2": errors.New("test: refused"),
		},
		steps: []fleetStep{{insts: []apitypes.Instance{a, b}}}}
	got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "--all")
	got.wantCode(t, exitFailed)
	if !strings.Contains(got.stderr, "The unload of Mirepoix 9B may go on.") {
		t.Errorf("stderr = %q, want the words of the stop that ran out", got.stderr)
	}
	if strings.Contains(got.stderr, "context deadline exceeded") {
		t.Errorf("stderr holds the Go text of the deadline: %q", got.stderr)
	}
}

// TestLoadPinNoAnswerSaysTheLoadGoesOn: a pin that ran out of its time keeps
// exit 1 and the code pin_failed, and says that the load goes on.
func TestLoadPinNoAnswerSaysTheLoadGoesOn(t *testing.T) {
	f := &fakeFleet{models: demoModels(), policyErr: context.DeadlineExceeded,
		startAnswer: fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStarting),
		steps:       []fleetStep{{}}}
	got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "demo-mirepoix-9b", "--pin")
	got.wantCode(t, ExitError)
	want := "Spork did not confirm the pin of demo-mirepoix-9b: it did not answer in time. Spork goes on loading it. See spork ps. [pin_failed]"
	if !strings.Contains(got.stderr, want) {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
	if strings.Contains(got.stderr, "context deadline exceeded") {
		t.Errorf("stderr holds the Go text of the deadline: %q", got.stderr)
	}
}

// TestRankExitOrdersEveryPair: the exit code of an unload with mixed outcomes
// is the worse one: 4 when Spork is stopped, then 7, then 4 for no answer, then 130.
func TestRankExitOrdersEveryPair(t *testing.T) {
	order := []int{exitNotRunning, exitFailed, exitNoAnswer, exitInterrupted}
	for i, worse := range order {
		for _, better := range order[i+1:] {
			if rankExit(worse) <= rankExit(better) {
				t.Errorf("rankExit(%d) = %d, want more than rankExit(%d) = %d", worse, rankExit(worse), better, rankExit(better))
			}
		}
	}
	if rankExit(ExitOK) >= rankExit(exitInterrupted) {
		t.Errorf("rankExit(ExitOK) = %d, want less than an interrupt", rankExit(ExitOK))
	}
}

// TestLateCallErrorsOfEveryCommand: the error of each command for a call that
// ran out of its time has the same words and exit 4, and never the Go text.
func TestLateCallErrorsOfEveryCommand(t *testing.T) {
	tests := map[string]struct {
		err  error
		text string
	}{
		"report":        {reportCallError(context.DeadlineExceeded), "the Spork daemon did not answer within 60 seconds, the time limit of this command. Try again"},
		"pull":          {pullNoAnswer(), "The Spork daemon did not answer within 45 seconds, the time limit of this command. Try again."},
		"pull add":      {pullAddError(context.DeadlineExceeded, nil), "Spork did not answer in time. The download may have started. See spork downloads."},
		"daemon status": {noAnswerError(context.DeadlineExceeded), "the Spork daemon did not answer within 10 seconds, the time limit of this command. Try again"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(tt.err.Error(), tt.text) {
				t.Errorf("error = %q, want it to hold %q", tt.err, tt.text)
			}
			if strings.Contains(tt.err.Error(), "context deadline exceeded") {
				t.Errorf("error holds the Go text of the deadline: %q", tt.err)
			}
			var coded interface{ ExitCode() int }
			if !errors.As(tt.err, &coded) || coded.ExitCode() != exitNoAnswer {
				t.Errorf("exit code of %q, want %d", tt.err, exitNoAnswer)
			}
		})
	}
}

// TestUnloadNoAnswerKeepsTheTextOfApiError: a stop that the daemon did not
// answer ends with 4 and the text of apiError, without the words of a stop
// that may go on.
func TestUnloadNoAnswerKeepsTheTextOfApiError(t *testing.T) {
	a := readyInst("i-1", "demo-mirepoix-9b")
	f := &fakeFleet{models: demoModels(),
		stopErrs: map[string]error{"i-1": client.ErrNoAnswer},
		steps:    []fleetStep{{insts: []apitypes.Instance{a}}}}
	got := runCmd(t, newUnloadCmd(fakeServeDeps(f)), "demo-mirepoix-9b")
	got.wantCode(t, exitNoAnswer)
	if !strings.Contains(got.stderr, "does not answer at the moment") {
		t.Errorf("stderr = %q, want the text of a busy daemon", got.stderr)
	}
	if strings.Contains(got.stderr, "may go on") || strings.Contains(got.stderr, "did not stop") {
		t.Errorf("stderr = %q, want no unload sentence", got.stderr)
	}
}
