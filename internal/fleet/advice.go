package fleet

import (
	"context"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"time"

	"github.com/bambash/spork/internal/advisor"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/version"
)

// adviceFactsTimeout bounds the read of the machine profile for the advice of
// a failure. When the bound ends, the failure is recorded with the facts that
// the read gave so far, which are none.
const adviceFactsTimeout = time.Second

// maxAdviceText bounds each text of a stored advice. The advisor's texts are
// far shorter than this.
const maxAdviceText = 1 << 10

// knownActions are the actions that a stored advice may carry: none, or one
// of the AdviceAction constants.
var knownActions = []string{
	"",
	apitypes.AdviceActionLoadAgain,
	apitypes.AdviceActionLaunchSettings,
	apitypes.AdviceActionDoctor,
	apitypes.AdviceActionEngines,
	apitypes.AdviceActionModels,
	apitypes.AdviceActionReport,
}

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
	wire := &apitypes.FailureAdvice{
		Code:          string(a.Code),
		Certain:       a.Certain,
		Cause:         a.Cause,
		NextStep:      a.NextStep,
		Action:        string(a.Action),
		FieldNote:     a.FieldNote,
		Setting:       a.Setting,
		HarmlessLines: append([]int{}, a.Harmless...),
	}
	setReportURL(wire)
	return wire
}

// setReportURL sets the address of the report page from the build, and only
// for the action report. The address never comes from a stored record, so
// the field is set again on every read.
func setReportURL(a *apitypes.FailureAdvice) {
	a.ReportURL = ""
	if a.Action == apitypes.AdviceActionReport {
		a.ReportURL = version.NewIssueURL()
	}
}

// validAdvice reports whether an advice read from a record is one that the
// advisor can give. tail is the length of the log tail of the record, which
// the harmless lines index.
func validAdvice(a *apitypes.FailureAdvice, tail int) bool {
	if !slices.Contains(knownActions, a.Action) {
		return false
	}
	if a.Code == "" || a.Cause == "" || a.NextStep == "" {
		return false
	}
	for _, text := range []string{a.Code, a.Cause, a.NextStep, a.FieldNote, a.Setting} {
		if len(text) > maxAdviceText {
			return false
		}
	}
	for _, line := range a.HarmlessLines {
		if line < 0 || line >= tail {
			return false
		}
	}
	return true
}

// factsFor reads the machine facts that the advice of a failure may use. The
// machine profile runs the NVIDIA tool, so the fleet reads it only for a
// missing library of Basalt, the one case where the driver rule applies. The
// read ends at the time of factsTimeout, or when the Manager closes, and an
// error gives empty facts.
func (m *Manager) factsFor(in *instance, class engine.ExitClass) advisor.Facts {
	if m.readMachine == nil || class != engine.ExitMissingLibrary || in.engineID != engine.Basalt {
		return advisor.Facts{}
	}
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	limit := m.factsTimeout
	if limit <= 0 {
		limit = adviceFactsTimeout
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	type read struct {
		profile machine.Profile
		err     error
	}
	// The channel holds the answer, so a read that outlives the wait does not
	// block its goroutine.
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

// adviseSafely runs the advisor. A fault in the advisor is logged, without any
// log text, and gives no advice, so the failure is recorded all the same.
func (m *Manager) adviseSafely(in *instance, input advisor.Input) (a advisor.Advice, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			m.log.Error("the advisor failed; the failure is recorded without advice",
				"instance", in.id, "engine", string(in.engineID), "fault", fmt.Sprintf("%T", r))
			a, ok = advisor.Advice{}, false
		}
	}()
	return m.advise(input), true
}

// sentKeys returns the sorted keys of the launch settings that the start sent.
// The caller must not hold m.mu.
func (m *Manager) sentKeys(in *instance) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Sorted(maps.Keys(in.snap.SettingSources))
}

// adviceOfFailure returns the advice that the fleet records with a failure.
// It is nil for a code that gets none, and when the advisor faults. The exit
// code counts only when the process ended by itself, the same as the class
// does.
func (m *Manager) adviceOfFailure(in *instance, code string, class engine.ExitClass, ended *exit, tail []string) *apitypes.FailureAdvice {
	if !adviceFor(code) {
		return nil
	}
	exitCode, exitKnown := 0, false
	if ended != nil && ended.known {
		exitCode, exitKnown = ended.code, true
	}
	a, ok := m.adviseSafely(in, advisor.Input{
		GOOS:      runtime.GOOS,
		Engine:    in.engineID,
		Failure:   code,
		Class:     class,
		ExitCode:  exitCode,
		ExitKnown: exitKnown,
		LogTail:   tail,
		Settings:  m.sentKeys(in),
		Facts:     m.factsFor(in, class),
	})
	if !ok {
		return nil
	}
	return adviceOf(a)
}

// restoreAdvice checks the advice of a failure that the state file holds, and
// gives advice where the record has none or has one that validAdvice refuses.
// A record may hold no advice. The advice reads the class, the code, the log
// and the settings of the record. It reads no machine fact and runs no
// program, because a daemon start must not do that. The advice is then stored
// with the record, so every later read gives the same advice.
func (m *Manager) restoreAdvice(in *instance) {
	if fault := in.snap.EngineFault; fault != nil && fault.Advice != nil {
		if !validAdvice(fault.Advice, 0) {
			fault.Advice = nil
		} else {
			setReportURL(fault.Advice)
		}
	}
	f := in.snap.Failure
	if f == nil {
		return
	}
	if f.Advice != nil && !validAdvice(f.Advice, len(f.LogTail)) {
		f.Advice = nil
	}
	if f.Advice != nil {
		setReportURL(f.Advice)
	}
	if f.Advice != nil || in.snap.State != apitypes.InstanceFailed || !adviceFor(f.Code) {
		return
	}
	a, ok := m.adviseSafely(in, advisor.Input{
		GOOS:     runtime.GOOS,
		Engine:   in.engineID,
		Failure:  f.Code,
		Class:    engine.ExitClass(f.Class),
		LogTail:  f.LogTail,
		Settings: slices.Sorted(maps.Keys(in.snap.SettingSources)),
	})
	if ok {
		f.Advice = adviceOf(a)
	}
}
