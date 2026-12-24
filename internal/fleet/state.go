package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

const (
	// stateVersion is the version of the form of the state file.
	stateVersion = 1
	// stateFileName is the name of the state file in the state folder.
	stateFileName = "fleet.json"
)

// stateFile is the content of the state file.
type stateFile struct {
	// Version is stateVersion. A file with another version is not read.
	Version int `json:"version"`
	// Instances holds the instances, newest first.
	Instances []savedInstance `json:"instances"`
	// Policy is the policy of the fleet. It is left out while the policy has
	// no idle time and no pinned model.
	Policy *apitypes.FleetPolicy `json:"policy,omitempty"`
	// FitReading is the machine reading from before the load of the instance
	// (D1517). It is left out when the fleet keeps none, and a file of an earlier
	// version has none.
	FitReading *savedReading `json:"fit_reading,omitempty"`
}

// savedInstance is one instance in the state file: its snapshot, and what a
// later daemon needs to find and to stop its engine process.
//
// It holds no key, and it does not hold the plan of the start. A plan that
// is written as JSON holds a mask in the place of the key, so no engine can
// start from it again.
type savedInstance struct {
	Instance apitypes.Instance `json:"instance"`
	// Process is the identity of the engine process, with its group (D81).
	// A record of an earlier version has no group, and its engine stops as
	// it did then.
	Process proc.Identity `json:"process"`
	// FromStart says that Process is a root that the process manager
	// started. A stop asks only such a process to end, so a later daemon
	// needs this fact (proc.StopOptions).
	FromStart bool `json:"from_start"`
	// Program is the file name of the program of the engine process. A
	// later daemon checks it only where Boot does not prove the process. A
	// record of an earlier version has none.
	Program string `json:"program,omitempty"`
	// Boot names the run of the system in which the process started. While
	// it is equal to the one of now, Process alone proves the process. It is
	// left out on a system that needs none, and a record of an earlier
	// version has none.
	Boot string `json:"boot,omitempty"`
	// Tree holds the identities of the processes that the engine process
	// started, without that process itself, maxTree at most. A later daemon ends
	// them when Process has ended. Boot covers them too. It is left out when it
	// is empty, and a record of an earlier version has none. For an instance
	// with the code left_running, a later daemon only looks whether they still run.
	Tree []proc.Identity `json:"tree,omitempty"`
	// Root is the folder of the engine copy that the instance runs from.
	Root string `json:"root,omitempty"`
	// Stop is the stop rule of the plan.
	Stop engine.StopRule `json:"stop"`
	// LogFile is the log of the engine process.
	LogFile string `json:"log_file"`
	// Dir is the instance folder, and Files are the files of the plan in
	// it.
	Dir   string   `json:"dir"`
	Files []string `json:"files"`
	// StopUnconfirmed says that a stop could not confirm the end of the
	// process, so it may still run.
	StopUnconfirmed bool `json:"stop_unconfirmed,omitempty"`
}

// statePath returns the path of the state file.
func (m *Manager) statePath() string {
	return filepath.Join(m.layout.StateDir(), stateFileName)
}

// save writes the state file. One goroutine at a time writes, and each one
// reads the state after it got its turn, so the file that is written last
// holds the newest state.
func (m *Manager) save() error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()

	m.mu.Lock()
	state := stateFile{Version: stateVersion, Instances: make([]savedInstance, 0, len(m.list)+1)}
	if m.pending != nil {
		state.Instances = append(state.Instances, m.pending.saved())
	}
	for _, in := range m.list {
		// A queued load has no process. A daemon that starts again finds the
		// old model, as it would without the load.
		if in.queued {
			continue
		}
		state.Instances = append(state.Instances, in.saved())
	}
	// An empty policy is left out, so the file of a fleet that never had a
	// policy keeps its form.
	if m.policy.IdleUnloadMinutes != 0 || len(m.policy.Pinned) > 0 {
		policy := clonePolicy(m.policy)
		state.Policy = &policy
	}
	if m.fitKept != nil {
		state.FitReading = savedReadingOf(*m.fitKept)
	}
	covers := m.queuedSeq
	m.mu.Unlock()

	// The store refuses the write while the file is not read: see restore.
	err := m.stateFile.Save(func(path string) error {
		return store.WriteJSON(path, state, 0o600)
	})
	if err == nil && m.afterSave != nil {
		m.afterSave(state)
	}
	// The events of the changes that this save covers may leave now. They
	// leave also when the write failed: the caller logs that, and a client
	// must still learn the state.
	m.mu.Lock()
	m.savedSeq = max(m.savedSeq, covers)
	m.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save the state of the fleet: %w", err)
	}
	return nil
}

// saved returns the form of the instance in the state file. The caller
// holds the mutex of the Manager.
func (in *instance) saved() savedInstance {
	// A key file that cannot be read keeps the record as it was read, so that
	// the next daemon finds a ready engine. After a stop was asked for, the
	// file says stopping, as for every instance.
	if in.record != nil && !in.stopAsked {
		return *in.record
	}
	snap := cloneSnapshot(in.snap)
	// The requests in flight belong to the daemon that runs. The next
	// daemon starts with none.
	snap.InFlight = 0
	// The memory is read again by the next daemon, so the file keeps none.
	snap.GPUMemoryBytes, snap.RAMBytes = nil, nil
	// An ended instance keeps no tree: its processes are not the fleet's to
	// end any more. A process that was left running stays named, so that the
	// next daemon sees its end. It is never named so that a daemon can end it.
	var tree []proc.Identity
	if mayRun(in) || isLeft(in) {
		tree = slices.Clone(in.tree)
	}
	return savedInstance{
		Instance:  snap,
		Process:   in.identity,
		FromStart: in.fromStart,
		Program:   in.program,
		Boot:      in.boot,
		Tree:      tree,
		Root:      in.root,
		Stop:      in.stopRule,
		LogFile:   in.logFile,
		Dir:       in.dir,
		Files:     append([]string{}, in.files...),

		StopUnconfirmed: in.stopErr != nil,
	}
}

// restore reads the state file into the list, takes over the ready engines
// of an earlier daemon and starts their watchers. It runs in New, before any
// other goroutine uses the Manager. An instance that the file names as
// running and that the fleet does not take over ends: see takeOver.
//
// It has four cases. A file that does not exist is a first start: the
// folders of the instances that no record names are removed, unless a file
// that was moved aside is there. A file that cannot be read is an error: the
// fleet moves, removes and saves nothing, because the file can name an engine
// that runs. A file that was read and is damaged, or has another version, is
// moved aside, and the folders stay until a start reads a good file. A damaged
// file that cannot be moved aside is an error like a file that cannot be read:
// it stays in its place, and the start is refused.
func (m *Manager) restore() error {
	var state stateFile
	err := m.stateFile.Read(func(data []byte) error {
		var read stateFile
		if err := json.Unmarshal(data, &read); err != nil {
			return err
		}
		if read.Version != stateVersion {
			return fmt.Errorf("the file has the version %d, and this Spork reads the version %d", read.Version, stateVersion)
		}
		state = read
		return nil
	})
	var damaged *store.DamagedError
	var unread *store.NotReadError
	switch {
	// A file that was read and then removed before its move gives a
	// NotReadError that matches fs.ErrNotExist. The store stays unread, so
	// this case is checked first: it is a refused start, not a first start.
	case errors.As(err, &unread):
		return fmt.Errorf("%w: %w", ErrStateNotRead, err)
	case errors.Is(err, fs.ErrNotExist):
		if m.hasSetAside() {
			m.log.Warn("the fleet has no state file, and an earlier one was moved aside; the folders of the instances stay")
			return nil
		}
		m.sweep(nil)
		return nil
	case errors.As(err, &damaged):
		// The file can name an engine that still runs, so its folder stays.
		m.log.Warn("the fleet cannot read its state file; it starts with no instance, and the file was moved aside; a model of an earlier run can still use memory",
			"file", stateFileName, "moved_to", damaged.MovedTo, "error", damaged.Err.Error())
		return nil
	case err != nil:
		return fmt.Errorf("%w: %w", ErrStateNotRead, err)
	}
	if state.Policy != nil {
		m.restorePolicy(*state.Policy)
	}

	changed := false
	seen := make(map[string]bool, len(state.Instances))
	var list, attached, held []*instance
	for _, saved := range state.Instances {
		if saved.Instance.ID == "" || seen[saved.Instance.ID] {
			changed = true
			reason := "the ID repeats another record"
			if saved.Instance.ID == "" {
				reason = "the ID is empty"
			}
			m.log.Warn("the fleet drops a record of the state file", "reason", reason, "id", saved.Instance.ID)
			continue
		}
		seen[saved.Instance.ID] = true
		in := m.restored(saved)
		switch {
		// This case must stay the first. A left record never gets a signal,
		// also when its boot ID is equal to the one of now and so proves its
		// processes. The cases below can stop a record that they find active.
		case isLeft(in):
			// A flag of an unconfirmed stop is cleared here, and the file must
			// lose it too.
			flagged := in.stopErr != nil
			changed = m.recheckLeft(in) || changed || flagged
		case (isActive(in.snap.State) || in.stopErr != nil) && m.fromEarlierBoot(in):
			m.endedBeforeBoot(in)
			changed = true
		case isActive(in.snap.State):
			boot := in.boot
			switch m.takeOver(in) {
			case tookOver:
				attached = append(attached, in)
				// A take-over can save the boot ID of now, also when the tree
				// stays empty.
				changed = m.recordTree(in) || in.boot != boot || changed
			case takeHeld:
				// The state file keeps the record as it was read. The
				// instance waits in its own goroutine: see awaitKey.
				m.holdForKey(in, saved)
				held = append(held, in)
			case takeEnded:
				changed = true
			}
		case in.stopErr != nil:
			m.confirmRestored(in)
			changed = changed || in.stopErr == nil
		}
		list = append(list, in)
	}
	// The left instances come from the list after the trim: the trim changes
	// the array that list shares.
	var left []*instance
	m.mu.Lock()
	m.list = list
	m.trimLocked()
	changed = changed || len(m.list) != len(list)
	// The reading belongs to an engine that may still run. After the last end,
	// or a restart of the machine, new samples give the reading.
	if state.FitReading != nil && slices.ContainsFunc(m.list, mayRun) {
		m.fitKept = state.FitReading.machine()
	}
	for _, in := range m.list {
		if isLeft(in) {
			left = append(left, in)
		}
	}
	m.mu.Unlock()
	m.sweep(m.list)
	for _, in := range left {
		m.followLeft(in)
	}
	// A watcher starts once the list holds its instance: a watcher that sees
	// its engine end changes the list.
	for _, in := range attached {
		m.work.Add(1)
		go m.watch(in)
	}
	// An instance that waits for its key file starts its wait here, once the
	// list holds it, as a watcher does.
	for _, in := range held {
		m.work.Add(1)
		go m.awaitKey(in)
	}
	if !changed {
		return nil
	}
	if err := m.save(); err != nil {
		m.log.Warn("the fleet could not save its state file after it read it", "error", err.Error())
	}
	return nil
}

// followLeft starts the watch of the processes that the fleet left running of
// an instance. The caller counts nothing: followLeft does.
func (m *Manager) followLeft(in *instance) {
	first := in.identity
	first.Group = "" // A wait on a group would keep its name in use.
	ids := append([]proc.Identity{first}, in.tree...)
	m.work.Add(1)
	go m.watchLeft(in, ids)
}

// asidePrefix starts the name of a state file that was moved aside. The name
// goes on with the time of the move.
const asidePrefix = "fleet.unreadable-"

// ErrStateNotRead is the error of New when the state file exists and cannot be
// read, or is damaged and cannot be moved aside. The file can name an engine
// that runs, so the fleet does not start: it moves, removes and saves nothing.
// The file is never replaced.
var ErrStateNotRead = errors.New("the state file of the fleet cannot be read")

// settleStateFile reads the state file without using its content, so that a
// save may write it. A file that exists and cannot be read refuses the start,
// as in restore.
func (m *Manager) settleStateFile() error {
	err := m.stateFile.Read(func([]byte) error { return nil })
	// A NotReadError can match fs.ErrNotExist after a removal: see restore.
	var unread *store.NotReadError
	if err == nil || (!errors.As(err, &unread) && errors.Is(err, fs.ErrNotExist)) {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrStateNotRead, err)
}

// hasSetAside reports whether the state folder holds a state file that was
// moved aside. It says yes when it cannot tell, because a no lets the fleet
// remove folders.
func (m *Manager) hasSetAside() bool {
	entries, err := os.ReadDir(m.layout.StateDir())
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return strings.HasPrefix(e.Name(), asidePrefix) && strings.HasSuffix(e.Name(), ".json")
	})
}

// causeOf returns the cause of a failed read or rename without the path,
// which can hold the name of the user.
func causeOf(err error) error {
	var decode *store.DecodeError
	var path *fs.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &decode):
		return decode.Err
	case errors.As(err, &path):
		return path.Err
	case errors.As(err, &link):
		return link.Err
	}
	return err
}

// restored builds the instance of a record of the state file. It has no key
// and no watcher.
func (m *Manager) restored(saved savedInstance) *instance {
	in := &instance{
		id:        saved.Instance.ID,
		started:   saved.Instance.StartedAt,
		snap:      cloneSnapshot(saved.Instance),
		engineID:  engine.ID(saved.Instance.Engine),
		identity:  saved.Process,
		fromStart: saved.FromStart,
		program:   saved.Program,
		boot:      saved.Boot,
		tree:      restoredTree(saved.Tree),
		root:      saved.Root,
		stopRule:  saved.Stop,
		logFile:   saved.LogFile,
		dir:       saved.Dir,
		files:     slices.Clone(saved.Files),
		restored:  true,
		done:      make(chan struct{}),
		nudge:     make(chan struct{}, 1),
	}
	// The flag of the state file decides. The message of the wire is kept when
	// the record has one; a record of an earlier version has only the message
	// of its failure.
	message := ""
	if u := in.snap.StopUnconfirmed; u != nil {
		message = u.Message
	} else if f := in.snap.Failure; f != nil {
		message = f.Message
	}
	if saved.StopUnconfirmed {
		in.setUnconfirmed(errEarlierStopFailed, message)
	} else {
		in.setUnconfirmed(nil, "")
	}
	if in.snap.Failure != nil && in.snap.Failure.LogTail == nil {
		in.snap.Failure.LogTail = []string{}
	}
	// A record of an earlier version has no settings and no sources. The
	// wire never has a null object or a null list.
	if in.snap.Settings == nil {
		in.snap.Settings = map[string]any{}
	}
	if in.snap.SettingSources == nil {
		in.snap.SettingSources = map[string]string{}
	}
	m.restoreAdvice(in)
	if in.snap.LeftOut == nil {
		in.snap.LeftOut = []apitypes.LaunchProblem{}
	}
	boundRestoredSettings(&in.snap)
	// Nothing watches a restored instance, so nothing waits to be woken.
	in.wakeCtx, in.wake = context.WithCancel(context.Background())
	in.wake()
	close(in.done)
	return in
}

// endedAwayMessage is the message of an instance whose engine ended while no
// daemon ran.
const endedAwayMessage = "The engine ended while the Spork daemon did not run."

// endRestored ends an instance that an earlier daemon left as running and
// that the fleet does not take over, and marks it as stopped with the
// reason. why says in a few words why the fleet does not take the engine
// over.
//
// An engine whose first process has ended can have left processes in its
// group, so the fleet stops the identity also then (D81).
//
// A record that does not prove its processes gets no signal: see leaveRestored.
func (m *Manager) endRestored(in *instance, why string) {
	log := m.log.With("instance", in.id, "pid", in.identity.PID)
	// The text of the info lines below. A stop asked for while the key file
	// could not be read has its own text: its engine did not end by itself.
	endLog := "an engine of the daemon before this one has ended while no daemon ran"
	if why == heldStopWhy {
		endLog = "a stop was asked for while the key file of an engine could not be read; the fleet ends the wait"
	}
	proven := m.stampProves(in)
	if !proven && len(m.leftOf(in)) > 0 {
		m.leaveRestored(in, leftUnproven)
		return
	}
	failure := &apitypes.InstanceFailure{
		Class:   string(engine.ExitUnknown),
		Code:    apitypes.FailureEndedWhileAway,
		Message: endedAwayMessage,
		LogTail: []string{},
	}
	gone := true
	// Without a proof, no process of the record runs, and nothing can check
	// the group.
	unchecked := !proven && in.identity.Group != ""
	alive := proven && m.procs.Alive(in.identity)
	if proven && (alive || in.identity.Group != "") {
		err := m.stopRecorded(context.Background(), in)
		unchecked = m.groupNotChecked(in, err)
		switch {
		case (err == nil || unchecked) && alive:
			failure.Code = apitypes.FailureDaemonRestarted
			failure.Message = "The Spork daemon started again and stopped this engine, because it could not take it over: " + why + "."
			log.Info("stopped an engine of the daemon before this one")
		case err == nil || unchecked || errors.Is(err, proc.ErrIdentityMismatch):
			// The engine has ended. A process that has its ID now is not
			// ours to stop.
			log.Info(endLog)
		default:
			// Alive answers yes when the system cannot say, and Stop can
			// then fail, as it does for a group that is not empty. One try
			// is all: the daemon must start.
			gone = false
			note, field := m.stopFailure(in, in.identity.PID, err)
			in.setUnconfirmed(err, field)
			failure.Code = apitypes.FailureStopFailed
			failure.Message = note
			log.Warn("the fleet could not stop an engine of the daemon before this one; the process may still run",
				"error", err.Error())
		}
	} else {
		log.Info(endLog)
	}
	ended := false
	if gone && !alive {
		end := m.endTree(context.Background(), in)
		ended = end.ended
		if end.err != nil {
			gone = false
			note, field := m.stopFailure(in, end.pid, end.err)
			in.setUnconfirmed(end.err, field)
			failure.Code = apitypes.FailureStopFailed
			failure.Message = note
		}
	}
	if gone {
		failure.Message = withEndNotes(failure.Message, ended, unchecked)
	}
	stoppedAt := m.clock.Now().UTC()
	in.snap.State = apitypes.InstanceStopped
	in.snap.StoppedAt = &stoppedAt
	in.snap.Failure = failure
	if gone {
		m.removeFiles(in)
	}
}

// fromEarlierBoot reports whether the process of a record started in an
// earlier run of the system. Such a process has ended, whatever runs under
// its ID now.
func (m *Manager) fromEarlierBoot(in *instance) bool {
	return in.boot != "" && m.boot != "" && in.boot != m.boot
}

// endedWithEarlierBoot is the message of a failed instance whose stop was not
// confirmed, when the system started again. The process ended then, and no
// stop ran.
const endedWithEarlierBoot = "The process of the engine ended with the earlier run of the system."

// endedBeforeBoot ends a record whose process ended with an earlier run of the
// system. It asks and stops nothing: a process with the same ID and creation
// stamp is another process.
func (m *Manager) endedBeforeBoot(in *instance) {
	const message = endedAwayMessage
	if in.stopErr != nil {
		in.setUnconfirmed(nil, "")
		if in.snap.Failure != nil && in.snap.Failure.Code != apitypes.FailureStopFailed {
			// The instance failed on its own, and no stop ran after the restart
			// of the system. The message says only how the process ended.
			in.snap.Failure.Message = endedWithEarlierBoot
		} else {
			confirmEndLocked(in, apitypes.FailureEndedWhileAway, message)
		}
	}
	if isActive(in.snap.State) {
		stoppedAt := m.clock.Now().UTC()
		in.snap.State = apitypes.InstanceStopped
		in.snap.StoppedAt = &stoppedAt
		in.snap.Failure = &apitypes.InstanceFailure{
			Class:   string(engine.ExitUnknown),
			Code:    apitypes.FailureEndedWhileAway,
			Message: message,
			LogTail: []string{},
		}
	}
	m.removeFiles(in)
	m.log.With("instance", in.id, "pid", in.identity.PID).Info(
		"the system started again after an engine of an earlier daemon; the fleet leaves the process that has its ID now alone")
}

// groupUncheckedNote ends the message of an engine whose group the fleet
// could not check: processes that the engine started may still run.
const groupUncheckedNote = "Spork could not check for processes that the engine started."

// errEarlierStopFailed is the stop error of an instance of the state file
// whose end an earlier daemon could not confirm.
var errEarlierStopFailed = errors.New("an earlier daemon could not confirm that the engine process ended")

// confirmRestored stops, once, the process of an instance of the state file
// whose end an earlier daemon could not confirm. When the process is gone,
// the instance no longer blocks a start. Otherwise it stays as it is.
// An identity with a group is stopped also when its first process is gone, so
// the processes that it left end too (D81).
func (m *Manager) confirmRestored(in *instance) {
	log := m.log.With("instance", in.id, "pid", in.identity.PID)
	proven := m.stampProves(in)
	if !proven && len(m.leftOf(in)) > 0 {
		m.leaveRestored(in, leftUnproven)
		return
	}
	code, message := apitypes.FailureEndedWhileAway, endedAwayMessage
	// Without a proof, no process of the record gets a signal.
	unchecked := !proven && in.identity.Group != ""
	alive := proven && m.procs.Alive(in.identity)
	if proven && (alive || in.identity.Group != "") {
		err := m.stopRecorded(context.Background(), in)
		unchecked = m.groupNotChecked(in, err)
		switch {
		case (err == nil || unchecked) && alive:
			code = apitypes.FailureDaemonRestarted
			message = "The Spork daemon started again and stopped this engine, whose end an earlier stop could not confirm."
		case err == nil || unchecked || errors.Is(err, proc.ErrIdentityMismatch):
		default:
			// One try is all: the daemon must start. A stop of the instance
			// tries again.
			note, field := m.stopFailure(in, in.identity.PID, err)
			in.setUnconfirmed(err, field)
			in.setStopNote(note)
			log.Warn("the fleet could not stop an engine whose end an earlier daemon could not confirm; the process may still run",
				"error", err.Error())
			return
		}
	}
	ended := false
	if !alive {
		end := m.endTree(context.Background(), in)
		if end.err != nil {
			note, field := m.stopFailure(in, end.pid, end.err)
			in.setUnconfirmed(end.err, field)
			in.setStopNote(note)
			return
		}
		ended = end.ended
	}
	message = withEndNotes(message, ended, unchecked)
	in.setUnconfirmed(nil, "")
	confirmEndLocked(in, code, message)
	m.removeFiles(in)
	log.Info("an engine whose end an earlier daemon could not confirm has ended")
}

// sweep removes every folder in the folder of the instances that no
// instance of the list names. Such a folder belongs to a start that a daemon
// did not record, and it can hold a key file. It runs in New, before any
// start.
func (m *Manager) sweep(list []*instance) {
	named := make(map[string]bool, len(list))
	for _, in := range list {
		named[in.id] = true
		if filepath.Dir(in.dir) == m.layout.InstancesDir() {
			named[filepath.Base(in.dir)] = true
		}
	}
	entries, err := os.ReadDir(m.layout.InstancesDir())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		m.log.Warn("the fleet cannot read the folder of the instances", "error", err.Error())
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || named[entry.Name()] {
			continue
		}
		dir := filepath.Join(m.layout.InstancesDir(), entry.Name())
		if err := os.RemoveAll(dir); err != nil {
			m.log.Warn("the fleet could not remove the folder of an instance that no record names; it can hold a key file",
				"folder", dir, "error", err.Error())
			continue
		}
		m.log.Info("removed the folder of an instance that no record names", "folder", dir)
	}
}

// stopFailedMessage is the message of a failure with the code stop_failed.
// The text of a system error names a process and a reason, and no secret.
func stopFailedMessage(pid int, cause error) string {
	return fmt.Sprintf(unconfirmedStart+"process %d has ended: %s. "+
		"End the process yourself if it still runs.", pid, cause.Error())
}

// stopFailure returns the message of a failure with the code stop_failed, and
// the text of the field stop_unconfirmed. Both read the same processes. When no
// process that Spork recorded for the instance runs, the failure takes the text
// of the field: it names no process number and tells no person to end a
// process. That holds in every daemon. Otherwise the failure keeps the message
// of stopFailedMessage. The caller holds no mutex.
func (m *Manager) stopFailure(in *instance, pid int, cause error) (failure, field string) {
	left := m.runningLeft(in)
	field = maskText(in.Key, unconfirmedMessage(runtime.GOOS, cause, left))
	failure = maskText(in.Key, stopFailedMessage(pid, cause))
	if len(left) == 0 {
		failure = field
	}
	return failure, field
}

// boundRestoredSettings bounds what a record of the state file says about the
// settings of a start. A record that holds more sources than a start can send
// keeps the first ones in sorted key order. A record that lists more left-out
// settings than a start can send keeps the first ones in its order. Every
// message of a left-out setting goes through boundedMessage.
func boundRestoredSettings(snap *apitypes.Instance) {
	if len(snap.SettingSources) > apitypes.StartOptionsMax {
		keys := make([]string, 0, len(snap.SettingSources))
		for key := range snap.SettingSources {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys[apitypes.StartOptionsMax:] {
			delete(snap.SettingSources, key)
		}
	}
	if len(snap.LeftOut) > apitypes.StartOptionsMax {
		snap.LeftOut = snap.LeftOut[:apitypes.StartOptionsMax]
	}
	for i := range snap.LeftOut {
		snap.LeftOut[i].Message = boundedMessage(snap.LeftOut[i].Message)
	}
}
