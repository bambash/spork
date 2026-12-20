package enginemgr

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

const (
	// publishEvery is the shortest time between two events of the
	// progress of one job. A change of a step is sent at once.
	publishEvery = 500 * time.Millisecond
	// maxTailLines and maxTailLine bound the log tail of a job.
	maxTailLines = 20
	maxTailLine  = 300
	// maxDetailBytes bounds the detail of a failure.
	maxDetailBytes = 4 << 10
	// maxMessageBytes bounds the message of a failure.
	maxMessageBytes = 1 << 10
)

// job is one install job.
type job struct {
	id     string
	engine engine.ID
	cancel context.CancelFunc
	// done is closed when the job has ended and sent its last event.
	done chan struct{}

	mu       sync.Mutex
	state    apitypes.EngineInstall
	lastSent time.Time
}

// snapshot returns a copy of the state of the job.
func (j *job) snapshot() apitypes.EngineInstall {
	j.mu.Lock()
	defer j.mu.Unlock()
	return cloneInstall(j.state)
}

// ended reports whether the job has ended.
func (j *job) ended() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state.State != apitypes.EngineInstallRunning
}

// change edits the state of the job and sends the event of the change.
// Without always, the event goes out only when the last one is older than
// publishEvery: that is the case of the progress of a download.
func (in *Installer) change(j *job, edit func(s *apitypes.EngineInstall), always bool) {
	j.mu.Lock()
	edit(&j.state)
	now := in.now()
	send := always || now.Sub(j.lastSent) >= publishEvery
	var snap apitypes.EngineInstall
	if send {
		j.lastSent = now
		snap = cloneInstall(j.state)
	}
	j.mu.Unlock()
	if send && in.events != nil {
		in.events.Publish(apitypes.TopicEngineInstall, snap)
	}
}

// stepNames are the steps of every job, in their order.
func stepNames() []string {
	return []string{
		apitypes.EngineInstallStepRelease, apitypes.EngineInstallStepPreflight,
		apitypes.EngineInstallStepDownload, apitypes.EngineInstallStepUnpack,
		apitypes.EngineInstallStepLibraries, apitypes.EngineInstallStepUV,
		apitypes.EngineInstallStepPlace, apitypes.EngineInstallStepEnvironment,
		apitypes.EngineInstallStepDoctor, apitypes.EngineInstallStepRegister,
	}
}

// initialSteps returns the steps of a new job, all waiting.
func initialSteps(makeDefault bool) []apitypes.EngineInstallStep {
	names := stepNames()
	if makeDefault {
		names = append(names, apitypes.EngineInstallStepMakeDefault)
	}
	out := make([]apitypes.EngineInstallStep, 0, len(names))
	for _, name := range names {
		out = append(out, apitypes.EngineInstallStep{Name: name, State: apitypes.EngineStepWaiting})
	}
	return out
}

// findStep returns the step with the name, or nil.
func findStep(s *apitypes.EngineInstall, name string) *apitypes.EngineInstallStep {
	for i := range s.Steps {
		if s.Steps[i].Name == name {
			return &s.Steps[i]
		}
	}
	return nil
}

// setStepState sets the state of a step, and its note when note is not
// empty.
func setStepState(s *apitypes.EngineInstall, name, state, note string) {
	if step := findStep(s, name); step != nil {
		step.State = state
		if note != "" {
			step.Note = cut(note, maxTailLine)
		}
	}
}

// cloneInstall returns a deep copy of a job state, for an event or an
// answer.
func cloneInstall(s apitypes.EngineInstall) apitypes.EngineInstall {
	s.Steps = slices.Clone(s.Steps)
	s.LogTail = slices.Clone(s.LogTail)
	s.Warnings = slices.Clone(s.Warnings)
	if s.EndedAt != nil {
		at := *s.EndedAt
		s.EndedAt = &at
	}
	return s
}
