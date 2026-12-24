// Package doctor runs the health checks of Spork. Each check gives a
// finding, the findings give a grade, and a check can offer a fix that the
// user previews, applies and undoes.
//
// A check never changes the machine. Only a fix does, and only after a
// preview: the preview gives a token, and the apply needs it. The apply
// records the value before the change in the undo journal,
// state/doctor-journal.json under the home directory, so the undo can put
// it back.
//
// Every check runs in its own goroutine with its own time limit. A check
// that does not finish in time, or that panics, becomes a finding with the
// status warn, and the other checks go on.
package doctor

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// DefaultTimeout is the time limit of one check when Deps.Timeout is zero.
const DefaultTimeout = 10 * time.Second

// PreviewLifetime is how long the token of a preview can apply its fix.
const PreviewLifetime = 5 * time.Minute

// The groups of the report. Add a group here and its title in groupTitle.
const (
	// GroupSpork holds the checks of Spork's own files and ports.
	GroupSpork = "spork"
	// GroupMachine holds the checks of the device, its driver and its
	// network adapters.
	GroupMachine = "machine"
	// GroupMemory holds the checks of the memory share, the page file and
	// the free memory of Windows.
	GroupMemory = "memory"
	// GroupRuntimes holds the checks of the runtimes that engines and the
	// app window need.
	GroupRuntimes = "runtimes"
	// GroupEngines holds the checks of the engine copies that Spork recorded.
	GroupEngines = "engines"
	// GroupStorage holds the checks of the disks and the caches.
	GroupStorage = "storage"
	// GroupEnv holds the checks of the programs and settings around
	// Spork: WSL, the ports of other programs, the Hugging Face cache.
	GroupEnv = "environment"
)

// groupTitle returns the title of a group for people.
func groupTitle(id string) string {
	switch id {
	case GroupSpork:
		return "Spork"
	case GroupMachine:
		return "Machine"
	case GroupMemory:
		return "Memory"
	case GroupRuntimes:
		return "Runtimes"
	case GroupEngines:
		return "Engines"
	case GroupStorage:
		return "Storage"
	case GroupEnv:
		return "Environment"
	}
	return id
}

// Deps is what the checks and the doctor read. A new check that needs a new
// source adds a field here, and the daemon and the command line set it. The
// runner does not change for a new check.
type Deps struct {
	// Layout gives the home directory and the state folder. Home must be a
	// full path.
	Layout config.Layout
	// Config holds the settings. The port check reads the ports.
	Config config.Config
	// DaemonPorts returns the ports that the running Spork daemon holds.
	// Nil, or a nil result, means that no daemon runs.
	DaemonPorts func(ctx context.Context) []int
	// Profile reads the machine profile. The machine, driver, memory and
	// runtime checks share one read per run. Nil means that these checks
	// cannot tell.
	Profile func(ctx context.Context) (machine.Profile, error)
	// GOOS is the name of the system, as runtime.GOOS gives it. Empty means
	// runtime.GOOS. Registry leaves out the checks of Windows facts on
	// Linux, and the checks name the system in their words.
	GOOS string
	// Memory reads the memory counters of the system as they are now. Nil
	// means that the headroom check cannot tell.
	Memory func() (winsys.MemoryStatus, error)
	// VCRuntime reads what the installer of the Visual C++ runtime for
	// Arm64 recorded. Nil means that its check cannot tell.
	VCRuntime func() (winsys.VCRuntime, error)
	// WebView2 reads the versions of the WebView2 runtime that its
	// installer recorded. Nil means that its check cannot tell.
	WebView2 func() (winsys.WebView2Runtime, error)
	// NetAdapters lists the network adapters that are present, as
	// winsys.NetAdapters. Nil means that device.wifi cannot tell.
	NetAdapters func() ([]winsys.NetAdapter, error)
	// Power reads and writes the values of a power plan for the undo of a
	// retired fix. Nil means that such an undo fails and changes nothing.
	Power PowerStore
	// Env reads the process table, the listening TCP ports, the WSL
	// settings file, the environment variables and the presence of a
	// Hugging Face token for the environment checks. Nil means that these
	// checks cannot tell.
	Env EnvFacts
	// Engines gives the engine checks the copies that Spork recorded. Nil
	// means that there are no engine checks, as in tests and demo mode.
	Engines *EngineSource
	// EnginePorts returns the ports of the engine instances that Spork
	// started and that have not ended. Nil means that the caller does not
	// know them: env.ports then leaves the engine port range out, because
	// it cannot tell an engine of Spork from another program there.
	EnginePorts func(ctx context.Context) []int
	// ModelNotes reads the items of the model folders that the model list
	// leaves out. Nil means that there is no storage.unlisted check, as in
	// tests and demo mode.
	ModelNotes func(ctx context.Context) (apitypes.LibraryNotes, error)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Rand gives the bytes of the preview tokens. Nil means
	// crypto/rand.Reader.
	Rand io.Reader
	// Logger takes the panics of the checks and the journal warnings. Nil
	// means slog.Default.
	Logger *slog.Logger
	// Timeout is the time limit of one check. Zero means DefaultTimeout.
	Timeout time.Duration
}

// Check is one health check.
type Check struct {
	// ID is stable and in lower case, such as "home-writable" or "memory.pagefile".
	ID string
	// Title says what the check looks at.
	Title string
	// Group is the group of the finding: one of the Group constants.
	Group string
	// Run looks and reports. It must not change the machine. It should
	// return when ctx ends; the runner stops waiting for it at the time
	// limit in any case.
	Run func(ctx context.Context) Result
	// Fix is the fix that the check can offer, or nil.
	Fix *Fix
}

// Result is what a check found.
type Result struct {
	// Status is one of the apitypes.Doctor statuses. Any other value
	// becomes a warn finding.
	Status apitypes.DoctorStatus
	// Summary is one line.
	Summary string
	// Explanation says why the finding matters and what to do.
	Explanation string
	// Evidence holds the values that the check read.
	Evidence []apitypes.DoctorEvidence
	// FieldNote is the ID of the note in docs/field-notes.md that explains
	// the finding, such as "FN-07", or empty.
	FieldNote string
	// OfferFix says that the fix of the check would help. The report then
	// names the fix. It counts only for a check with a fix and a status
	// other than ok.
	OfferFix bool
}

// Fix changes one value and can put it back. The value is text, so the
// journal can hold any value.
type Fix struct {
	// ID is stable and unique among all fixes.
	ID string
	// Change says in plain words what the fix changes, such as "Sets the
	// power mode to Best performance."
	Change string
	// NeedsAdmin says that the fix needs administrator rights.
	NeedsAdmin bool
	// Proposed is the value that Apply sets, as text for the preview.
	Proposed string
	// Target returns what the fix changes, as text, such as the GUID of the
	// active power scheme. Preview and Apply call it once and pass the
	// result to Read and Apply; Apply records it in the journal, and Undo
	// passes the recorded target to Read and Restore, so the undo changes
	// what the apply changed. Nil means one fixed target, the empty text.
	Target func(ctx context.Context) (string, error)
	// Read returns the value of the target as it is now, in words that the
	// preview shows and Restore can read back. It must not change anything.
	Read func(ctx context.Context, target string) (string, error)
	// Apply sets the value of the target to Proposed. It returns an *Error
	// with the code fix_refused for a reason that the user can act on.
	Apply func(ctx context.Context, target string) error
	// Restore sets the value of the target back to previous, a value that
	// Read returned.
	Restore func(ctx context.Context, target, previous string) error
	// ChangeFor gives the change text of a preview, with the target named.
	// Nil means Change. A report never uses it, because people share reports.
	ChangeFor func(target string) string
	// Record returns what Restore needs to put the target back exactly, when
	// the words of Read cannot say it. Only the journal holds it: no answer,
	// log or error shows it. With Record, Restore gets the record in place of
	// the words, and a new apply replaces an old journal entry.
	Record func(ctx context.Context, target string) (string, error)
}

// wire returns the fix as the API shows it.
func (f *Fix) wire(applied bool) apitypes.DoctorFix {
	return apitypes.DoctorFix{ID: f.ID, Change: f.Change, NeedsAdmin: f.NeedsAdmin, Applied: applied}
}

// target returns the target of the fix, or the empty text without Target.
func (f *Fix) target(ctx context.Context) (string, error) {
	if f.Target == nil {
		return "", nil
	}
	return f.Target(ctx)
}

// Error is an error of the doctor that a caller can correct. Code is one of
// the apitypes codes of the doctor routes.
type Error struct {
	// Code is stable and for programs.
	Code string
	// Message is for people.
	Message string
	// keepUndo says that the apply failed and the old state is not back, so
	// the journal keeps the entry that can undo it.
	keepUndo bool
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// Registry returns every built-in check, in the order of the report. Add a
// new check here, and the source that it needs to Deps.
//
// On Linux the checks that read a fact of Windows are left out: the page
// file, the network adapters, the Visual C++ and WebView2 runtimes, the
// memory limit of WSL, and the table of ports of other programs. Spork reads
// those facts only on Windows, and on Linux a check of them could only say
// that the system is not Windows. Linux has runtime.basalt in their place.
// The checks that stay work on both systems.
func Registry(deps Deps) []Check {
	goos := deps.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	linux := goos == "linux"
	profile := newProfileSource(deps.Profile, deps.Now)
	checks := []Check{
		machineIdentity(profile, linux),
		driverVersion(profile),
	}
	if !linux {
		checks = append(checks, deviceWifi(deps.NetAdapters))
	}
	checks = append(checks, memoryShare(profile))
	if !linux {
		checks = append(checks, memoryPagefile(profile))
	}
	checks = append(checks, memoryHeadroom(profile, deps.Memory, linux))
	if linux {
		checks = append(checks, basaltNeeds(profile, deps.Env, cublasReadOf(deps.Config, deps.Engines)))
	} else {
		checks = append(checks, runtimeVCRedist(profile, deps.VCRuntime), runtimeWebView2(deps.WebView2))
	}
	checks = append(checks, engineChecks(deps.Engines, profile)...)
	if len(cleanFolders(deps.Config.Engines.Dirs)) > 0 {
		checks = append(checks, engineDirsAccess(deps.Config.Engines.Dirs, config.CheckFolderAccess))
	}
	checks = append(checks, storageSpace(profile))
	checks = append(checks, modelChecks(deps, linux)...)
	if !linux {
		checks = append(checks, envWSL(deps.Env, deps.Memory), envPorts(deps.Env, deps.Config, deps.DaemonPorts, deps.EnginePorts))
	}
	if linux && needsForward(deps.Config) {
		checks = append(checks, networkWSL2(profile))
	}
	return append(checks,
		envHF(deps.Env, deps.Now),
		homeWritable(deps.Layout),
		homeAccess(deps.Layout, config.CheckHomeAccess, config.NewHomePrivacy(deps.Layout)),
		fleetState(deps.Layout),
		storesReadable(deps.Layout),
		portsFree(deps.Config, deps.DaemonPorts),
	)
}

// Doctor runs the checks, keeps the last report and the open previews, and
// applies and undoes the fixes. It is safe for use by many goroutines.
type Doctor struct {
	now     func() time.Time
	random  io.Reader
	log     *slog.Logger
	timeout time.Duration
	checks  []Check
	fixes   map[string]*Fix
	// retired are the fixes that Doctor no longer offers. Only Undo finds
	// them.
	retired []*Fix
	journal journal

	// mu guards last and previews.
	mu sync.Mutex
	// last is the last run of every check, or nil.
	last *apitypes.DoctorReport
	// previews holds the open preview of each fix, by fix ID.
	previews map[string]preview
	// fixMu makes one apply or undo run at a time, because each reads and
	// writes the journal.
	fixMu sync.Mutex
}

// preview is an open preview: the token that applies the fix, and its end.
type preview struct {
	token   string
	expires time.Time
	// target and current are what the preview read. Apply compares them
	// with the state at the apply, and refuses a change.
	target  string
	current string
}

// New builds a Doctor with the checks of Registry.
func New(deps Deps) (*Doctor, error) {
	return NewWith(deps, Registry(deps)...)
}

// NewWith builds a Doctor with the given checks. It fails when the home
// directory is not a full path, when a check has no ID, title, group or
// run function, when a fix has no ID, change text or one of its
// functions, and when two checks or two fixes share an ID. A fix may not
// have the ID of a retired fix.
func NewWith(deps Deps, checks ...Check) (*Doctor, error) {
	if !filepath.IsAbs(deps.Layout.Home) {
		return nil, fmt.Errorf("build the doctor: the home directory %q is not a full path", deps.Layout.Home)
	}
	d := &Doctor{
		now:      deps.Now,
		random:   deps.Rand,
		log:      deps.Logger,
		timeout:  deps.Timeout,
		checks:   slices.Clone(checks),
		fixes:    make(map[string]*Fix),
		retired:  retiredFixes(deps.Power),
		journal:  journal{layout: deps.Layout},
		previews: make(map[string]preview),
	}
	if d.now == nil {
		d.now = time.Now
	}
	if d.random == nil {
		d.random = rand.Reader
	}
	if d.log == nil {
		d.log = slog.Default()
	}
	if d.timeout <= 0 {
		d.timeout = DefaultTimeout
	}
	seen := make(map[string]bool)
	for _, c := range checks {
		if c.ID == "" || c.Title == "" || c.Group == "" || c.Run == nil {
			return nil, fmt.Errorf("build the doctor: the check %q needs an ID, a title, a group and a run function", c.ID)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("build the doctor: two checks have the ID %q", c.ID)
		}
		seen[c.ID] = true
		f := c.Fix
		if f == nil {
			continue
		}
		if f.ID == "" || f.Change == "" || f.Read == nil || f.Apply == nil || f.Restore == nil {
			return nil, fmt.Errorf("build the doctor: the fix %q of the check %q needs an ID, a change text, and Read, Apply and Restore", f.ID, c.ID)
		}
		if _, dup := d.fixes[f.ID]; dup || d.retiredFix(f.ID) != nil {
			return nil, fmt.Errorf("build the doctor: two fixes have the ID %q", f.ID)
		}
		d.fixes[f.ID] = f
	}
	return d, nil
}
