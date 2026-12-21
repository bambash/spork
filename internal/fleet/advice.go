package fleet

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/bambash/spork/internal/advisor"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/machine"
)

// adviceFactsTimeout bounds the read of the machine profile for the advice of
// a failure. The advice then goes on without the profile.
const adviceFactsTimeout = 5 * time.Second

// adviceFor reports whether a failure with the code gets advice. A stop that
// Spork could not confirm and a restart of the daemon say nothing about the
// load of the model, so they get none.
func adviceFor(code string) bool {
	switch code {
	case apitypes.FailureStopFailed, apitypes.FailureDaemonRestarted, apitypes.FailureEndedWhileAway:
		return false
	}
	return true
}

// adviceOf turns the advice of the advisor into its wire form. The list of
// harmless lines is never nil.
func adviceOf(a advisor.Advice) *apitypes.FailureAdvice {
	return &apitypes.FailureAdvice{
		Code:          string(a.Code),
		Certain:       a.Certain,
		Cause:         a.Cause,
		NextStep:      a.NextStep,
		Action:        string(a.Action),
		FieldNote:     a.FieldNote,
		Setting:       a.Setting,
		HarmlessLines: append([]int{}, a.Harmless...),
	}
}

// factsFor reads the machine facts that the advice of a failure may use. The
// machine profile runs the NVIDIA tool, so the fleet reads it only for a
// missing library of Basalt, the one case where the driver rule applies. The
// read stops after the time of factsTimeout, and an error gives empty facts.
func (m *Manager) factsFor(in *instance, class engine.ExitClass) advisor.Facts {
	if m.readMachine == nil || class != engine.ExitMissingLibrary || in.engineID != engine.Basalt {
		return advisor.Facts{}
	}
	limit := m.factsTimeout
	if limit <= 0 {
		limit = adviceFactsTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	type read struct {
		profile machine.Profile
		err     error
	}
	// The channel holds the answer, so a read that outlives the timeout
	// does not block its goroutine.
	done := make(chan read, 1)
	go func() {
		profile, err := m.readMachine(ctx)
		done <- read{profile: profile, err: err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.profile.GPU == nil {
			return advisor.Facts{}
		}
		return advisor.Facts{DriverVersion: r.profile.GPU.DriverVersion}
	case <-ctx.Done():
		return advisor.Facts{}
	}
}

// sentKeys returns the sorted keys of the launch settings that the start sent.
// The caller must not hold m.mu.
func (m *Manager) sentKeys(in *instance) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Sorted(maps.Keys(in.snap.SettingSources))
}

// adviceOfFailure returns the advice that the fleet records with a failure.
// It is nil for a code that gets none. The exit code counts only when the
// process ended by itself, the same as the class does.
func (m *Manager) adviceOfFailure(in *instance, code string, class engine.ExitClass, ended *exit, tail []string) *apitypes.FailureAdvice {
	if !adviceFor(code) {
		return nil
	}
	exitCode, exitKnown := 0, false
	if ended != nil && ended.known {
		exitCode, exitKnown = ended.code, true
	}
	a := advisor.Advise(advisor.Input{
		Engine:    in.engineID,
		Failure:   code,
		Class:     class,
		ExitCode:  exitCode,
		ExitKnown: exitKnown,
		LogTail:   tail,
		Settings:  m.sentKeys(in),
		Facts:     m.factsFor(in, class),
	})
	return adviceOf(a)
}

// fillRestoredAdvice gives advice to a failure that an earlier build recorded
// without any. The record keeps no exit code, so the advice reads the class,
// the code, the log and the settings of the record. It reads no machine fact
// and runs no program, because a daemon start must not do that. The advice is
// then stored with the record, so every later read gives the same advice.
func (in *instance) fillRestoredAdvice() {
	f := in.snap.Failure
	if f == nil || f.Advice != nil || in.snap.State != apitypes.InstanceFailed || !adviceFor(f.Code) {
		return
	}
	a := advisor.Advise(advisor.Input{
		Engine:   in.engineID,
		Failure:  f.Code,
		Class:    engine.ExitClass(f.Class),
		LogTail:  f.LogTail,
		Settings: slices.Sorted(maps.Keys(in.snap.SettingSources)),
	})
	f.Advice = adviceOf(a)
}
