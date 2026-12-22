// Package proc starts processes for Spork, knows which processes are its own,
// stops them, and reads their logs.
//
// A process is named by its Identity: the process ID together with the
// creation stamp that the system gave it. The system gives the ID of an ended
// process to a new one, so the ID alone can name a process that Spork never
// started. Every check and every stop compares both fields.
//
// A started process does not depend on its starter. It has a console and a
// process group of its own, it writes to its log file directly, and it goes
// on when the starter ends. A later run of the starter finds it again by the
// saved Identity.
package proc

import (
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"
)

// Identity names one process. Two processes never have the same Identity
// while the system runs. The zero value names no process.
//
// Start returns the Identity of the process that it made. A program records
// itself with the Identity from Self.
type Identity struct {
	// PID is the process ID.
	PID int `json:"pid"`
	// Created is the creation stamp of the system: the creation time as a
	// FILETIME on Windows, and the start time from /proc/<pid>/stat on
	// Linux. Compare it for equality only. The Linux stamp counts from the
	// start of the system, so it does not tell two runs of the system
	// apart. Keep the result of BootID beside a saved identity to tell them
	// apart.
	//
	// It is saved as a JSON string. A FILETIME is larger than 2^53, so a
	// reader that holds numbers as floating point would change it, and the
	// saved identity would name no process any more.
	Created int64 `json:"created,string"`
	// Group names the group of a process that a start with Spec.Group
	// made: the job object on Windows, and the process group of the first
	// process elsewhere. It is empty for every other process. It has the
	// form that winsys.ValidJobName accepts.
	//
	// Equality with == compares Group too. Use Same to ask whether two
	// identities name one process.
	Group string `json:"group,omitempty"`
}

// Same reports whether id and other name one process: the process ID and the
// creation stamp are equal. The group does not take part, because the group
// is a fact about how the process was started, not about which process it is.
func (id Identity) Same(other Identity) bool {
	return id.PID == other.PID && id.Created == other.Created
}

// Spec describes a process to start.
type Spec struct {
	// Program is the absolute path of the executable.
	Program string
	// Args are the arguments, without the program name.
	Args []string
	// Env is the complete environment, as "NAME=value" entries. Nothing
	// comes from the environment of the caller. A Windows program needs
	// SystemRoot to use the network.
	//
	// The system can add variables of its own. Windows on Arm sets
	// PROCESSOR_ARCHITECTURE for every process, whatever Env holds.
	Env []string
	// Dir is the working directory. Empty means the working directory of
	// the caller.
	Dir string
	// LogFile gets standard output and standard error, appended. Start
	// makes the file and its folder when they are missing. Empty means
	// that the output is dropped.
	LogFile string
	// StdoutFile, when set, gets standard output in place of the log. It is
	// created empty for each start. Standard error still goes to LogFile.
	StdoutFile string
	// Group asks for a group of the process and of every process that it
	// starts. A stop then ends the group too, once the first process has
	// ended. A process that cannot join a group of its own starts without
	// one, and the log says so: its identity then has no Group.
	Group bool
}

// Info describes one running process of the machine. It holds no command
// line and no environment, because those can hold secrets.
type Info struct {
	// ID names the process.
	ID Identity
	// ParentPID is the ID of the process that started it, as the system
	// recorded it at that time. That process can have ended, and its ID
	// can belong to another process now.
	ParentPID int
	// Name is the file name of the program without the folder, such as
	// "engine.exe". On Linux it is the name that the system keeps for the
	// process, which holds 15 bytes at most.
	Name string
}

// StopOptions says how Stop stops a process tree.
type StopOptions struct {
	// Grace is the time that the processes get to stop by themselves after
	// the request. Zero or less means no request: Stop ends the tree at
	// once.
	Grace time.Duration
	// Helper is the command that sends the request on Windows. Stop runs it
	// with the process ID as one more argument. For Spork it is its own
	// executable and "proc-signal". With no helper, or when the helper
	// fails, nothing asks the processes, and Stop ends the tree at once.
	// Other systems do not use it.
	Helper []string
	// FromStart says that the identity is the result of a Start call. Stop
	// asks only such a process, because only such a process leads a process
	// group of its own. A Manager knows the processes that it started
	// itself. For an identity that an earlier run of the program saved, the
	// caller must save this fact too, and set FromStart. Without it, Stop
	// sends no request to such a process and ends its tree at once.
	//
	// Do not set it for any other process. On Windows the request for a
	// process inside a tree reaches every process on the console of that
	// tree.
	FromStart bool
}

// ErrIdentityMismatch is the error of Stop when the process ID belongs to
// another process: one with another creation stamp, or one that the system
// does not let the caller look at. The process that the identity names has
// ended, and the process that has its ID now is not ours to stop.
var ErrIdentityMismatch = errors.New("proc: the process ID belongs to another process")

// errGone means that no running process has the process ID.
var errGone = errors.New("proc: no such process")

// errRefused means that a process has the process ID, and that the system
// does not let the caller look at it. Every identity that this package gives
// out names a process that the caller could look at, so the process with the
// ID is another process.
var errRefused = errors.New("proc: the system refuses a look at the process")

// errNoHelper means that the system needs a helper command to send the stop
// request, and the caller gave none.
var errNoHelper = errors.New("proc: no stop helper")

// errStopSelf is the error of Stop for a tree that holds the calling process.
var errStopSelf = errors.New("proc: refusing to stop the calling process")

// Manager starts processes, and looks at, waits for and stops processes by
// identity. It remembers how each process that it started ended. A Manager is
// safe for use by several goroutines.
type Manager struct {
	sys   system
	clock clock
	log   *slog.Logger
	// launch starts a process. Tests replace it.
	launch launchFunc
	// launchGroup starts a process in a group of its own, under the given
	// group name. Tests replace it.
	launchGroup launchGroupFunc
	// random is the source of the group names. Tests replace it.
	random io.Reader

	// endWait is how long Stop waits for the processes to be gone after it
	// ended them.
	endWait time.Duration

	mu       sync.Mutex
	children map[Identity]*child
	// ended lists the children that have ended, oldest first. It bounds
	// the size of children.
	ended []Identity
	// holds keeps each group name in use after its first process has
	// ended, by group name. See holdGroup.
	holds map[string]io.Closer
}

// New returns a Manager for the processes of this machine. A nil logger drops
// the messages.
func New(logger *slog.Logger) *Manager {
	return newManager(newSystem(), realClock{}, logger)
}

func newManager(sys system, clk clock, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Manager{
		sys:         sys,
		clock:       clk,
		log:         logger,
		launch:      launch,
		launchGroup: launchInGroup,
		random:      rand.Reader,
		endWait:     defaultEndWait,
		children:    make(map[Identity]*child),
		holds:       make(map[string]io.Closer),
	}
}
