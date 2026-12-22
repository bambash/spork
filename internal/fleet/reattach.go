package fleet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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

// errKeyNotRead says that the key file of the fleet exists and was not read.
// Its content is not known, so it proves nothing against the engine.
var errKeyNotRead = errors.New("the key file of the fleet exists and cannot be read")

// takeResult is what became of a record that takeOver looked at.
type takeResult int

const (
	takeEnded takeResult = iota // the record has ended
	tookOver                    // the instance is ready
	takeHeld                    // the key is not known yet; nothing changed
)

// readFleetKey reads the engine key that the fleet kept in the instance
// folder dir of the instance id. The path comes from the state file, so it
// must be exactly the folder of that instance under the folder of the
// instances. The read waits while another program holds the file, and it
// ends when the Manager closes.
func (m *Manager) readFleetKey(id, dir string) (engine.Secret, error) {
	return m.fleetKeyWith(id, dir, func(path string) ([]byte, error) {
		return store.ReadFileContext(m.ctx, path)
	})
}

// readFleetKeyOnce is readFleetKey with one try, for a poll that runs while
// the instance waits. It holds no lock.
func (m *Manager) readFleetKeyOnce(id, dir string) (engine.Secret, error) {
	return m.fleetKeyWith(id, dir, os.ReadFile)
}

// fleetKeyWith reads the key file of the instance with the read function. A
// file that does not exist gives its error as it is. Any other read error
// gives errKeyNotRead, with no path in the message.
func (m *Manager) fleetKeyWith(id, dir string, read func(path string) ([]byte, error)) (engine.Secret, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) {
		return engine.Secret{}, errors.New("the instance ID is not a folder name")
	}
	if dir == "" || filepath.Clean(dir) != filepath.Join(m.layout.InstancesDir(), id) {
		return engine.Secret{}, errors.New("the instance folder is not the folder of the instance")
	}
	data, err := read(filepath.Join(dir, fleetKeyFileName))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return engine.Secret{}, fmt.Errorf("read the key file of the fleet: %w", err)
		}
		return engine.Secret{}, fmt.Errorf("%w: %w", errKeyNotRead, causeOf(err))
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
// instance an earlier daemon left active. It returns tookOver when the fleet
// has taken the engine over: the instance is ready, with its adapter, key,
// endpoint and a new done channel, and the caller starts its watcher.
// Otherwise the record ends as stopped, and its failure says why: takeEnded.
// takeHeld means that the key file of the engine cannot be read now. Then
// takeOver changed no field of in, and the caller waits: see awaitKey.
//
// The fleet takes over only an engine that it proves to be its own and that
// serves. The record must be ready. The process is proven in one of two ways:
//
//   - With a proof (stampProves): the process ID and the creation stamp name
//     the process. When the process table cannot name the program, the key
//     question below takes the place of the program name.
//   - Without one (a Linux record with no equal boot ID): the process table
//     must name the program, the program must match, and the server on the
//     saved port must refuse a request without the key and take the one with
//     it (D1381). The key was made for this one start, so its engine started
//     in this run of the system, and so did the record. The process ID and the
//     stamp then name one process. When the process table cannot name the
//     program, the process is left running and no key question is asked.
//
// The key question sends a request with no key first. The key goes out only
// after that refusal, and only to the loopback address and the saved port. The
// check does not read which process holds the port, and it tries no wrong key.
// The questions to the port come last, after the adapter, the key file and the
// port range are checked.
//
// A process whose identity is not proven is left alone, unless the key
// question answers for it. An engine whose identity is proven and that fails
// a later check is stopped, except an engine whose program was not read: that
// one is left running, and a take-over never stops it. A key file that exists
// and cannot be read is not a failed check: see takeHeld. takeOver runs in New,
// or in awaitKey on a private record.
func (m *Manager) takeOver(in *instance) takeResult {
	log := m.log.With("instance", in.id, "pid", in.identity.PID)
	if !m.procs.Alive(in.identity) {
		// endRestored logs the end, and ends what is left of the group of
		// the engine.
		m.endRestored(in, "its first process has ended")
		return takeEnded
	}
	switch {
	case in.snap.State != apitypes.InstanceReady:
		m.endRestored(in, "its model was not ready when the daemon before this one stopped")
		return takeEnded
	case in.program == "":
		// An earlier version of Spork did not save the program. endRestored
		// stops the process only when the record proves it (stampProves).
		m.endRestored(in, "an earlier version of Spork started it")
		return takeEnded
	}
	name, err := m.programOf(in.identity)
	// unchecked means that the process table does not name the program. Such
	// an engine is never stopped here: every later failure leaves it running.
	unchecked := err != nil || name == ""
	switch {
	case unchecked && !m.stampProves(in):
		// Without a proof, the program name is the only other check, and the
		// process table cannot give it. No key question is asked (D1381).
		attrs := []any{}
		if err != nil {
			attrs = append(attrs, "error", err.Error())
		}
		log.Warn("the fleet cannot check the program of an engine of the daemon before this one, and its identity is not proven; the fleet leaves the process running", attrs...)
		m.leaveRestored(in, leftUnchecked)
		return takeEnded
	case unchecked:
		attrs := []any{}
		if err != nil {
			attrs = append(attrs, "error", err.Error())
		}
		log.Warn("the fleet cannot check the program of an engine of the daemon before this one; its identity proves it, and the fleet asks for its key", attrs...)
	case !sameProgram(in.program, name) && !m.sameBoot(in):
		log.Warn("the process with the saved identity runs another program; the fleet leaves it alone", "program", name)
		m.leaveRestored(in, leftOtherProgram)
		return takeEnded
	case !sameProgram(in.program, name):
		// A launcher can replace itself with another program. The process ID
		// and the creation stamp stay, and in this run of the system they
		// prove the process.
		log.Info("the first process of an engine replaced its program; its identity proves it", "program", name)
	}
	end := func(why string) {
		if unchecked {
			m.leaveRestored(in, leftUnchecked)
			return
		}
		m.endRestored(in, why)
	}
	adapter, err := m.engines.Get(in.engineID)
	if err != nil {
		end("this Spork does not know its engine")
		return takeEnded
	}
	key, err := m.readFleetKey(in.id, in.dir)
	switch {
	case errors.Is(err, errKeyNotRead):
		// Nothing is changed: the record stays as it was read, and the
		// engine runs on. See awaitKey.
		log.Warn("the fleet cannot read the key file of a ready engine; it leaves the engine running and tries again", "error", err.Error())
		return takeHeld
	case err != nil:
		log.Warn("the fleet cannot read the key of an engine of the daemon before this one", "error", err.Error())
		end("its key file cannot be read")
		return takeEnded
	}
	// The port of the record must be one that this Spork hands out. A port
	// outside the range is no port of an engine, so the fleet sends it no
	// question.
	if in.snap.Port < m.ports.PortMin || in.snap.Port > m.ports.PortMax {
		log.Warn("an engine of the daemon before this one has a port outside the range of the engine ports; the fleet does not take it over",
			"port", in.snap.Port, "range_min", m.ports.PortMin, "range_max", m.ports.PortMax)
		end("its port is outside the range of the engine ports")
		return takeEnded
	}
	endpoint := engine.NewEndpoint(engineHost, in.snap.Port, key)
	// One limit covers the key question and the question of Ready, so a
	// start waits no longer than it did before the key question existed.
	ctx, cancel := context.WithTimeout(m.ctx, probeLimit)
	defer cancel()
	if !m.stampProves(in) || unchecked {
		// Without a proof, or with a proof and no program name, the server on
		// the port must refuse a request without the key and take the same
		// request with it. The key goes out only after the refusal (D1381).
		// A failure leaves the process running.
		checks := false
		var checkErr error
		if checker, ok := adapter.(engine.KeyChecker); ok {
			checks, checkErr = checker.ChecksKey(ctx, endpoint)
		}
		// The Manager closes during the question. See the question of Ready.
		if m.ctx.Err() != nil {
			return takeHeld
		}
		if checkErr != nil || !checks {
			attrs := []any{}
			if checkErr != nil {
				attrs = append(attrs, "error", maskText(key, checkErr.Error()))
			}
			log.Warn("the server on the port of an engine of the daemon before this one does not take its key; the fleet leaves the process running", attrs...)
			why := leftNoKey
			if unchecked {
				why = leftUnchecked
			}
			m.leaveRestored(in, why)
			return takeEnded
		}
	}
	readiness, err := adapter.Ready(ctx, endpoint)
	// The Manager closes during the question. A canceled question says
	// nothing about the engine, so the engine is left running.
	if m.ctx.Err() != nil {
		return takeHeld
	}
	if err != nil || readiness.State != engine.StateReady {
		attrs := []any{"state", string(readiness.State)}
		if err != nil {
			attrs = append(attrs, "error", maskText(key, err.Error()))
		}
		log.Warn("an engine of the daemon before this one does not answer as ready", attrs...)
		end(fmt.Sprintf("it did not answer as ready within %s", probeLimit))
		return takeEnded
	}

	// An engine that an earlier Spork loaded has no switch in its record, so
	// the answer of this question sets it. A false answer keeps a saved true:
	// the check can fail when the engine is busy, and the switch stays.
	if readiness.ThinkingOff {
		in.snap.ThinkingSwitch = true
	}
	if !m.stampProves(in) && m.boot != "" {
		// The process runs in this run of the system, so the next daemon has the
		// full proof. The recorded children have no such proof: recordTree reads
		// them again.
		in.boot, in.tree = m.boot, nil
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
	return tookOver
}

const (
	leftUnproven     = "it has no proof that this is the engine that it started"
	leftUnchecked    = "it could not check which program runs there"
	leftOtherProgram = "another program than the engine that it started runs there"
	// leftNoKey is the reason when the server on the port does not take the
	// key of the engine (D1381).
	leftNoKey = "the server on its port did not prove that it has the key of the engine"
	// leftEndedMessage replaces the message once every left process has ended.
	leftEndedMessage = "The process that Spork left running has ended."
	// maxLeftNamed is the largest number of processes that a message names.
	maxLeftNamed = 8
)

// leftReasons are the reasons that leftMessage gives. leftWhy returns one of
// them, and any other text gives leftUnproven.
var leftReasons = []string{leftUnproven, leftUnchecked, leftOtherProgram, leftNoKey}

// leftProcess is a process that the fleet left running. Its identity has no
// group: a wait on a group would keep the name of the group in use.
type leftProcess struct {
	id   proc.Identity
	name string // "" when the process table does not give it
}

// leftOf returns the processes of a record that run now: the first process, and
// the recorded processes that it started. It signals nothing.
func (m *Manager) leftOf(in *instance) []leftProcess {
	var ids []proc.Identity
	for _, id := range append([]proc.Identity{in.identity}, in.tree...) {
		if m.procs.Alive(id) {
			ids = append(ids, id)
		}
	}
	return m.named(ids)
}

// named returns the processes of ids with their names, from one read of the
// process table. The table lists no group, so the groups are cleared. It calls
// the table, so the caller must not hold the mutex.
func (m *Manager) named(ids []proc.Identity) []leftProcess {
	if len(ids) == 0 {
		return nil
	}
	// An error of the table gives empty names. takeOver has logged the error,
	// or the message shows no name.
	infos, err := m.procs.Processes()
	if err != nil {
		infos = nil
	}
	left := make([]leftProcess, 0, len(ids))
	for _, id := range ids {
		id.Group = ""
		p := leftProcess{id: id}
		for _, info := range infos {
			if info.ID.Same(id) {
				p.name = printable(info.Name)
				break
			}
		}
		left = append(left, p)
	}
	return left
}

// leftWhy returns the reason of a message that leftMessage built. The reason
// follows the last " running, because ", so a name with that text cannot
// move it. A text that is not one of leftReasons gives leftUnproven.
func leftWhy(message string) string {
	const marker = " running, because "
	i := strings.LastIndex(message, marker)
	if i < 0 {
		return leftUnproven
	}
	why, _, found := strings.Cut(message[i+len(marker):], ". ")
	if !found || !slices.Contains(leftReasons, why) {
		return leftUnproven
	}
	return why
}

// leftTree returns the processes of left that are not the first process. The
// record keeps them as its tree.
func leftTree(first proc.Identity, left []leftProcess) []proc.Identity {
	var tree []proc.Identity
	for _, p := range left {
		if !p.id.Same(first) {
			tree = append(tree, p.id)
		}
	}
	return tree
}

// treeOfLeft returns the processes that the record of a left engine names: the
// recorded ones, and the processes that the first process started and that run
// now. The fleet reads the tree, and it signals none of these processes. The
// entries only name processes. A left record has no stop error, so no retry of
// a stop reads its tree, and restore takes a left record before any stop. The
// caller does not call this for leftOtherProgram: the children of another
// program are not those of the engine.
//
// It returns the recorded processes when the first process has ended, and when
// the process table cannot list the tree.
func (m *Manager) treeOfLeft(in *instance) []proc.Identity {
	reader, ok := m.procs.(treeReader)
	if !ok || !m.procs.Alive(in.identity) {
		return in.tree
	}
	tree, err := reader.Tree(in.identity)
	if err != nil {
		m.log.Warn("the fleet cannot read the processes that an engine left running started; it names the recorded ones",
			"instance", in.id, "pid", in.identity.PID, "error", err.Error())
		return in.tree
	}
	next := make([]proc.Identity, 0, min(len(tree)+len(in.tree), maxTree))
	add := func(id proc.Identity) {
		if id.Same(in.identity) || !properIdentity(id) || slices.ContainsFunc(next, id.Same) {
			return
		}
		id.Group = ""
		next = append(next, id)
	}
	for _, id := range tree {
		add(id)
	}
	for _, id := range in.tree {
		add(id)
	}
	if len(next) > maxTree {
		m.log.Warn("an engine that was left running has more processes than the state file keeps",
			"instance", in.id, "processes", len(next), "limit", maxTree)
		next = next[:maxTree]
	}
	return next
}

// printable replaces every rune that is not printable with "?", so that a
// name from the process table cannot move the cursor of a terminal.
func printable(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, name)
}

// leftNames returns the list of the processes for a message: the ID of each one
// with its name, and the IDs of the shown ones. At most maxLeftNamed processes
// are shown, and the list says how many more there are.
func leftNames(left []leftProcess) (list string, pids []string) {
	shown := left
	if len(shown) > maxLeftNamed {
		shown = shown[:maxLeftNamed]
	}
	pids = make([]string, 0, len(shown))
	names := make([]string, 0, len(shown))
	for _, p := range shown {
		pid := strconv.Itoa(p.id.PID)
		pids = append(pids, pid)
		if p.name != "" {
			pid += " (" + p.name + ")"
		}
		names = append(names, pid)
	}
	list = strings.Join(names, ", ")
	if rest := len(left) - len(shown); rest > 0 {
		list += fmt.Sprintf(", and %d more", rest)
	}
	return list, pids
}

// leftMessage returns the message of a stopped instance whose engine processes
// the fleet left running. goos is the system of the daemon, and why says why
// the fleet does not take them over. It names at most maxLeftNamed processes,
// and the check line and the command name the process IDs of those only.
func leftMessage(goos, why string, left []leftProcess) string {
	list, pids := leftNames(left)
	var b strings.Builder
	if len(left) == 1 {
		fmt.Fprintf(&b, "Spork left the process %s running, because %s. It can still hold GPU memory.", list, why)
	} else {
		fmt.Fprintf(&b, "Spork left the processes %s running, because %s. They can still hold GPU memory.", list, why)
	}
	b.WriteString(" ")
	b.WriteString(leftCheck(goos, len(left), pids))
	switch {
	case goos == "windows" && len(left) == 1:
		fmt.Fprintf(&b, " If it is the engine, end the process %s in Task Manager.", pids[0])
	case goos == "windows":
		b.WriteString(" If they belong to the engine, end them in Task Manager.")
	case len(left) == 1:
		fmt.Fprintf(&b, " If it is the engine, end it with this command: kill %s", strings.Join(pids, " "))
	default:
		fmt.Fprintf(&b, " If they belong to the engine, end them with this command: kill %s", strings.Join(pids, " "))
	}
	return b.String()
}

// leftCheck returns the line that says how to see what the processes run. It
// names no command line of a process: a command line can hold a secret. count
// is the number of left processes, and pids are the IDs of the shown ones.
func leftCheck(goos string, count int, pids []string) string {
	several := count != 1
	switch {
	case goos == "windows" && several:
		return "The column Command line in the Details tab of Task Manager shows what they run."
	case goos == "windows":
		return "The column Command line in the Details tab of Task Manager shows what it runs."
	case several:
		return fmt.Sprintf(`Check what they run with "ps -ww -o pid= -o args= -p %s".`, strings.Join(pids, ","))
	default:
		return fmt.Sprintf(`Check what it runs with "ps -ww -o args= -p %s".`, strings.Join(pids, ","))
	}
}

// isLeft reports whether the fleet left a process of the instance running. The
// caller holds the mutex, or is the only goroutine that knows the instance.
func isLeft(in *instance) bool {
	return in.snap.State == apitypes.InstanceStopped && in.snap.Failure != nil &&
		in.snap.Failure.Code == apitypes.FailureLeftRunning
}

// leaveRestored marks a record of the state file as stopped and leaves its
// processes alone. Usually nothing proves that they are the engine of the
// record. One case does prove them: the process table cannot be read
// (leftUnchecked), and the saved boot ID equals the one of now. The record then
// keeps that boot ID, and the fleet still signals nothing, because the isLeft
// case comes first in restore. A left record never gets a signal, also when
// its boot ID is equal.
//
// The code is left_running and the message names the processes that still
// run, when there are any. The files of the record go, because they can hold a
// key.
//
// The failure of an earlier stop keeps its log lines, and its code goes to the
// log. A process that Spork leaves running is never named as the record's
// process for a stop: in.boot stays as it is, so that an equal boot ID does
// not read as a proof later.
func (m *Manager) leaveRestored(in *instance, why string) {
	if why != leftOtherProgram {
		in.tree = m.treeOfLeft(in)
	}
	left := m.leftOf(in)
	var logTail []string
	earlier := ""
	if f := in.snap.Failure; f != nil {
		earlier, logTail = f.Code, f.LogTail
	}
	if logTail == nil {
		logTail = []string{}
	}
	failure := &apitypes.InstanceFailure{
		Class:   string(engine.ExitUnknown),
		Code:    apitypes.FailureEndedWhileAway,
		Message: endedAwayMessage,
		LogTail: logTail,
	}
	in.tree = nil
	if len(left) > 0 {
		failure.Code = apitypes.FailureLeftRunning
		failure.Message = leftMessage(runtime.GOOS, why, left)
		for _, p := range left {
			if !p.id.Same(in.identity) {
				in.tree = append(in.tree, p.id)
			}
		}
	}
	if in.snap.StoppedAt == nil {
		stoppedAt := m.clock.Now().UTC()
		in.snap.StoppedAt = &stoppedAt
	}
	in.snap.State = apitypes.InstanceStopped
	in.snap.Failure = failure
	in.setUnconfirmed(nil, "")
	m.removeFiles(in)

	if len(left) == 0 {
		m.log.Info("an engine of the daemon before this one has ended while no daemon ran", "instance", in.id)
		return
	}
	pids := make([]int, 0, len(left))
	for _, p := range left {
		pids = append(pids, p.id.PID)
	}
	text := "the fleet leaves the processes of an engine of an earlier daemon running"
	if why == leftUnproven {
		text = "the fleet cannot prove the processes of an engine without an equal boot ID; it leaves them running"
	}
	attrs := []any{"instance", in.id, "left_pids", pids, "why", why}
	if earlier != "" {
		attrs = append(attrs, "earlier_code", earlier)
	}
	m.log.Warn(text, attrs...)
}

// leftEnded removes the warning about a left process: every one has ended. The
// caller holds the mutex, or is the only goroutine that knows the instance.
func leftEnded(in *instance) {
	in.snap.Failure.Code = apitypes.FailureEndedWhileAway
	in.snap.Failure.Message = leftEndedMessage
	in.tree = nil
}

// recheckLeft looks again at the processes of a record that an earlier daemon
// left running. It signals nothing, also when the record proves them. It reports
// whether the record changed, and the caller saves it then.
func (m *Manager) recheckLeft(in *instance) bool {
	in.setUnconfirmed(nil, "")
	if m.fromEarlierBoot(in) {
		leftEnded(in)
		return true
	}
	old := in.snap.Failure.Message
	oldTree := in.tree
	why := leftWhy(old)
	if why != leftOtherProgram {
		in.tree = m.treeOfLeft(in)
	}
	left := m.leftOf(in)
	if len(left) == 0 {
		leftEnded(in)
		return true
	}
	message := leftMessage(runtime.GOOS, why, left)
	tree := leftTree(in.identity, left)
	in.snap.Failure.Message = message
	in.tree = tree
	return message != old || !slices.Equal(tree, oldTree)
}

// watchLeft waits for the processes in ids. Each end drops its process from the
// message, and the message names the processes that still run. The warning goes
// when the last one has ended. It signals nothing. The caller counts it in
// m.work, and it counts the goroutines that it starts in m.work too.
func (m *Manager) watchLeft(in *instance, ids []proc.Identity) {
	defer m.work.Done()
	// The names and the ends come from the process table. This goroutine calls
	// it without the mutex, so the mutex never waits for the table.
	left := m.named(ids)
	ended := make(chan proc.Identity, len(ids))
	for _, id := range ids {
		m.work.Add(1)
		go func(id proc.Identity) {
			defer m.work.Done()
			if m.awaitGone(id) {
				ended <- id
			}
		}(id)
	}
	for len(left) > 0 {
		select {
		case <-m.ctx.Done():
			return // The Manager closes.
		case id := <-ended:
			left = m.withoutEnded(left, id)
			m.leftChanged(in, left)
		}
	}
}

// withoutEnded returns left without the process that has ended, and without
// every other process that the table no longer lists as running.
func (m *Manager) withoutEnded(left []leftProcess, ended proc.Identity) []leftProcess {
	var out []leftProcess
	for _, p := range left {
		if p.id.Same(ended) || !m.procs.Alive(p.id) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// leftChanged stores the state of the processes that the fleet left running,
// after one of them has ended. left holds the processes that still run, and
// it has no process that ended. The message and the tree of the record follow
// it, and the change is saved and published when the instance is still in the
// list. It calls no part of the process table, so the mutex never waits for it.
func (m *Manager) leftChanged(in *instance, left []leftProcess) {
	now := m.clock.Now()
	m.mu.Lock()
	if !isLeft(in) {
		m.mu.Unlock()
		return
	}
	// A newer instance can have pushed this one out of the list.
	listed := m.findLocked(in.id) == in
	changed := false
	if len(left) == 0 {
		leftEnded(in)
		changed = true
	} else {
		message := leftMessage(runtime.GOOS, leftWhy(in.snap.Failure.Message), left)
		tree := leftTree(in.identity, left)
		if message != in.snap.Failure.Message || !slices.Equal(tree, in.tree) {
			in.snap.Failure.Message = message
			in.tree = tree
			changed = true
		}
	}
	if changed && listed {
		m.queueLocked(in, now, true)
	}
	m.mu.Unlock()
	if !changed || !listed {
		return
	}
	if len(left) == 0 {
		m.log.Info("a process that the fleet left running has ended", "instance", in.id)
	}
	m.commit()
}

// awaitGone waits until the process has ended. It returns false when the
// Manager closes first.
func (m *Manager) awaitGone(id proc.Identity) bool {
	for {
		_, _, err := m.procs.Wait(m.ctx, id)
		switch {
		case err == nil:
			return true
		case m.ctx.Err() != nil:
			return false
		case !m.procs.Alive(id):
			return true
		}
		if m.clock.Sleep(m.ctx, maxPause) != nil {
			return false
		}
	}
}
