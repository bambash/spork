package fleet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

const (
	// fleetKeyFileName is the file in the instance folder that holds the
	// engine key for the fleet itself. An adapter can give the key to its
	// engine by the environment alone, and a daemon that starts again needs
	// the key to reach a ready engine. So the fleet keeps a copy of its own.
	fleetKeyFileName = "fleet.key"
	// probeLimit bounds the question to an engine that the fleet takes over.
	// It runs while the daemon starts.
	probeLimit = 5 * time.Second
	// shortNameLength is the length at which Linux cuts the name of a
	// program in the process table.
	shortNameLength = 15
)

// writeFleetKey writes the engine key into the instance folder dir, for the
// owner only, and returns the path of the file.
func writeFleetKey(dir string, key engine.Secret) (string, error) {
	path := filepath.Join(dir, fleetKeyFileName)
	if err := store.WriteSecretFile(path, []byte(key.Reveal())); err != nil {
		return "", fmt.Errorf("write the key file of the fleet: %w", err)
	}
	return path, nil
}

// readFleetKey reads the engine key that the fleet kept in the instance
// folder dir of the instance id. The path comes from the state file, so it
// must be exactly the folder of that instance under the folder of the
// instances.
func (m *Manager) readFleetKey(id, dir string) (engine.Secret, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return engine.Secret{}, errors.New("the instance ID is not a folder name")
	}
	if dir == "" || filepath.Clean(dir) != filepath.Join(m.layout.InstancesDir(), id) {
		return engine.Secret{}, errors.New("the instance folder is not the folder of the instance")
	}
	data, err := os.ReadFile(filepath.Join(dir, fleetKeyFileName))
	if err != nil {
		return engine.Secret{}, fmt.Errorf("read the key file of the fleet: %w", err)
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return engine.Secret{}, errors.New("the key file of the fleet is empty")
	}
	return engine.NewSecret(text), nil
}

// programOf returns the file name of the program of the running process id,
// as the process table gives it, or "" when the table has no process with
// that identity.
func (m *Manager) programOf(id proc.Identity) (string, error) {
	infos, err := m.procs.Processes()
	if err != nil {
		return "", fmt.Errorf("list the processes: %w", err)
	}
	for _, info := range infos {
		// The process table lists no group, so the identities are compared
		// without it.
		if info.ID.Same(id) {
			return info.Name, nil
		}
	}
	return "", nil
}

// sameProgram reports whether name, as the process table gives it, names the
// program file that was recorded at the start. Windows compares file names
// without regard to case. Linux keeps only the first 15 bytes of a name.
func sameProgram(recorded, name string) bool {
	switch {
	case recorded == "" || name == "":
		return false
	case strings.EqualFold(recorded, name):
		return true
	}
	return len(name) == shortNameLength && strings.HasPrefix(recorded, name)
}

// sameBoot reports whether the process of a record started in this run of the
// system. Its process ID and creation stamp then name one process.
func (m *Manager) sameBoot(in *instance) bool { return in.boot != "" && in.boot == m.boot }

// takeOver decides what becomes of a record of the state file whose
// instance an earlier daemon left active. It returns true when the fleet has
// taken the engine over: the instance is ready, with its adapter, key,
// endpoint and a new done channel, and the caller starts its watcher.
// Otherwise the record ends as stopped, and its failure says why.
//
// The fleet takes over only an engine that it proves to be its own and that
// serves: the record is ready, the process with the saved process ID and
// creation time runs in the same run of the system as the record, or else
// runs the saved program, the adapter exists, the key file reads, and the
// engine answers as ready on the saved port with that key. The question to
// the port comes last, so the fleet sends nothing to a port before it has
// proven that its own engine holds it.
//
// A process whose identity is not proven is left alone. An engine whose
// identity is proven and that fails a later check is stopped. It runs in
// New, before any other goroutine uses the Manager.
func (m *Manager) takeOver(in *instance) bool {
	log := m.log.With("instance", in.id, "pid", in.identity.PID)
	if !m.procs.Alive(in.identity) {
		// endRestored logs the end, and ends what is left of the group of
		// the engine.
		m.endRestored(in, "its first process has ended")
		return false
	}
	switch {
	case in.snap.State != apitypes.InstanceReady:
		m.endRestored(in, "its model was not ready when the daemon before this one stopped")
		return false
	case in.program == "":
		// An earlier version of Spork did not save the program. The process
		// ID and the creation time prove the process, as they did then.
		m.endRestored(in, "an earlier version of Spork started it")
		return false
	}
	name, err := m.programOf(in.identity)
	switch {
	case err != nil || name == "":
		attrs := []any{}
		if err != nil {
			attrs = append(attrs, "error", err.Error())
		}
		log.Warn("the fleet cannot check the program of an engine of the daemon before this one; it leaves the process alone", attrs...)
		m.leaveRestored(in, fmt.Sprintf(
			"Spork could not check that the process %d is the engine that it started, so it left that process running. The process can still hold GPU memory. End it yourself if it is the engine.", in.identity.PID))
		return false
	case !sameProgram(in.program, name) && !m.sameBoot(in):
		log.Warn("the process with the saved identity runs another program; the fleet leaves it alone", "program", name)
		m.leaveRestored(in, fmt.Sprintf(
			"The process %d runs another program than the engine that Spork started, so Spork left it running. The process can still hold GPU memory. End it yourself if it is the engine.", in.identity.PID))
		return false
	case !sameProgram(in.program, name):
		// A launcher can replace itself with another program. The process ID
		// and the creation stamp stay, and in this run of the system they
		// prove the process.
		log.Info("the first process of an engine replaced its program; its identity proves it", "program", name)
	}
	adapter, err := m.engines.Get(in.engineID)
	if err != nil {
		m.endRestored(in, "this Spork does not know its engine")
		return false
	}
	key, err := m.readFleetKey(in.id, in.dir)
	if err != nil {
		log.Warn("the fleet cannot read the key of an engine of the daemon before this one", "error", err.Error())
		m.endRestored(in, "its key file cannot be read")
		return false
	}
	// The port of the record must be one that this Spork hands out. A port
	// outside the range is no port of an engine, so the fleet sends it no
	// question.
	if in.snap.Port < m.ports.PortMin || in.snap.Port > m.ports.PortMax {
		log.Warn("an engine of the daemon before this one has a port outside the range of the engine ports; the fleet stops it",
			"port", in.snap.Port, "range_min", m.ports.PortMin, "range_max", m.ports.PortMax)
		m.endRestored(in, "its port is outside the range of the engine ports")
		return false
	}
	endpoint := engine.NewEndpoint(engineHost, in.snap.Port, key)
	ctx, cancel := context.WithTimeout(m.ctx, probeLimit)
	readiness, err := adapter.Ready(ctx, endpoint)
	cancel()
	if err != nil || readiness.State != engine.StateReady {
		attrs := []any{"state", string(readiness.State)}
		if err != nil {
			attrs = append(attrs, "error", maskText(key, err.Error()))
		}
		log.Warn("an engine of the daemon before this one does not answer as ready; the fleet stops it", attrs...)
		m.endRestored(in, fmt.Sprintf("it did not answer as ready within %s", probeLimit))
		return false
	}

	// An engine that an earlier Spork loaded has no switch in its record, so
	// the answer of this question sets it. A false answer keeps a saved true:
	// the check can fail when the engine is busy, and the switch stays.
	if readiness.ThinkingOff {
		in.snap.ThinkingSwitch = true
	}
	in.adapter = adapter
	in.Key = key
	in.Endpoint = endpoint
	in.readyTimeout = time.Duration(in.snap.ReadyTimeoutSeconds * float64(time.Second))
	in.restored = false
	in.attached = true
	in.attachedAt = m.clock.Now()
	// restored closed done and ended wakeCtx, because no watcher was to run.
	// A watcher runs now.
	in.wakeCtx, in.wake = context.WithCancel(m.ctx)
	in.done = make(chan struct{})
	log.Info("took over a ready engine of the daemon before this one", "model", in.snap.Model, "port", in.snap.Port)
	return true
}

// leaveRestored marks a record of the state file as stopped with the code
// ended_while_away and the message, and leaves its process alone: nothing
// proves that the process is the engine of the record. The message says that
// the process still runs. The files of the record go, because they can hold a
// key.
func (m *Manager) leaveRestored(in *instance, message string) {
	stoppedAt := m.clock.Now().UTC()
	in.snap.State = apitypes.InstanceStopped
	in.snap.StoppedAt = &stoppedAt
	in.snap.Failure = &apitypes.InstanceFailure{
		Class:   string(engine.ExitUnknown),
		Code:    apitypes.FailureEndedWhileAway,
		Message: message,
		LogTail: []string{},
	}
	m.removeFiles(in)
}
